package main

import (
	"errors"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func startTerminal(dir, application string) error {
	if application != "" {
		return startProcess(dir, application)
	}
	var terminalErr error
	if terminal, err := exec.LookPath("wt.exe"); err == nil {
		command := exec.Command(terminal, "-d", dir)
		command.Dir = dir
		terminalErr = startTerminalLauncher(command)
		if terminalErr == nil {
			return nil
		}
	}
	if err := startNewConsole(commandPrompt(dir)); err != nil {
		return errors.Join(terminalErr, err)
	}
	return nil
}

func startTerminalLauncher(command *exec.Cmd) error {
	if err := command.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- command.Wait() }()
	// Windows Terminal launches or hands off to an existing instance. A failed
	// launcher can exit after CreateProcess has already reported success.
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	select {
	case err := <-exited:
		return err
	case <-timer.C:
		return nil
	}
}

func commandPrompt(dir string) *exec.Cmd {
	command := exec.Command("cmd.exe", "/D")
	command.Dir = dir
	command.SysProcAttr = &syscall.SysProcAttr{}
	if strings.HasPrefix(strings.ToUpper(dir), `\\?\UNC\`) {
		dir = `\\` + dir[len(`\\?\UNC\`):]
	}
	if strings.HasPrefix(dir, `\\`) && !strings.HasPrefix(dir, `\\?\`) {
		command.Dir = ""
		command.Env = append(command.Environ(), "XFOLDER_TERMINAL_DIRECTORY="+dir)
		// cmd.exe needs pushd for UNC directories. Keep the directory out of the command text.
		command.SysProcAttr.CmdLine = `cmd.exe /D /E:ON /V:OFF /K pushd "%XFOLDER_TERMINAL_DIRECTORY%"`
	}
	return command
}

func startEditor(path, application string) error {
	if application == "" {
		application = "notepad.exe"
	}
	return startProcess(filepath.Dir(path), application, path)
}

func revealLocal(path string) error { return startProcess("", "explorer.exe", "/select,"+path) }

func startInteractive(dir, program string, args ...string) error {
	command := exec.Command(program, args...)
	command.Dir = dir
	return startNewConsole(command)
}

func startNewConsole(command *exec.Cmd) error {
	if command.Err != nil {
		return command.Err
	}
	program, err := windows.UTF16PtrFromString(command.Path)
	if err != nil {
		return err
	}
	commandLine := windows.ComposeCommandLine(command.Args)
	if command.SysProcAttr != nil && command.SysProcAttr.CmdLine != "" {
		commandLine = command.SysProcAttr.CmdLine
	}
	args, err := windows.UTF16FromString(commandLine)
	if err != nil {
		return err
	}
	var directory *uint16
	if command.Dir != "" {
		directory, err = windows.UTF16PtrFromString(command.Dir)
		if err != nil {
			return err
		}
	}
	var env *uint16
	flags := uint32(windows.CREATE_NEW_CONSOLE)
	if command.Env != nil {
		values := command.Environ()
		sort.Slice(values, func(i, j int) bool {
			return strings.ToUpper(values[i]) < strings.ToUpper(values[j])
		})
		var block []uint16
		for _, value := range values {
			entry, err := windows.UTF16FromString(value)
			if err != nil {
				return err
			}
			block = append(block, entry...)
		}
		if len(block) == 0 {
			block = append(block, 0)
		}
		block = append(block, 0)
		env = &block[0]
		flags |= windows.CREATE_UNICODE_ENVIRONMENT
	}
	// A normal exec.Cmd with no attached streams supplies NUL handles. Let
	// Windows attach the new console's input and output to the interactive child.
	startup := windows.StartupInfo{Cb: uint32(unsafe.Sizeof(windows.StartupInfo{}))}
	var process windows.ProcessInformation
	if err := windows.CreateProcess(program, &args[0], nil, nil, false, flags, env, directory, &startup, &process); err != nil {
		return err
	}
	_ = windows.CloseHandle(process.Thread)
	_ = windows.CloseHandle(process.Process)
	return nil
}
