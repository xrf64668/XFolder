package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
	"xfolder/internal/browser"
	"xfolder/internal/fileops"
)

type paneView struct {
	snapshot browser.Snapshot
	selected int
	offset   int
	marked   map[string]bool
}

const undoAction = fileops.Action("undo")

type terminal struct {
	screen          tcell.Screen
	workspace       *browser.Workspace
	panes           [2]paneView
	active          int
	editing         bool
	input           string
	pending         *browser.Operation
	pendingUndo     string
	cancel          context.CancelFunc
	workerDone      chan struct{}
	message         string
	messageError    bool
	details         string
	stateError      string
	libraryMode     string
	library         browser.LibraryView
	libraryRow      int
	savingWorkspace bool
	search          terminalSearch
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Println("Usage: xfolder-tui [--state file] [left-folder [right-folder]]")
		return nil
	}
	workspace, err := browser.LaunchTerminal(args, [2]string{".", "."})
	if err != nil {
		return err
	}
	initial, err := workspace.Library(browser.ListLibrary, 0, "")
	if err != nil {
		return err
	}
	ui := &terminal{workspace: workspace, active: initial.ActivePane, stateError: initial.StateError}
	for index := range ui.panes {
		ui.panes[index].snapshot = initial.Panes[index]
	}

	screen, err := tcell.NewScreen()
	if err != nil {
		return err
	}
	if err := screen.Init(); err != nil {
		return err
	}
	defer screen.Fini()
	defer ui.closeSearch()
	ui.screen = screen
	for {
		ui.draw()
		switch event := screen.PollEvent().(type) {
		case nil:
			if ui.cancel != nil {
				ui.cancel()
				<-ui.workerDone
			}
			return nil
		case *tcell.EventResize:
			screen.Sync()
		case *tcell.EventInterrupt:
			if result, ok := event.Data().(browser.OperationResult); ok {
				ui.finishOperation(result)
			}
			if result, ok := event.Data().(searchUpdate); ok {
				ui.finishSearch(result)
			}
		case *tcell.EventKey:
			if !ui.handleKey(event) {
				return nil
			}
		}
	}
}

func (ui *terminal) handleKey(event *tcell.EventKey) bool {
	if ui.cancel != nil {
		if event.Key() == tcell.KeyEsc || event.Key() == tcell.KeyCtrlC {
			ui.cancel()
			ui.setMessage("Cancelling and cleaning up…", false)
		}
		return true
	}
	if event.Key() == tcell.KeyCtrlC {
		return false
	}
	if ui.search.open {
		ui.handleSearchKey(event)
		return true
	}
	if ui.editing {
		ui.editPrompt(event)
		return true
	}
	if ui.libraryMode != "" {
		ui.handleLibraryKey(event)
		return true
	}
	if ui.pending != nil {
		switch event.Key() {
		case tcell.KeyEsc:
			ui.pending = nil
			ui.pendingUndo = ""
			ui.setMessage("Operation cancelled", false)
		case tcell.KeyEnter:
			ui.runOperation()
		}
		return true
	}
	ui.setMessage("", false)
	ui.details = ""
	pane := &ui.panes[ui.active]
	_, height := ui.screen.Size()
	switch event.Key() {
	case tcell.KeyTab, tcell.KeyBacktab:
		ui.active = 1 - ui.active
		ui.stateError = ui.workspace.Focus(ui.active)
	case tcell.KeyUp:
		pane.selectRow(pane.selected - 1)
	case tcell.KeyDown:
		pane.selectRow(pane.selected + 1)
	case tcell.KeyPgUp:
		pane.selectRow(pane.selected - max(1, height-6))
	case tcell.KeyPgDn:
		pane.selectRow(pane.selected + max(1, height-6))
	case tcell.KeyHome:
		pane.selectRow(0)
	case tcell.KeyEnd:
		pane.selectRow(len(pane.snapshot.Entries) - 1)
	case tcell.KeyLeft:
		ui.navigate(browser.Back, "")
	case tcell.KeyRight:
		ui.navigate(browser.Forward, "")
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		ui.navigate(browser.Parent, "")
	case tcell.KeyF5:
		ui.navigate(browser.Refresh, "")
	case tcell.KeyCtrlL:
		ui.editing = true
		ui.input = ""
	case tcell.KeyCtrlF:
		ui.openSearch()
	case tcell.KeyEsc:
		pane.marked = nil
	case tcell.KeyEnter:
		entry, ok := pane.currentEntry()
		if ok && entry.Directory {
			ui.navigate(browser.Enter, entry.Name)
		}
	case tcell.KeyRune:
		switch unicode.ToLower(event.Rune()) {
		case ' ':
			if entry, ok := pane.currentEntry(); ok {
				if pane.marked[entry.Name] {
					delete(pane.marked, entry.Name)
				} else {
					if pane.marked == nil {
						pane.marked = make(map[string]bool)
					}
					pane.marked[entry.Name] = true
				}
			}
		case 'q':
			return false
		case 'h':
			ui.navigate(browser.ToggleHidden, "")
		case '~':
			ui.navigate(browser.Home, "")
		case 'n':
			ui.promptOperation(fileops.Mkdir)
		case 'r':
			ui.promptOperation(fileops.Rename)
		case 'c':
			ui.promptOperation(fileops.Copy)
		case 'm':
			ui.promptOperation(fileops.Move)
		case 'd':
			ui.promptOperation(fileops.Remove)
		case 'x':
			if fileops.SystemTrashAvailable {
				ui.promptOperation(fileops.Trash)
			} else {
				ui.setMessage("System Trash is unavailable. D moves to the recovery area.", true)
			}
		case 'u':
			ui.promptUndo()
		case 't':
			ui.navigate(browser.NewTab, "")
		case 'w':
			ui.navigate(browser.CloseTab, strconv.Itoa(pane.snapshot.ActiveTab))
		case '[', ']':
			step := 1
			if event.Rune() == '[' {
				step = -1
			}
			tabs := len(pane.snapshot.Tabs)
			next := (pane.snapshot.ActiveTab + step + tabs) % tabs
			ui.navigate(browser.SelectTab, strconv.Itoa(next))
		case 'b':
			ui.showLibrary("bookmarks")
		case 's':
			ui.showLibrary("workspaces")
		case 'a':
			ui.navigate(browser.AdoptFolder, "")
		}
	}
	return true
}

