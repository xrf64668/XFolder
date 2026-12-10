package main

import (
	"bytes"
	"errors"
	"net/http"
	"net/rpc"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

type SpotlightResultCommand struct {
	Path   string
	Action string
}

type spotlightHost struct{ browser *Browser }

func (host spotlightHost) Scopes(_ bool, paths *[]string) error {
	*paths = host.browser.workspace.SearchDirectories()
	return nil
}

func (host spotlightHost) Reveal(command SpotlightResultCommand, _ *bool) error {
	b := host.browser
	if !filepath.IsAbs(command.Path) {
		return errors.New("invalid Spotlight result path")
	}
	switch command.Action {
	case "window":
		if _, err := os.Lstat(command.Path); err != nil {
			return err
		}
		return b.openWorkspaceWindow(true, command.Path)
	case "current", "tab":
		pane, found, err := b.workspace.RevealActivePath(command.Path, command.Action == "tab")
		if err != nil {
			return err
		}
		wailsruntime.EventsEmit(b.ctx, "xfolder:spotlight-reveal", pane, found)
		wailsruntime.WindowUnminimise(b.ctx)
		wailsruntime.WindowShow(b.ctx)
		return nil
	default:
		return errors.New("unknown Spotlight window action")
	}
}

type spotlightPipes struct{ input, output *os.File }

func (p spotlightPipes) Read(data []byte) (int, error)  { return p.input.Read(data) }
func (p spotlightPipes) Write(data []byte) (int, error) { return p.output.Write(data) }
func (p spotlightPipes) Close() error                   { return errors.Join(p.input.Close(), p.output.Close()) }

func connectSpotlightParent() (*rpc.Client, error) {
	syscall.CloseOnExec(3)
	syscall.CloseOnExec(4)
	pipe := spotlightPipes{input: os.NewFile(3, "Spotlight replies"), output: os.NewFile(4, "Spotlight requests")}
	for _, file := range []*os.File{pipe.input, pipe.output} {
		info, err := file.Stat()
		if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			pipe.Close()
			return nil, errors.New("Spotlight must open from an XFolder workspace window")
		}
	}
	return rpc.NewClient(pipe), nil
}

func (b *Browser) OpenSpotlightWindow() error {
	return b.openSpotlightWindow("")
}

func (b *Browser) openSpotlightWindow(tag string) error {
	if runtime.GOOS != "darwin" {
		return errors.New("Spotlight is available on macOS")
	}
	path, snapshot, err := b.workspace.WindowLaunch(true)
	if err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	readRequests, writeRequests, err := os.Pipe()
	if err != nil {
		return err
	}
	defer writeRequests.Close()
	readReplies, writeReplies, err := os.Pipe()
	if err != nil {
		readRequests.Close()
		return err
	}
	defer readReplies.Close()
	parent := spotlightPipes{input: readRequests, output: writeReplies}
	server := rpc.NewServer()
	if err := server.RegisterName("Spotlight", spotlightHost{browser: b}); err != nil {
		parent.Close()
		return err
	}
	command := exec.Command(executable, "--spotlight-window", path)
	command.Env = append(os.Environ(), "XFOLDER_SPOTLIGHT_TAG="+tag)
	command.Stdin = bytes.NewReader(snapshot)
	command.ExtraFiles = []*os.File{readReplies, writeRequests}
	started, err := b.startUtilityWindow("spotlight:"+tag, command)
	if err != nil || !started {
		parent.Close()
		return err
	}
	go server.ServeConn(parent)
	return nil
}

func (b *Browser) CloseSpotlightWindow() {
	if b.spotlightClient != nil {
		wailsruntime.Quit(b.ctx)
	}
}

func (b *Browser) SpotlightDefaultFolder() string { return b.workspace.ActiveDirectory() }

func (b *Browser) SpotlightInitialTag() string {
	if b.spotlightClient != nil {
		return os.Getenv("XFOLDER_SPOTLIGHT_TAG")
	}
	return ""
}

func spotlightWindowAssets(next http.Handler) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/" || request.URL.Path == "/index.html" {
			request = request.Clone(request.Context())
			request.URL.Path, request.URL.RawPath = "/spotlight-window.html", ""
		}
		next.ServeHTTP(response, request)
	})
}
