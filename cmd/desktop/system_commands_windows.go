package main

import (
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	hotkeyUser32   = windows.NewLazySystemDLL("user32.dll")
	hotkeyRegister = hotkeyUser32.NewProc("RegisterHotKey")
	hotkeyRemove   = hotkeyUser32.NewProc("UnregisterHotKey")
	hotkeyPeek     = hotkeyUser32.NewProc("PeekMessageW")
	hotkeyRead     = hotkeyUser32.NewProc("GetMessageW")
	hotkeyPost     = hotkeyUser32.NewProc("PostThreadMessageW")
	hotkeyLock     sync.Mutex
	hotkeyWorker   *hotkeyQueue
)

const (
	winHotkey    = 0x0312
	winHotkeySet = 0x8001
)

type hotkeyMessage struct {
	window         uintptr
	message        uint32
	wparam, lparam uintptr
	time           uint32
	pointX, pointY int32
	reserved       uint32
}

type winBinding struct {
	command string
	chord   winChord
}

type winChord struct {
	code      uintptr
	modifiers uintptr
}

type hotkeyChange struct {
	keys []winBinding
	done chan error
}

type hotkeyQueue struct {
	thread uint32
	change chan hotkeyChange
	closed chan struct{}
}

func setNativeMenuBar(bool, string) {}

func registerNativeBindings(keys []systemBinding) error {
	bindings := make([]winBinding, 0, len(keys))
	seen := make(map[winChord]bool, len(keys))
	for _, key := range keys {
		binding, err := mapWindowsBinding(key)
		if err != nil {
			return err
		}
		if seen[binding.chord] {
			return fmt.Errorf("duplicate Windows global shortcut %s", key.shortcut)
		}
		seen[binding.chord] = true
		bindings = append(bindings, binding)
	}
	hotkeyLock.Lock()
	defer hotkeyLock.Unlock()
	if hotkeyWorker == nil {
		if len(bindings) == 0 {
			return nil
		}
		queue := &hotkeyQueue{change: make(chan hotkeyChange, 1), closed: make(chan struct{})}
		ready := make(chan uint32)
		go queue.serve(ready)
		queue.thread = <-ready
		hotkeyWorker = queue
	}
	worker := hotkeyWorker
	change := hotkeyChange{keys: bindings, done: make(chan error, 1)}
	worker.change <- change
	if success, _, err := hotkeyPost.Call(uintptr(worker.thread), winHotkeySet, 0, 0); success == 0 {
		select {
		case <-worker.change:
		default:
		}
		return fmt.Errorf("could not update Windows global shortcuts: %w", err)
	}
	select {
	case err := <-change.done:
		return err
	case <-worker.closed:
		hotkeyWorker = nil
		return errors.New("the Windows shortcut message queue exited")
	}
}

func (queue *hotkeyQueue) serve(ready chan<- uint32) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(queue.closed)
	var message hotkeyMessage
	hotkeyPeek.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0, 0)
	ready <- windows.GetCurrentThreadId()
	active := make(map[winChord]uintptr)
	commands := make(map[uintptr]string)
	defer func() {
		for _, id := range active {
			hotkeyRemove.Call(0, id)
		}
	}()
	var next uintptr
	for {
		result, _, _ := hotkeyRead.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(result) <= 0 {
			return
		}
		switch message.message {
		case winHotkeySet:
			select {
			case change := <-queue.change:
				change.done <- updateWindowsBindings(change.keys, active, commands, &next)
			default:
			}
		case winHotkey:
			if id := commands[message.wparam]; id != "" {
				go emitNativeCommand(id)
			}
		}
	}
}

func updateWindowsBindings(keys []winBinding, active map[winChord]uintptr, commands map[uintptr]string, next *uintptr) error {
	desired := make(map[winChord]uintptr, len(keys))
	newCommands := make(map[uintptr]string, len(keys))
	var added []uintptr
	for _, key := range keys {
		id := active[key.chord]
		if id == 0 {
			for {
				*next = *next%0xbfff + 1
				if commands[*next] == "" && newCommands[*next] == "" {
					break
				}
			}
			id = *next
			if registered, _, err := hotkeyRegister.Call(0, id, key.chord.modifiers, key.chord.code); registered == 0 {
				for _, addedID := range added {
					hotkeyRemove.Call(0, addedID)
				}
				return fmt.Errorf("Windows could not register the shortcut for %s: %w", key.command, err)
			}
			added = append(added, id)
		}
		desired[key.chord] = id
		newCommands[id] = key.command
	}
	for chord, id := range active {
		if desired[chord] == 0 {
			hotkeyRemove.Call(0, id)
			delete(active, chord)
		}
	}
	for chord, id := range desired {
		active[chord] = id
	}
	clear(commands)
	for id, command := range newCommands {
		commands[id] = command
	}
	return nil
}

func mapWindowsBinding(key systemBinding) (winBinding, error) {
	parts := strings.Split(key.shortcut, "+")
	last := parts[len(parts)-1]
	code := map[string]uintptr{
		"Space": 0x20, "Period": 0xbe, "ArrowLeft": 0x25, "ArrowUp": 0x26,
		"ArrowRight": 0x27, "ArrowDown": 0x28,
	}[last]
	switch {
	case len(last) == 4 && strings.HasPrefix(last, "Key") && last[3] >= 'A' && last[3] <= 'Z':
		code = uintptr(last[3])
	case len(last) == 6 && strings.HasPrefix(last, "Digit") && last[5] >= '0' && last[5] <= '9':
		code = uintptr(last[5])
	case strings.HasPrefix(last, "F"):
		if number, err := strconv.Atoi(last[1:]); err == nil && number >= 1 && number <= 24 && number != 12 {
			code = 0x70 + uintptr(number-1)
		}
	}
	if code == 0 || len(parts) < 2 {
		return winBinding{}, fmt.Errorf("Windows has no global shortcut mapping for %s", key.shortcut)
	}
	modifiers := uintptr(0x4000)
	flags := map[string]uintptr{"Alt": 1, "Ctrl": 2, "Shift": 4, "Meta": 8}
	for _, name := range parts[:len(parts)-1] {
		flag := flags[name]
		if flag == 0 {
			return winBinding{}, fmt.Errorf("unknown Windows shortcut modifier %s", name)
		}
		modifiers |= flag
	}
	return winBinding{command: key.id, chord: winChord{code, modifiers}}, nil
}