func (ui *terminal) editPrompt(event *tcell.EventKey) {
	switch event.Key() {
	case tcell.KeyEsc:
		ui.editing = false
		ui.pending = nil
		ui.savingWorkspace = false
		ui.setMessage("", false)
	case tcell.KeyEnter:
		if ui.savingWorkspace {
			if ui.libraryAction(browser.SaveWorkspace, ui.input) {
				ui.editing, ui.savingWorkspace = false, false
			}
		} else if ui.pending != nil {
			ui.pending.Name = ui.input
			ui.runOperation()
		} else {
			ui.navigate(browser.GoTo, ui.input)
			ui.editing = ui.messageError
		}
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		ui.input = dropLastGrapheme(ui.input)
		ui.setMessage("", false)
	case tcell.KeyCtrlU:
		ui.input = ""
		ui.setMessage("", false)
	case tcell.KeyRune:
		ui.input += string(event.Rune())
		ui.setMessage("", false)
	}
}

func dropLastGrapheme(input string) string {
	clusters := uniseg.NewGraphemes(input)
	last := 0
	for clusters.Next() {
		last, _ = clusters.Positions()
	}
	return input[:last]
}

func (ui *terminal) navigate(action browser.Action, value string) {
	snapshot, err := ui.workspace.Navigate(ui.active, action, value)
	if err != nil {
		ui.setMessage(browser.ErrorMessage(err), true)
		return
	}
	ui.setMessage("", false)
	ui.stateError = snapshot.StateError
	ui.panes[ui.active].setSnapshot(snapshot)
	if action == browser.ToggleHidden {
		other := 1 - ui.active
		if next, err := ui.workspace.Navigate(other, browser.View, ""); err == nil {
			ui.panes[other].setSnapshot(next)
		}
	}
}

func (pane *paneView) setSnapshot(snapshot browser.Snapshot) {
	previous, hasPrevious := pane.currentEntry()
	if snapshot.Path != pane.snapshot.Path || snapshot.TabID != pane.snapshot.TabID {
		pane.selected = 0
		pane.offset = 0
		pane.marked = nil
	} else if hasPrevious {
		for index, entry := range snapshot.Entries {
			if entry.Name == previous.Name {
				pane.selected = index
				break
			}
		}
	}
	if len(pane.marked) > 0 {
		marked := make(map[string]bool, len(pane.marked))
		for _, entry := range snapshot.Entries {
			if pane.marked[entry.Name] {
				marked[entry.Name] = true
			}
		}
		pane.marked = marked
	}
	pane.snapshot = snapshot
	pane.selectRow(pane.selected)
}

