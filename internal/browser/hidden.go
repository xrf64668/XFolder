package browser

import (
	"os"
	"strings"
)

func skipHidden(name string, info os.FileInfo, show, hideDSStore bool) bool {
	return hideDSStore && name == ".DS_Store" || !show && (strings.HasPrefix(name, ".") || systemHidden(info))
}

func (w *Workspace) hiddenInNewTab(current bool) bool {
	if w.hiddenScope == "application" {
		return w.globalHidden
	}
	return current
}

func (w *Workspace) setVisibleHidden(index int, show bool) error {
	switch w.hiddenScope {
	case "application", "window":
		if w.hiddenScope == "application" && w.rememberHidden {
			if _, err := w.store.update(func(state *diskState) error {
				state.GlobalHidden = show
				return nil
			}); err != nil {
				return err
			}
		}
		w.globalHidden = show
		for i := range w.panes {
			for _, tab := range w.panes[i].tabs {
				if _, err := tab.Apply(setHidden, showHiddenValue(show)); err != nil {
					return err
				}
			}
		}
	case "pane":
		for _, tab := range w.panes[index].tabs {
			if _, err := tab.Apply(setHidden, showHiddenValue(show)); err != nil {
				return err
			}
		}
	default:
		_, err := w.panes[index].selected().Apply(setHidden, showHiddenValue(show))
		return err
	}
	return nil
}

func showHiddenValue(show bool) string {
	if show {
		return "true"
	}
	return "false"
}

func (w *Workspace) loadHiddenSettings(state diskState) {
	prefs := state.browsePreferences()
	w.hiddenScope, w.rememberHidden, w.hideDSStore = prefs.HiddenScope, !prefs.ForgetHidden, prefs.HideDSStore
	w.globalHidden = w.rememberHidden && state.GlobalHidden
}

func (w *Workspace) applyTabHiddenOptions(tab *Pane, reset bool) error {
	show := w.hiddenInNewTab(tab.view.ShowHidden)
	if reset && !w.rememberHidden {
		show = false
	}
	if tab.view.ShowHidden == show && tab.view.HideDSStore == w.hideDSStore {
		return nil
	}
	tab.view.HideDSStore = w.hideDSStore
	_, err := tab.Apply(setHidden, showHiddenValue(show))
	return err
}

func (w *Workspace) syncHiddenSettings(state diskState) error {
	prefs := state.browsePreferences()
	settingsChanged := w.hiddenScope != prefs.HiddenScope || w.rememberHidden == prefs.ForgetHidden ||
		w.hideDSStore != prefs.HideDSStore
	globalChanged := prefs.HiddenScope == "application" && !prefs.ForgetHidden && w.globalHidden != state.GlobalHidden
	if !settingsChanged && !globalChanged {
		return nil
	}
	w.loadHiddenSettings(state)
	for index := range w.panes {
		for _, tab := range w.panes[index].tabs {
			if err := w.applyTabHiddenOptions(tab, false); err != nil {
				return err
			}
		}
	}
	return nil
}
