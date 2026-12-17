package main

import (
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	pty "github.com/aymanbagabas/go-pty"

	"xfolder/internal/remote"
)

type terminalPool struct {
	mu       sync.Mutex
	next     int
	sessions map[int]*terminalSession
	stopped  bool
}

type terminalSession struct {
	console interface {
		io.ReadWriteCloser
		Resize(int, int) error
	}
	cmd       *pty.Cmd
	output    chan string
	done      chan struct{}
	closeOnce sync.Once
}

type terminalInfo struct {
	ID    int    `json:"id"`
	Path  string `json:"path"`
	Shell string `json:"shell"`
}

func terminalShell() (string, []string) {
	if runtime.GOOS == "windows" {
		return filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe"), []string{"-NoLogo"}
	}
	shell := os.Getenv("SHELL")
	if !filepath.IsAbs(shell) {
		shell = "/bin/sh"
		if runtime.GOOS == "darwin" {
			shell = "/bin/zsh"
		}
	}
	if runtime.GOOS == "darwin" {
		return shell, []string{"-l", "-i"}
	}
	return shell, []string{"-i"}
}

func validateTerminalSize(cols, rows int) error {
	if cols < 1 || rows < 1 || cols > 4096 || rows > 4096 {
		return errors.New("无效的终端尺寸")
	}
	return nil
}

func (s *terminalSession) resize(cols, rows int) error {
	if err := validateTerminalSize(cols, rows); err != nil {
		return err
	}
	return s.console.Resize(cols, rows)
}

func (b *Browser) StartTerminal(pane int, revision uint64, row int, bookmark string, cols, rows int) (terminalInfo, error) {
	dir := bookmark
	var err error
	if bookmark != "" {
		err = b.workspace.BookmarkDirectory(bookmark)
	} else {
		dir, err = b.workspace.DirectoryForItem(pane, revision, row)
	}
	if err != nil {
		return terminalInfo{}, err
	}
	pool := &b.terminals
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if pool.stopped || len(pool.sessions) >= 12 {
		return terminalInfo{}, errors.New("无法新建终端，请先关闭其他会话")
	}
	console, err := pty.New()
	if err != nil {
		return terminalInfo{}, err
	}
	s := &terminalSession{console: console, output: make(chan string, 4), done: make(chan struct{})}
	if err := s.resize(cols, rows); err != nil {
		console.Close()
		return terminalInfo{}, err
	}
	shell, args := terminalShell()
	s.cmd = console.Command(shell, args...)
	s.cmd.Dir = dir
	s.cmd.Env = append(os.Environ(), "PWD="+dir, "TERM=xterm-256color", "COLORTERM=truecolor", "TERM_PROGRAM=XFolder")
	if runtime.GOOS == "darwin" && os.Getenv("LANG") == "" && os.Getenv("LC_CTYPE") == "" {
		s.cmd.Env = append(s.cmd.Env, "LC_CTYPE=UTF-8")
	}
	if err := s.cmd.Start(); err != nil {
		console.Close()
		return terminalInfo{}, err
	}
	// Only the child should hold the slave, so its exit delivers EOF after
	// the last bytes of output, even if the tab is currently hidden.
	if unix, ok := console.(pty.UnixPty); ok {
		unix.Slave().Close()
	}
	pool.register(s)
	go func() {
		_ = s.cmd.Wait()
		if runtime.GOOS == "windows" {
			s.closeConsole()
		}
	}()
	return terminalInfo{pool.next, dir, filepath.Base(shell)}, nil
}

// register is called with pool.mu held.
func (pool *terminalPool) register(s *terminalSession) {
	pool.next++
	if pool.sessions == nil {
		pool.sessions = make(map[int]*terminalSession)
	}
	pool.sessions[pool.next] = s
	go s.read()
}

func (b *Browser) StartServerShell(shellID string, cols, rows int) (terminalInfo, error) {
	if err := validateTerminalSize(cols, rows); err != nil {
		return terminalInfo{}, err
	}
	current, err := b.activeServer()
	if err != nil {
		return terminalInfo{}, err
	}
	server, ok := current.(*remote.Session)
	if !ok {
		return terminalInfo{}, errors.New("仅 SSH/SFTP 连接支持远程 Shell")
	}
	console, err := server.OpenShell(shellID, cols, rows)
	if err != nil {
		return terminalInfo{}, err
	}
	pool := &b.terminals
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if pool.stopped || len(pool.sessions) >= 12 {
		console.Close()
		return terminalInfo{}, errors.New("无法新建终端，请先关闭其他会话")
	}
	pool.register(&terminalSession{console: console, output: make(chan string, 4), done: make(chan struct{})})
	return terminalInfo{ID: pool.next, Shell: "SSH"}, nil
}

func (s *terminalSession) closeConsole() {
	s.closeOnce.Do(func() { _ = s.console.Close() })
}

func (s *terminalSession) read() {
	defer close(s.output)
	defer s.closeConsole()
	buf := make([]byte, 32768)
	for {
		n, err := s.console.Read(buf)
		if n > 0 {
			// Keep the bridge bounded and preserve split UTF-8 sequences.
			select {
			case s.output <- base64.StdEncoding.EncodeToString(buf[:n]):
			case <-s.done:
				// Drain ConPTY while ClosePseudoConsole is waiting.
			}
		}
		if err != nil {
			return
		}
	}
}

func (pool *terminalPool) get(id int) *terminalSession {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	return pool.sessions[id]
}

func (b *Browser) ReadTerminal(id int) string {
	if s := b.terminals.get(id); s != nil {
		select {
		case data := <-s.output:
			return data
		case <-s.done:
		}
	}
	return ""
}

func (b *Browser) WriteTerminal(id int, input string) error {
	s := b.terminals.get(id)
	if s == nil {
		return os.ErrClosed
	}
	_, err := s.console.Write([]byte(input))
	return err
}

func (b *Browser) ResizeTerminal(id, cols, rows int) error {
	if s := b.terminals.get(id); s != nil {
		return s.resize(cols, rows)
	}
	return os.ErrClosed
}

func (s *terminalSession) stop() {
	close(s.done)
	if s.cmd != nil {
		_ = s.cmd.Process.Kill()
	}
	s.closeConsole()
}

func (b *Browser) CloseTerminal(id int) {
	pool := &b.terminals
	pool.mu.Lock()
	s := pool.sessions[id]
	delete(pool.sessions, id)
	pool.mu.Unlock()
	if s != nil {
		s.stop()
	}
}

func (pool *terminalPool) shutdown() {
	pool.mu.Lock()
	pool.stopped = true
	sessions := pool.sessions
	pool.sessions = nil
	pool.mu.Unlock()
	for _, s := range sessions {
		s.stop()
	}
}