func (ui *terminal) setMessage(message string, isError bool) {
	ui.message, ui.messageError = message, isError
}

func (ui *terminal) promptOperation(action fileops.Action) {
	pane, other := &ui.panes[ui.active], &ui.panes[1-ui.active]
	if pane.snapshot.MissingPath != "" || (action == fileops.Copy || action == fileops.Move) && other.snapshot.MissingPath != "" {
		ui.setMessage("Confirm the fallback folder with A before file operations", true)
		return
	}
	entry, selected := pane.currentEntry()
	if action != fileops.Mkdir && !selected {
		ui.setMessage("Select a file or folder first", true)
		return
	}
	ui.pending = &browser.Operation{
		Action: action, Pane: ui.active, SourceRevision: pane.snapshot.Revision,
		TargetRevision: other.snapshot.Revision, Row: pane.selected,
	}
	switch action {
	case fileops.Mkdir, fileops.Rename:
		ui.editing = true
		ui.input = ""
		if action == fileops.Rename {
			ui.input = entry.Name
		}
	case fileops.Copy, fileops.Move, fileops.Remove, fileops.Trash:
		side := [2]string{"Left", "Right"}[1-ui.active]
		for row, item := range pane.snapshot.Entries {
			if pane.marked[item.Name] {
				ui.pending.Rows = append(ui.pending.Rows, row)
			}
		}
		source := strconv.Quote(entry.Name)
		if len(ui.pending.Rows) == 1 {
			source = strconv.Quote(pane.snapshot.Entries[ui.pending.Rows[0]].Name)
		} else if len(ui.pending.Rows) > 1 {
			source = fmt.Sprintf("%d marked items", len(ui.pending.Rows))
		}
		switch action {
		case fileops.Remove:
			ui.setMessage(fmt.Sprintf("Move %s to the recovery area?", source), false)
		case fileops.Trash:
			ui.setMessage(fmt.Sprintf("Move %s to system Trash?", source), false)
		default:
			ui.setMessage(fmt.Sprintf("%s %s to %s pane?", action, source, side), false)
		}
	}
}

func (ui *terminal) promptUndo() {
	items, err := ui.workspace.FileOperationHistory()
	if err != nil {
		ui.setMessage(browser.ErrorMessage(err), true)
		return
	}
	for _, item := range items {
		if item.Undoable > 0 {
			ui.pendingUndo = item.ID
			ui.pending = &browser.Operation{Pane: ui.active, Action: undoAction}
			ui.setMessage(fmt.Sprintf("Undo %s (%d recorded items)? Enter to confirm", item.Action, item.Undoable), false)
			return
		}
	}
	ui.setMessage("There are no recorded changes to undo", false)
}

func (ui *terminal) runOperation() {
	ctx, cancel := context.WithCancel(context.Background())
	ui.cancel = cancel
	done := make(chan struct{})
	ui.workerDone = done
	ui.editing = false
	request := *ui.pending
	undoID := ui.pendingUndo
	ui.setMessage("Working…", false)
	go func() {
		var result browser.OperationResult
		if request.Action == undoAction {
			result = ui.workspace.UndoOperation(ctx, undoID)
		} else {
			result = ui.workspace.Operate(ctx, request)
		}
		close(done)
		ui.screen.PostEventWait(tcell.NewEventInterrupt(result))
	}()
}

