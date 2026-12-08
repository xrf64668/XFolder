package browser

type SpotlightPreferences struct {
	Thumbnail string `json:"thumbnail"`
	Scope     string `json:"scope"`
	Folder    string `json:"folder"`
	Field     string `json:"field"`
	Join      string `json:"join"`
	Extension string `json:"extension"`
	UTI       string `json:"uti"`
	KeepOpen  bool   `json:"keepOpen"`
	Pinned    bool   `json:"pinned"`
}

func (w *Workspace) SpotlightPreferences() (SpotlightPreferences, error) {
	state, err := w.store.read()
	if state.Spotlight == nil {
		return SpotlightPreferences{Scope: "workspace", Field: "name", Join: "all"}, err
	}
	return *state.Spotlight, err
}

func (w *Workspace) SaveSpotlightPreferences(prefs SpotlightPreferences) error {
	_, err := w.store.update(func(state *diskState) error {
		state.Spotlight = &prefs
		return nil
	})
	return err
}
