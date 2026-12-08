package main

import (
	"github.com/gdamore/tcell/v2"
	"xfolder/internal/browser"
)

func (ui *terminal) showLibrary(mode string) {
	ui.libraryMode, ui.libraryRow = mode, 0
	ui.libraryAction(browser.ListLibrary, "")
}

func (ui *terminal) libraryAction(action browser.LibraryAction, value string) bool {
	view, err := ui.workspace.Library(action, ui.active, value)
	if err != nil {
		ui.setMessage(browser.ErrorMessage(err), true)
		return false
	}
	ui.library, ui.stateError = view, view.StateError
	ui.libraryRow = max(0, min(ui.libraryRow, ui.librarySize()-1))
	switch action {
	case browser.OpenBookmark, browser.RestoreWorkspace:
		for index, pane := range view.Panes {
			ui.panes[index].setSnapshot(pane)
		}
		ui.active, ui.libraryMode = view.ActivePane, ""
		ui.setMessage("Opened", false)
	case browser.AddBookmark:
		ui.setMessage("Bookmark saved", false)
	case browser.SaveWorkspace:
		ui.setMessage("Workspace saved", false)
	case browser.RemoveBookmark, browser.RemoveWorkspace:
		ui.setMessage("Removed", false)
	}
	return true
}

func (ui *terminal) librarySize() int {
	if ui.libraryMode == "bookmarks" {
		return len(ui.library.Bookmarks)
	}
	return len(ui.library.Workspaces)
}

func (ui *terminal) handleLibraryKey(event *tcell.EventKey) {
	ui.setMessage("", false)
	size := ui.librarySize()
	switch event.Key() {
	case tcell.KeyEsc:
		ui.libraryMode = ""
	case tcell.KeyUp:
		ui.libraryRow = max(0, ui.libraryRow-1)
	case tcell.KeyDown:
		ui.libraryRow = max(0, min(ui.libraryRow+1, size-1))
	case tcell.KeyEnter, tcell.KeyDelete:
		if size == 0 {
			return
		}
		if ui.libraryMode == "bookmarks" {
			action := browser.OpenBookmark
			if event.Key() == tcell.KeyDelete {
				action = browser.RemoveBookmark
			}
			ui.libraryAction(action, ui.library.Bookmarks[ui.libraryRow].Path)
		} else {
			action := browser.RestoreWorkspace
			if event.Key() == tcell.KeyDelete {
				action = browser.RemoveWorkspace
			}
			ui.libraryAction(action, ui.library.Workspaces[ui.libraryRow])
		}
	case tcell.KeyRune:
		if event.Rune() != '+' {
			return
		}
		if ui.libraryMode == "bookmarks" {
			ui.libraryAction(browser.AddBookmark, "")
		} else {
			ui.editing, ui.savingWorkspace, ui.input = true, true, ""
		}
	}
}

func (ui *terminal) drawLibrary(width, height int) {
	base := tcell.StyleDefault
	bookmarks := ui.libraryMode == "bookmarks"
	title := "Saved workspaces"
	if bookmarks {
		title = "Directory bookmarks"
	}
	ui.write(1, 1, width-2, base.Bold(true), title)
	size := ui.librarySize()
	if size == 0 {
		ui.write(1, 3, width-2, base.Dim(true), "No entries. Press + to add one.")
	}
	rows := height - 6
	first := max(0, ui.libraryRow-rows+1)
	for index := first; index < min(size, first+rows); index++ {
		row := 3 + index - first
		style, prefix := base, "  "
		if index == ui.libraryRow {
			style, prefix = style.Reverse(true), "> "
		}
		if bookmarks {
			bookmark := ui.library.Bookmarks[index]
			if bookmark.Unavailable {
				prefix += "[Missing] "
			}
			ui.write(1, row, width-2, style, prefix+bookmark.Path)
		} else {
			ui.write(1, row, width-2, style, prefix+ui.library.Workspaces[index])
		}
	}
}
