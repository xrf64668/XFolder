package main

import (
	"bufio"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func systemVolumes() []desktopLocation {
	file, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	defer file.Close()
	replacer := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	scanner := bufio.NewScanner(file)
	volumes := make([]desktopLocation, 0)
	seen := make(map[string]bool)
	for scanner.Scan() {
		left, right, ok := strings.Cut(scanner.Text(), " - ")
		fields, system := strings.Fields(left), strings.Fields(right)
		if !ok || len(fields) < 5 || len(system) < 1 {
			continue
		}
		path := replacer.Replace(fields[4])
		network := strings.HasPrefix(system[0], "nfs") || system[0] == "cifs" || system[0] == "smb3" || system[0] == "fuse.sshfs"
		if seen[path] || path != "/" && !network && !strings.HasPrefix(path, "/media/") && !strings.HasPrefix(path, "/run/media/") && !strings.HasPrefix(path, "/mnt/") {
			continue
		}
		seen[path] = true
		name := filepath.Base(path)
		if path == "/" {
			name = "文件系统"
		}
		volume := desktopLocation{Name: name, Path: path, Volume: true, Unmountable: path != "/", Network: network}
		var stat unix.Statfs_t
		if !network && unix.Statfs(path, &stat) == nil {
			volume.Free, volume.Total = uint64(stat.Bavail)*uint64(stat.Bsize), uint64(stat.Blocks)*uint64(stat.Bsize)
		}
		volumes = append(volumes, volume)
	}
	root := gvfsRoot()
	if entries, err := os.ReadDir(root); err == nil {
		for _, entry := range entries {
			_, title := gvfsShare(entry.Name())
			if entry.IsDir() && title != "" {
				volumes = append(volumes, desktopLocation{Name: title, Path: filepath.Join(root, entry.Name()),
					Volume: true, Unmountable: true, Network: true})
			}
		}
	}
	return volumes
}

func gvfsRoot() string {
	directory := os.Getenv("XDG_RUNTIME_DIR")
	if !filepath.IsAbs(directory) {
		directory = filepath.Join("/run/user", strconv.Itoa(os.Getuid()))
	}
	return filepath.Join(directory, "gvfs")
}

func gvfsShare(name string) (address, title string) {
	protocol, parameters, ok := strings.Cut(name, ":")
	if !ok || protocol != "smb-share" && protocol != "afp-volume" {
		return "", ""
	}
	fields := map[string]string{}
	for _, pair := range strings.Split(parameters, ",") {
		key, value, ok := strings.Cut(pair, "=")
		if ok {
			fields[key], _ = url.PathUnescape(value)
		}
	}
	scheme, host, share := "smb", fields["server"], fields["share"]
	if protocol == "afp-volume" {
		scheme, host, share = "afp", fields["host"], fields["volume"]
	}
	if host == "" || share == "" || strings.ContainsAny(host, "@/\\\x00") || strings.ContainsAny(share, "/\\\x00") {
		return "", ""
	}
	addressURL := url.URL{Scheme: scheme, Host: host, Path: "/" + share}
	if user := fields["user"]; user != "" {
		addressURL.User = url.User(user)
	}
	return addressURL.String(), share + " · " + host
}

func unmountVolume(path string) error {
	if filepath.Dir(path) == gvfsRoot() {
		if address, _ := gvfsShare(filepath.Base(path)); address != "" {
			return exec.Command("gio", "mount", "-u", address).Run()
		}
	}
	return exec.Command("umount", "--", path).Run()
}
