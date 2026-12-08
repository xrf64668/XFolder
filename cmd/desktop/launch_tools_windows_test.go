package main

import (
	"slices"
	"strings"
	"testing"
)

func TestCommandPromptKeepsWindowsPathsOutOfShellText(t *testing.T) {
	local := commandPrompt(`C:\Documents and Settings`)
	if local.Dir != `C:\Documents and Settings` || local.SysProcAttr.CmdLine != "" {
		t.Fatalf("unexpected local working directory or shell command: %q %q", local.Dir, local.SysProcAttr.CmdLine)
	}
	for _, source := range []string{`\\server\share\A & B 100% !`, `\\?\UNC\server\share\A & B 100% !`} {
		remote := commandPrompt(source)
		if remote.Dir != "" || strings.Contains(remote.SysProcAttr.CmdLine, "A & B") ||
			!strings.Contains(remote.SysProcAttr.CmdLine, `/V:OFF /K pushd "%XFOLDER_TERMINAL_DIRECTORY%"`) ||
			!slices.Contains(remote.Env, `XFOLDER_TERMINAL_DIRECTORY=\\server\share\A & B 100% !`) {
			t.Fatalf("unexpected UNC command construction for %q: %q", source, remote.SysProcAttr.CmdLine)
		}
	}
}