func (ui *terminal) finishOperation(result browser.OperationResult) {
	ui.cancel()
	ui.cancel = nil
	ui.workerDone = nil
	request := *ui.pending
	ui.pending = nil
	ui.pendingUndo = ""
	for index, snapshot := range result.Panes {
		ui.panes[index].setSnapshot(snapshot)
	}
	ui.stateError = result.Panes[request.Pane].StateError
	message := map[fileops.Action]string{fileops.Mkdir: "Folder created", fileops.Rename: "Renamed", fileops.Copy: "Copied", fileops.Move: "Moved", fileops.Remove: "Moved to recovery area", fileops.Trash: "Moved to system Trash", undoAction: "Undone"}[request.Action]
	isError := result.Error != ""
	switch result.Code {
	case "conflict":
		message = "Destination already exists. Operation stopped."
	case "cancelled":
		message, isError = "Operation cancelled", false
	default:
		if isError {
			message = result.Error
		}
	}
	if result.File.RecoveryPath != "" {
		path := result.File.RecoveryPath
		if relative, err := filepath.Rel(ui.panes[request.Pane].snapshot.Path, path); err == nil && filepath.IsLocal(relative) {
			path = relative
		}
		ui.details = "Original in source pane: " + path
	}
	if len(result.Recoveries) > 1 {
		ui.details = fmt.Sprintf("%d originals in source pane .xfolder-recovery-* folders", len(result.Recoveries))
	} else if result.File.RecoveryPath == "" && len(result.Recoveries) == 1 {
		ui.details = "Original saved at " + result.Recoveries[0]
	}
	if len(request.Rows) > 1 {
		message += fmt.Sprintf(" | %d/%d completed", result.Completed, len(request.Rows))
	} else if request.Action == undoAction && result.Completed > 0 {
		message += fmt.Sprintf(" | %d completed", result.Completed)
	}
	for index, refreshError := range result.RefreshError {
		if refreshError != "" {
			message += fmt.Sprintf(" | %s refresh: %s", [2]string{"Left", "Right"}[index], refreshError)
			isError = true
		}
	}
	ui.setMessage(message, isError)
}

func (pane *paneView) currentEntry() (browser.Entry, bool) {
	if len(pane.snapshot.Entries) == 0 {
		return browser.Entry{}, false
	}
	return pane.snapshot.Entries[pane.selected], true
}

func (pane *paneView) selectRow(index int) {
	pane.selected = max(0, min(index, len(pane.snapshot.Entries)-1))
}

func (ui *terminal) draw() {
	screen := ui.screen
	width, height := screen.Size()
	screen.Clear()
	screen.HideCursor()
	plain := tcell.StyleDefault
	accent := plain.Foreground(tcell.ColorGreen).Bold(true)
	if width < 24 || height < 8 {
		ui.write(0, 0, width, plain, "Resize terminal (Q exits)")
		screen.Show()
		return
	}

	ui.write(1, 0, width-2, accent, "XFolder  /  Local files")
	if ui.search.open {
		ui.drawSearch(width, height)
		screen.Show()
		return
	}
	if ui.libraryMode != "" {
		ui.drawLibrary(width, height)
	} else if width < 64 {
		ui.drawPane(ui.active, 1, width-2, height)
	} else {
		middle := width / 2
		for row := 1; row < height-2; row++ {
			screen.Put(middle, row, "│", plain.Dim(true))
		}
		ui.drawPane(0, 1, middle-2, height)
		ui.drawPane(1, middle+2, width-middle-3, height)
	}

	help := "Ctrl+F Search | T New tab | [ ] Tabs | B Bookmarks | N/R/C/M Files | D Recover | X Trash | U Undo | Tab Pane | Q Quit"
	if width < uniseg.StringWidth(help)+2 {
		help = "T Tab [ ] W Close B Marks S Workspaces Q"
	}
	if ui.libraryMode != "" {
		help = "+ Add / Save | Enter Open | Delete Remove | Esc Back"
	}
	helpStyle := plain
	if ui.editing {
		prefix := "Path: "
		if ui.pending != nil {
			prefix = "New name: "
		}
		if ui.savingWorkspace {
			prefix = "Workspace name: "
		}
		available := width - uniseg.StringWidth(prefix) - 3
		path := screenText(ui.input)
		clusters := uniseg.NewGraphemes(path)
		start := 0
		for cells := uniseg.StringWidth(path); cells > available && clusters.Next(); cells -= clusters.Width() {
			_, start = clusters.Positions()
		}
		cursor := ui.write(1, height-2, width-2, accent, prefix+path[start:])
		screen.ShowCursor(cursor, height-2)
		help = "Enter Confirm | Ctrl+U Clear | Esc Cancel"
		if ui.message != "" {
			help, helpStyle = ui.message, plain.Foreground(tcell.ColorRed)
		}
	} else {
		switch {
		case ui.cancel != nil:
			help = "Esc Cancel"
		case ui.pending != nil:
			help = "Enter Confirm | Esc Cancel"
		case ui.details != "":
			help = ui.details
		}
		messageStyle := accent
		if ui.messageError {
			messageStyle = plain.Foreground(tcell.ColorRed)
		}
		message := ui.message
		if message == "" && ui.stateError != "" {
			message, messageStyle = "State unavailable: "+ui.stateError, plain.Foreground(tcell.ColorRed)
		}
		ui.write(1, height-2, width-2, messageStyle, message)
	}
	ui.write(1, height-1, width-2, helpStyle, help)
	screen.Show()
}

