package main

import (
	"errors"
	"os/exec"
	"path/filepath"
)

func startTerminal(dir, application string) error {
	if application != "" {
		return startProcess(dir, application)
	}
	for _, candidate := range []string{"xdg-terminal-exec", "gnome-terminal", "konsole", "xfce4-terminal", "xterm"} {
		if program, err := exec.LookPath(candidate); err == nil {
			return startProcess(dir, program)
		}
	}
	return errors.New("no supported terminal was found")
}

func startEditor(path, application string) error {
	if application == "" {
		for _, candidate := range []string{"gnome-text-editor", "gedit", "kate", "mousepad"} {
			if program, err := exec.LookPath(candidate); err == nil {
				application = program
				break
			}
		}
	}
	if application == "" {
		return errors.New("no supported text editor was found")
	}
	return startProcess(filepath.Dir(path), application, path)
}

func revealLocal(path string) error { return openFile(filepath.Dir(path)) }

func startInteractive(dir, program string, args ...string) error {
	for _, terminal := range []struct{ name, separator string }{
		{"xdg-terminal-exec", "--"}, {"gnome-terminal", "--"}, {"konsole", "-e"}, {"xterm", "-e"},
	} {
		if executable, err := exec.LookPath(terminal.name); err == nil {
			return startProcess(dir, executable, append([]string{terminal.separator, program}, args...)...)
		}
	}
	return errors.New("no supported terminal was found")
}
