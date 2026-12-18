package browser

import (
	"errors"
	"slices"
	"strings"
	"unicode"
)

type CommandGroup struct {
	Command string `json:"command"`
	Group   string `json:"group"`
	Icon    string `json:"icon,omitempty"`
}

type CommandPreferences struct {
	HideDefaultToolbar    bool                `json:"hideDefaultToolbar"`
	HideDefaultMenu       bool                `json:"hideDefaultMenu"`
	HideMenuIcons         bool                `json:"hideMenuIcons"`
	HideMenuSelection     bool                `json:"hideMenuSelection"`
	CollapseQuickLaunches bool                `json:"collapseQuickLaunches,omitempty"`
	Global                []string            `json:"global"`
	Toolbar               []CommandGroup      `json:"toolbar"`
	Menu                  []CommandGroup      `json:"menu"`
	Shortcuts             map[string][]string `json:"shortcuts"`
}

func (w *Workspace) CommandPreferences() (CommandPreferences, error) {
	state, err := w.store.read()
	if state.Commands == nil {
		return CommandPreferences{}, err
	}
	// Older versions allowed these commands in custom menus and global hotkeys.
	// Don't let a retired command prevent registering the remaining shortcuts.
	prefs := state.Commands
	retired := func(id string) bool { return id == "shelf" || id == "floating-shelf" }
	remove := func(slot CommandGroup) bool { return retired(slot.Command) }
	if len(prefs.Toolbar) > 0 {
		prefs.Toolbar = slices.DeleteFunc(prefs.Toolbar, remove)
		if len(prefs.Toolbar) == 0 {
			prefs.HideDefaultToolbar = false
		}
	}
	if len(prefs.Menu) > 0 {
		prefs.Menu = slices.DeleteFunc(prefs.Menu, remove)
		if len(prefs.Menu) == 0 {
			prefs.HideDefaultMenu = false
		}
	}
	prefs.Global = slices.DeleteFunc(prefs.Global, retired)
	delete(prefs.Shortcuts, "shelf")
	delete(prefs.Shortcuts, "floating-shelf")
	return *prefs, err
}

func (w *Workspace) SaveCommandPreferences(prefs CommandPreferences) error {
	for _, items := range [][]CommandGroup{prefs.Toolbar, prefs.Menu} {
		if len(items) > 32 {
			return errors.New("at most 32 commands fit in a toolbar or menu")
		}
		seen := make([]string, 0, len(items))
		for _, item := range items {
			if item.Command == "" || len(item.Command) > 512 || len(item.Group) > 256 || slices.Contains(seen, item.Command) {
				return errors.New("command slots must use unique commands and a short group name")
			}
			if len(item.Icon) > 48 || strings.ContainsFunc(item.Icon, unicode.IsControl) {
				return errors.New("a menu icon must be a short symbol")
			}
			seen = append(seen, item.Command)
		}
	}
	bindings := make(map[string]bool)
	for id, keys := range prefs.Shortcuts {
		if id == "" || len(id) > 512 || len(keys) > 2 {
			return errors.New("a command may have at most two shortcut keys")
		}
		for _, key := range keys {
			if key != "" && (len(key) > 70 || bindings[key] || !strings.Contains(key, "+")) {
				return errors.New("duplicate or invalid shortcut")
			}
			if key != "" {
				bindings[key] = true
			}
		}
	}
	_, err := w.store.update(func(state *diskState) error {
		state.Commands = &prefs
		return nil
	})
	return err
}
