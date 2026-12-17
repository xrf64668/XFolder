package browser

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

type BrowsePreferences struct {
	ShowFileTemplates     bool   `json:"showFileTemplates"`
	DesktopLayer          bool   `json:"desktopLayer"`
	DesktopFolder         string `json:"desktopFolder"`
	DesktopWithoutIcons   bool   `json:"desktopWithoutIcons"`
	DesktopClickToShow    bool   `json:"desktopClickToShow,omitempty"`
	DesktopMenu           bool   `json:"desktopMenu,omitempty"`
	TouchBar              bool   `json:"touchBar"`
	MenuBar               bool   `json:"menuBar"`
	MenuBarFolder         bool   `json:"menuBarFolder"`
	HiddenScope           string `json:"hiddenScope"`
	ForgetHidden          bool   `json:"forgetHidden"`
	HideDSStore           bool   `json:"hideDSStore"`
	WindowsKeys           bool   `json:"windowsKeys"`
	Preview               string `json:"preview"`
	Theme                 string `json:"theme,omitempty"`
	NightPalette          string `json:"nightPalette,omitempty"`
	FontScale             string `json:"fontScale,omitempty"`
	HideStatus            bool   `json:"hideStatus"`
	FolderSizes           bool   `json:"folderSizes"`
	DoubleClickParent     bool   `json:"doubleClickParent"`
	StartupPath           string `json:"startupPath"`
	StartupLayout         Layout `json:"startupLayout"`
	StartupView           string `json:"startupView"`
	IconSize              string `json:"iconSize"`
	PaneFocusContrast     string `json:"paneFocusContrast,omitempty"`
	HighlightPaneAddress  bool   `json:"highlightPaneAddress,omitempty"`
	HidePaneBorder        bool   `json:"hidePaneBorder,omitempty"`
	SquarePaneCorners     bool   `json:"squarePaneCorners,omitempty"`
	HideVolumeCapacity    bool   `json:"hideVolumeCapacity"`
	HideVolumes           bool   `json:"hideVolumes"`
	HideSidebarBookmarks  bool   `json:"hideSidebarBookmarks"`
	HideSidebarWorkspaces bool   `json:"hideSidebarWorkspaces"`
	HideSidebarShelf      bool   `json:"hideSidebarShelf"`
	HideSidebarRename     bool   `json:"hideSidebarRename,omitempty"`
	HideSidebarStart      bool   `json:"hideSidebarStart,omitempty"`
	HideSidebarServers    bool   `json:"hideSidebarServers,omitempty"`
	ShowFinderFavorites   bool   `json:"showFinderFavorites,omitempty"`
	ShowFinderSearches    bool   `json:"showFinderSearches,omitempty"`
	ShowFinderTags        bool   `json:"showFinderTags,omitempty"`
	FinderActivity        bool   `json:"finderActivity,omitempty"`
	TrackRecentFolders    bool   `json:"trackRecentFolders,omitempty"`
	TrackRecentFiles      bool   `json:"trackRecentFiles,omitempty"`
	RecentIncludeHidden   bool   `json:"recentIncludeHidden,omitempty"`
	SidebarSide           string `json:"sidebarSide"`
	SidebarMirror         bool   `json:"sidebarMirror,omitempty"`
	SidebarOwnPane        bool   `json:"sidebarOwnPane,omitempty"`
	SidebarMonochrome     bool   `json:"sidebarMonochrome,omitempty"`
	AutoHideUnmount       bool   `json:"autoHideUnmount,omitempty"`
	SkipUnmountConfirm    bool   `json:"skipUnmountConfirm,omitempty"`
	ConfirmBookmarkDrop   bool   `json:"confirmBookmarkDrop,omitempty"`
	ForgetBookmarkGroups  bool   `json:"forgetBookmarkGroups,omitempty"`
	StartupWorkspace      string `json:"startupWorkspace"`
	TerminalApplication   string `json:"terminalApplication"`
	EditorApplication     string `json:"editorApplication"`
	AdvancedRename        bool   `json:"advancedRename"`
	Temporary             bool   `json:"temporary"`
}

const defaultFontScale = "100"

func validFontScale(scale string) bool {
	switch scale {
	case "80", "90", defaultFontScale, "110", "120", "130", "140":
		return true
	default:
		return false
	}
}

