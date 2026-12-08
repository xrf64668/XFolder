package main

import "os/exec"

func startTerminal(dir, application string) error {
	if application == "" {
		application = "/System/Applications/Utilities/Terminal.app"
	}
	return exec.Command("/usr/bin/open", "-a", application, dir).Run()
}

func startEditor(path, application string) error {
	if application == "" {
		application = "/System/Applications/TextEdit.app"
	}
	return exec.Command("/usr/bin/open", "-a", application, path).Run()
}

func revealLocal(path string) error { return exec.Command("/usr/bin/open", "-R", path).Run() }

func startInteractive(_ string, program string, args ...string) error {
	const script = `on run argv
  set commandLine to ""
  repeat with argument in argv
    set commandLine to commandLine & " " & quoted form of (argument as text)
  end repeat
  tell application "Terminal"
    activate
    do script commandLine
  end tell
end run`
	parameters := append([]string{"-e", script, "--", program}, args...)
	return exec.Command("/usr/bin/osascript", parameters...).Run()
}
