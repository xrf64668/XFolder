package remote

import (
	"errors"
	"io"

	"golang.org/x/crypto/ssh"
)

// Shell owns one PTY channel. Closing it leaves the SFTP subsystem running.
type Shell struct {
	session *ssh.Session
	input   io.Writer
	output  *io.PipeReader
}

func (s *Session) OpenShell(id string, cols, rows int) (*Shell, error) {
	if id == "" || id != s.shellID {
		return nil, errors.New("服务器连接已变更，请重新打开 Shell")
	}
	session, err := s.transport.NewSession()
	if err != nil {
		return nil, err
	}
	if err := session.RequestPty("xterm-256color", rows, cols, ssh.TerminalModes{}); err != nil {
		session.Close()
		return nil, errors.New("服务器未允许分配交互式终端")
	}
	input, err := session.StdinPipe()
	if err != nil {
		session.Close()
		return nil, err
	}
	reader, writer := io.Pipe()
	session.Stdout, session.Stderr = writer, writer
	// Let the server launch the account's login shell. SFTP paths can be
	// chroot-relative and must never be interpolated into a shell command.
	if err := session.Shell(); err != nil {
		reader.Close()
		writer.Close()
		session.Close()
		return nil, errors.New("服务器拒绝打开 Shell，请确认此账户允许 SSH 终端登录")
	}
	go func() {
		_ = session.Wait()
		_ = writer.Close()
	}()
	return &Shell{session, input, reader}, nil
}

func (s *Shell) Read(p []byte) (int, error)  { return s.output.Read(p) }
func (s *Shell) Write(p []byte) (int, error) { return s.input.Write(p) }
func (s *Shell) Resize(cols, rows int) error { return s.session.WindowChange(rows, cols) }
func (s *Shell) Close() error {
	_ = s.output.Close()
	return s.session.Close()
}
