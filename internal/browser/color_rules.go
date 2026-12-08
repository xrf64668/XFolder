package browser

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

type FileColorRule struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Contains    string `json:"contains"`
	NameMatch   string `json:"nameMatch,omitempty"`
	Extensions  string `json:"extensions"`
	MinBytes    int64  `json:"minBytes"`
	MaxBytes    int64  `json:"maxBytes"`
	After       string `json:"after"`
	Before      string `json:"before"`
	ModifiedAge string `json:"modifiedAge,omitempty"`
	CreatedAge  string `json:"createdAge,omitempty"`
	AddedAge    string `json:"addedAge,omitempty"`
	Width       string `json:"width,omitempty"`
	Height      string `json:"height,omitempty"`
	Duration    string `json:"duration,omitempty"`
	Text        string `json:"text"`
	Background  string `json:"background"`
}

type FileColorPreferences struct {
	Enabled  bool            `json:"enabled"`
	Selected bool            `json:"selected"`
	Combine  bool            `json:"combine"`
	Rules    []FileColorRule `json:"rules"`
}

func (w *Workspace) FileColors() (FileColorPreferences, error) {
	state, err := w.store.read()
	if state.FileColors == nil {
		return FileColorPreferences{}, err
	}
	return *state.FileColors, err
}

var customColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
var colorComparison = regexp.MustCompile(`^(?:>=|<=|>|<|=)?\s*([0-9]+(?:\.[0-9]+)?)\s*([smhdw]?)$`)

func (w *Workspace) SaveFileColors(prefs FileColorPreferences) error {
	if len(prefs.Rules) > 64 {
		return errors.New("use no more than 64 color rules")
	}
	for _, rule := range prefs.Rules {
		if strings.TrimSpace(rule.Name) == "" || len(rule.Name) > 256 || len(rule.Contains) > 256 || len(rule.Extensions) > 1024 {
			return errors.New("enter a rule name and valid matching fields")
		}
		if rule.MinBytes < 0 || rule.MaxBytes < 0 || rule.MaxBytes > 0 && rule.MinBytes > rule.MaxBytes {
			return errors.New("invalid file size range")
		}
		switch rule.NameMatch {
		case "", "starts", "ends", "equals":
		case "regex":
			if _, err := regexp.Compile("(?i)" + rule.Contains); err != nil {
				return errors.New("invalid name regular expression")
			}
		default:
			return errors.New("unknown name matching mode")
		}
		for i, text := range []string{rule.ModifiedAge, rule.CreatedAge, rule.AddedAge, rule.Duration, rule.Width, rule.Height} {
			if strings.TrimSpace(text) == "" {
				continue
			}
			match := colorComparison.FindStringSubmatch(strings.TrimSpace(text))
			if len(text) > 40 || len(match) == 0 || i >= 4 && match[2] != "" {
				return errors.New("invalid color condition, such as < 30m or > 1080")
			}
			if _, err := strconv.ParseFloat(match[1], 64); err != nil {
				return errors.New("color condition exceeds numeric range")
			}
		}
		if rule.Text != "" && !customColor.MatchString(rule.Text) || rule.Background != "" && !customColor.MatchString(rule.Background) {
			return errors.New("file colors must use six-digit hexadecimal values")
		}
		if rule.Text == "" && rule.Background == "" {
			return errors.New("select a text or background color")
		}
	}
	_, err := w.store.update(func(state *diskState) error {
		state.FileColors = &prefs
		return nil
	})
	return err
}
