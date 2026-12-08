package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
	"xfolder/internal/browser"
)

type terminalSearch struct {
	open       bool
	pending    bool
	generation uint64
	request    browser.SearchRequest
	result     browser.SearchResult
	selected   int
	err        error
	cancel     context.CancelFunc
}

type searchUpdate struct {
	generation uint64
	result     browser.SearchResult
	err        error
}

func (ui *terminal) openSearch() {
	if ui.panes[ui.active].snapshot.MissingPath != "" {
		ui.setMessage("Search folder is unavailable", true)
		return
	}
	ui.search.open = true
	ui.search.request = browser.SearchRequest{Mode: "keyword"}
}

func (ui *terminal) closeSearch() {
	if ui.search.cancel != nil {
		ui.search.cancel()
	}
	ui.search = terminalSearch{generation: ui.search.generation + 1}
}

func (ui *terminal) startSearch() {
	s := &ui.search
	if s.cancel != nil {
		s.cancel()
	}
	s.generation++
	s.result, s.selected, s.err = browser.SearchResult{}, 0, nil
	request := s.request
	s.pending = request.Query != "" && (request.Mode != "keyword" || strings.TrimSpace(request.Query) != "")
	if !s.pending {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	pane, revision, generation := ui.active, ui.panes[ui.active].snapshot.Revision, s.generation
	go func() {
		result, err := ui.workspace.Search(ctx, pane, revision, request)
		if ctx.Err() == nil {
			ui.screen.PostEventWait(tcell.NewEventInterrupt(searchUpdate{generation: generation, result: result, err: err}))
		}
	}()
}

func (ui *terminal) finishSearch(event searchUpdate) {
	s := &ui.search
	if s.open && event.generation == s.generation {
		s.pending, s.result, s.err = false, event.result, event.err
	}
}

func (ui *terminal) handleSearchKey(event *tcell.EventKey) {
	s := &ui.search
	switch event.Key() {
	case tcell.KeyEsc:
		ui.closeSearch()
	case tcell.KeyF2:
		s.request.Mode = map[string]string{"keyword": "glob", "glob": "regex", "regex": "keyword"}[s.request.Mode]
		ui.startSearch()
	case tcell.KeyF3:
		s.request.Recursive = !s.request.Recursive
		ui.startSearch()
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		s.request.Query = dropLastGrapheme(s.request.Query)
		ui.startSearch()
	case tcell.KeyCtrlU:
		s.request.Query = ""
		ui.startSearch()
	case tcell.KeyUp:
		s.selected = max(0, s.selected-1)
	case tcell.KeyDown:
		s.selected = max(0, min(len(s.result.Hits)-1, s.selected+1))
	case tcell.KeyEnter:
		if s.pending || len(s.result.Hits) == 0 {
			return
		}
		pane := &ui.panes[ui.active]
		found, err := ui.workspace.RevealSearch(ui.active, pane.snapshot.Revision, s.result.Hits[s.selected].Relative)
		if err != nil {
			s.err = err
			return
		}
		pane.setSnapshot(found.Pane)
		if found.Selected >= 0 {
			pane.selectRow(found.Selected)
		}
		ui.stateError = found.Pane.StateError
		ui.closeSearch()
	case tcell.KeyRune:
		s.request.Query += string(event.Rune())
		ui.startSearch()
	}
}

func (ui *terminal) drawSearch(width, height int) {
	s := &ui.search
	base := tcell.StyleDefault
	ui.write(1, 1, width-2, base.Bold(true), "Search active folder · "+ui.panes[ui.active].snapshot.Path)
	scope := "Current folder"
	if s.request.Recursive {
		scope = "Including subfolders"
	}
	ui.write(1, 2, width-2, base, s.request.Mode+" · "+scope)
	const prefix = "Find: "
	query := screenText(s.request.Query)
	start := 0
	clusters := uniseg.NewGraphemes(query)
	for cells := uniseg.StringWidth(query); cells > width-len(prefix)-3 && clusters.Next(); cells -= clusters.Width() {
		_, start = clusters.Positions()
	}
	cursor := ui.write(1, 3, width-2, base.Bold(true), prefix+query[start:])
	ui.screen.ShowCursor(cursor, 3)
	status := fmt.Sprintf("%d matches", len(s.result.Hits))
	switch {
	case s.err != nil:
		status = browser.ErrorMessage(s.err)
	case s.pending:
		status = "Searching…"
	case s.request.Query == "":
		status = "Type to search by name"
	}
	if s.result.Limited {
		status += " · first 1000 only"
	}
	if s.result.Skipped > 0 {
		status += fmt.Sprintf(" · %d unreadable", s.result.Skipped)
	}
	ui.write(1, height-2, width-2, base, status)
	rows := height - 6
	first := max(0, s.selected-rows+1)
	for index := first; index < min(len(s.result.Hits), first+rows); index++ {
		style, marker := base, "  "
		if index == s.selected {
			style, marker = base.Reverse(true), "> "
		}
		ui.write(1, 4+index-first, width-2, style, marker+s.result.Hits[index].Relative)
	}
	ui.write(1, height-1, width-2, base, "F2 Matching mode | F3 Subfolders | ↑↓ Select | Enter Reveal | Esc Close")
}