func (s diskState) fontScale() string {
	if s.Browse != nil && validFontScale(s.Browse.FontScale) {
		return s.Browse.FontScale
	}
	return defaultFontScale
}

func (w *Workspace) FontScale() (string, error) {
	state, err := w.store.read()
	return state.fontScale(), err
}

func (s diskState) browsePreferences() BrowsePreferences {
	if s.Browse == nil {
		return BrowsePreferences{HiddenScope: "tab", Preview: "pane", StartupLayout: Automatic, StartupView: "list", IconSize: "medium", SidebarSide: "left", StartupWorkspace: "last", FontScale: defaultFontScale}
	}
	prefs := *s.Browse
	prefs.FontScale = s.fontScale()
	if prefs.Preview == "" {
		prefs.Preview = "pane"
	}
	if prefs.HiddenScope == "" {
		prefs.HiddenScope = "tab"
	}
	if prefs.StartupWorkspace == "" {
		prefs.StartupWorkspace = "last"
	}
	return prefs
}

func (w *Workspace) SaveBrowsePreferences(prefs BrowsePreferences) error {
	switch prefs.Theme {
	case "", "light", "dark":
	default:
		return fmt.Errorf("invalid theme")
	}
	switch prefs.NightPalette {
	case "", "ocean", "pine", "mocha", "plum", "onyx":
	default:
		return fmt.Errorf("invalid night palette")
	}
	if prefs.FontScale != "" && !validFontScale(prefs.FontScale) {
		return fmt.Errorf("invalid font scale")
	}
	switch prefs.HiddenScope {
	case "", "tab", "pane", "window", "application":
	default:
		return fmt.Errorf("unknown hidden-item scope")
	}
	switch prefs.Preview {
	case "off", "shared", "shared-right", "pane":
	default:
		return fmt.Errorf("invalid preview mode")
	}
	if prefs.StartupLayout.paneCount() == 0 || !validViewMode(prefs.StartupView) || prefs.StartupView == "" {
		return fmt.Errorf("invalid default layout or view")
	}
	for _, application := range []string{prefs.TerminalApplication, prefs.EditorApplication} {
		if application != "" && !filepath.IsAbs(application) {
			return fmt.Errorf("custom application paths must be absolute")
		}
	}
	if prefs.DesktopFolder != "" && !filepath.IsAbs(prefs.DesktopFolder) {
		return fmt.Errorf("desktop folder must be an absolute path")
	}
	if prefs.StartupPath != "" && !filepath.IsAbs(prefs.StartupPath) {
		return fmt.Errorf("default folder must be an absolute path")
	}
	if prefs.IconSize != "small" && prefs.IconSize != "medium" && prefs.IconSize != "large" {
		return fmt.Errorf("invalid icon size")
	}
	switch prefs.PaneFocusContrast {
	case "", "subtle", "strong":
	default:
		return fmt.Errorf("invalid pane focus contrast")
	}
	if prefs.SidebarSide != "left" && prefs.SidebarSide != "right" && prefs.SidebarSide != "both" {
		return fmt.Errorf("invalid sidebar position")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	saved, err := w.store.update(func(state *diskState) error {
		switch prefs.StartupWorkspace {
		case "", "last", "new":
		default:
			name, ok := strings.CutPrefix(prefs.StartupWorkspace, "named:")
			if !ok || !slices.ContainsFunc(state.Workspaces, func(item namedWorkspace) bool { return item.Name == name }) {
				return fmt.Errorf("saved startup workspace was not found")
			}
		}
		if !prefs.TrackRecentFolders {
			state.RecentFolders = nil
		}
		if !prefs.TrackRecentFiles {
			state.RecentFiles = nil
		}
		if prefs.ForgetHidden {
			state.GlobalHidden = false
		}
		if prefs.FontScale == "" {
			prefs.FontScale = state.fontScale()
		}
		state.Browse = &prefs
		return nil
	})
	if err == nil && !w.terminal {
		if err := w.syncHiddenSettings(saved); err != nil {
			return err
		}
		w.temporary = prefs.Temporary || w.separateWindow
		if !w.temporary {
			w.saveSession()
		}
	}
	return err
}