func (ui *terminal) drawPane(index, x, width, height int) {
	pane := &ui.panes[index]
	plain := tcell.StyleDefault
	label := [2]string{"Left", "Right"}[index]
	if index == ui.active {
		label = "> " + label
	}
	ui.write(x, 1, width, plain.Bold(true), label)
	tabNames := make([]string, 0, len(pane.snapshot.Tabs))
	for index, tab := range pane.snapshot.Tabs {
		name := filepath.Base(tab.Path)
		if tab.Unavailable {
			name = "!" + name
		}
		if index == pane.snapshot.ActiveTab {
			name = "[" + name + "]"
		}
		tabNames = append(tabNames, name)
	}
	tabs := strings.Join(tabNames, "  ")
	if uniseg.StringWidth(tabs) > width && len(tabNames) > 0 {
		tabs = fmt.Sprintf("%d/%d %s", pane.snapshot.ActiveTab+1, len(tabNames), tabNames[pane.snapshot.ActiveTab])
	}
	ui.write(x, 2, width, plain.Bold(true), tabs)
	ui.write(x, 3, width, plain, pane.snapshot.Path)
	firstRow := 4
	if pane.snapshot.MissingPath != "" {
		ui.write(x, firstRow, width, plain.Foreground(tcell.ColorYellow), "Missing: "+filepath.Base(pane.snapshot.MissingPath)+" | F5 retry · A use fallback")
		firstRow++
	}

	rows := max(0, height-3-firstRow)
	pane.offset = min(pane.offset, max(0, len(pane.snapshot.Entries)-rows))
	if pane.selected < pane.offset {
		pane.offset = pane.selected
	} else if pane.selected >= pane.offset+rows {
		pane.offset = pane.selected - rows + 1
	}
	if len(pane.snapshot.Entries) == 0 && rows > 0 {
		ui.write(x, firstRow, width, plain.Dim(true), "Empty folder")
	}
	for row := 0; row < rows && pane.offset+row < len(pane.snapshot.Entries); row++ {
		entry := pane.snapshot.Entries[pane.offset+row]
		style, prefix := plain, "  "
		name := entry.Name
		if entry.Directory {
			style = style.Foreground(tcell.ColorGreen)
			name += string(os.PathSeparator)
		}
		if entry.Symlink {
			name += " @"
		}
		if pane.marked[entry.Name] {
			style, prefix = style.Bold(true), "* "
		}
		if pane.offset+row == pane.selected && index == ui.active {
			style = style.Reverse(true)
			if prefix == "  " {
				prefix = "> "
			}
			ui.screen.PutStrStyled(x, firstRow+row, strings.Repeat(" ", width), style)
		}
		ui.write(x, firstRow+row, width, style, prefix+name)
	}
	status := fmt.Sprintf("%d items", len(pane.snapshot.Entries))
	if pane.snapshot.ShowHidden {
		status += " | dotfiles shown"
	}
	if len(pane.marked) > 0 {
		status += fmt.Sprintf(" | %d marked", len(pane.marked))
	}
	if entry, ok := pane.currentEntry(); ok && !entry.Directory && entry.HasInfo {
		status += fmt.Sprintf(" | %d B | %s", entry.Size, entry.Modified.Format("2006-01-02 15:04"))
	}
	ui.write(x, height-3, width, plain.Dim(true), status)
}

func (ui *terminal) write(x, y, width int, style tcell.Style, text string) int {
	end := x + width
	clusters := uniseg.NewGraphemes(screenText(text))
	for clusters.Next() {
		if x+clusters.Width() > end {
			break
		}
		_, cells := ui.screen.Put(x, y, clusters.Str(), style)
		x += cells
	}
	return x
}

func screenText(text string) string {
	return strings.Map(func(char rune) rune {
		if unicode.IsControl(char) {
			return '�'
		}
		return char
	}, text)
}
