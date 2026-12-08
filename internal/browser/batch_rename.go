package browser

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"xfolder/internal/fileops"
)

type RenameRule struct {
	Name            string `json:"name"`
	Pattern         string `json:"pattern"`
	Find            string `json:"find"`
	Replace         string `json:"replace"`
	Regex           bool   `json:"regex"`
	SkipEmpty       bool   `json:"skipEmpty"`
	SuffixConflicts bool   `json:"suffixConflicts"`
	WithExtension   bool   `json:"withExtension"`
	Start           int    `json:"start"`
	Width           int    `json:"width"`
	Step            int    `json:"step"`
	MissingValue    string `json:"missingValue"`
	DateSource      string `json:"dateSource"`
	AfterFind       string `json:"afterFind"`
	AfterReplace    string `json:"afterReplace"`
	AfterRegex      bool   `json:"afterRegex"`
	NameCase        string `json:"nameCase"`
	ResultCase      string `json:"resultCase"`
	NamePrefix      string `json:"namePrefix"`
	NameSuffix      string `json:"nameSuffix"`
	NameStart       int    `json:"nameStart"`
	NameLength      int    `json:"nameLength"`
	ResultPrefix    string `json:"resultPrefix"`
	ResultSuffix    string `json:"resultSuffix"`
	ResultStart     int    `json:"resultStart"`
	ResultLength    int    `json:"resultLength"`
	Extension       string `json:"extension"`
	RemoveExtension bool   `json:"removeExtension"`
	ConflictSuffix  string `json:"conflictSuffix"`
}

type RenamePlan struct {
	Items   []fileops.RenameItem `json:"items"`
	Problem string               `json:"problem"`
}

type RenameLog struct {
	Time      time.Time            `json:"time"`
	Directory string               `json:"directory"`
	Items     []fileops.RenameItem `json:"items"`
	Changed   int                  `json:"changed"`
	Recovery  string               `json:"recovery"`
	Error     string               `json:"error"`
}

type RenameResult struct {
	Snapshot Snapshot `json:"snapshot"`
	Changed  int      `json:"changed"`
	Recovery string   `json:"recovery"`
	Error    string   `json:"error"`
}

func (rule RenameRule) expression() (*regexp.Regexp, error) {
	if rule.Width < 0 || rule.Width > 12 || rule.Start < 0 || rule.Start > 1000000000 || rule.Step < 0 || rule.Step > 1000000000 {
		return nil, errors.New("sequence start, step or width is out of range")
	}
	if strings.ContainsAny(rule.Extension, "/\\\x00") || rule.Extension == "." || rule.Extension == ".." {
		return nil, errors.New("enter a valid extension")
	}
	if rule.DateSource != "" && rule.DateSource != "modified" && rule.DateSource != "created" {
		return nil, errors.New("invalid rename date source")
	}
	if min(rule.NameStart, rule.NameLength, rule.ResultStart, rule.ResultLength) < 0 {
		return nil, errors.New("name ranges cannot be negative")
	}
	if rule.ConflictSuffix != "" && (!strings.Contains(rule.ConflictSuffix, "$n") || len(rule.ConflictSuffix) > 80) {
		return nil, errors.New("the conflict suffix must contain $n and be at most 80 bytes")
	}
	if rule.AfterRegex && rule.AfterFind != "" {
		if _, err := regexp.Compile(rule.AfterFind); err != nil {
			return nil, err
		}
	}
	if rule.Regex && rule.Find != "" {
		return regexp.Compile(rule.Find)
	}
	return nil, nil
}

var renameVariable = regexp.MustCompile(`\$date\([^()]*\)|\$(name|ext|n|width|height|artist|title|album|album_artist|track|disc|genre|composer|date)\b`)

func (w *Workspace) PlanRename(pane int, revision uint64, rows []int, rule RenameRule, names []string) (RenamePlan, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	view, items, err := w.renameItems(pane, revision, rows, names)
	if err != nil {
		return RenamePlan{}, err
	}
	if names == nil {
		expression, err := rule.expression()
		if err != nil {
			return RenamePlan{}, err
		}
		var after *regexp.Regexp
		if rule.AfterRegex && rule.AfterFind != "" {
			after = regexp.MustCompile(rule.AfterFind)
		}
		now := time.Now()
		for index, item := range items {
			stem, ext := item.From, ""
			if !item.Info.IsDir() && (!rule.WithExtension || rule.Extension != "" || rule.RemoveExtension) {
				ext = filepath.Ext(stem)
				if ext != stem {
					stem = strings.TrimSuffix(stem, ext)
				} else {
					ext = ""
				}
				if rule.RemoveExtension {
					ext = ""
				} else if rule.Extension != "" {
					ext = "." + strings.TrimPrefix(rule.Extension, ".")
				}
			}
			if expression != nil {
				stem = expression.ReplaceAllString(stem, rule.Replace)
			} else if rule.Find != "" {
				stem = strings.ReplaceAll(stem, rule.Find, rule.Replace)
			}
			stem = editRenameText(stem, rule.NameCase, rule.NamePrefix, rule.NameSuffix, rule.NameStart, rule.NameLength)
			useExt := false
			missing := false
			if rule.Pattern != "" {
				sequence := strconv.FormatInt(int64(rule.Start)+int64(index)*int64(max(1, rule.Step)), 10)
				metadata := renameMetadata(view.Path, item.From, rule.Pattern, item.Info)
				date := now
				if rule.DateSource == "modified" {
					date = item.Info.ModTime()
				} else if rule.DateSource == "created" {
					date = fileops.FileCreationTime(filepath.Join(view.Path, item.From), item.Info)
				}
				stem = renameVariable.ReplaceAllStringFunc(rule.Pattern, func(variable string) string {
					switch variable {
					case "$name":
						return stem
					case "$ext":
						useExt = true
						return ext
					case "$n":
						return strings.Repeat("0", max(0, rule.Width-len(sequence))) + sequence
					default:
						if strings.HasPrefix(variable, "$date(") {
							if date.IsZero() {
								missing = true
								return rule.MissingValue
							}
							return filenameAt(variable, date)
						}
						value := metadata[variable]
						missing = missing || value == ""
						if value == "" {
							return rule.MissingValue
						}
						return value
					}
				})
			}
			if after != nil {
				stem = after.ReplaceAllString(stem, rule.AfterReplace)
			} else if rule.AfterFind != "" {
				stem = strings.ReplaceAll(stem, rule.AfterFind, rule.AfterReplace)
			}
			stem = editRenameText(stem, rule.ResultCase, rule.ResultPrefix, rule.ResultSuffix, rule.ResultStart, rule.ResultLength)
			if !useExt {
				stem += ext
			}
			if missing && rule.SkipEmpty {
				stem = item.From
			}
			items[index].To = stem
		}
		if rule.SuffixConflicts {
			suffixRenameCollisions(view.Path, items, rule.ConflictSuffix)
		}
	}
	plan := RenamePlan{Items: items}
	if err := fileops.ValidateRenames(view.Path, items); err != nil {
		plan.Problem = ErrorMessage(err)
	}
	return plan, nil
}

func editRenameText(name, mode, prefix, suffix string, start, length int) string {
	if start > 0 || length > 0 {
		characters := []rune(name)
		from := min(len(characters), max(0, start-1))
		to := len(characters)
		if length > 0 {
			to = from + min(length, to-from)
		}
		name = string(characters[from:to])
	}
	switch mode {
	case "upper":
		name = strings.ToUpper(name)
	case "lower":
		name = strings.ToLower(name)
	}
	return prefix + name + suffix
}

func (w *Workspace) renameItems(pane int, revision uint64, rows []int, names []string) (Snapshot, []fileops.RenameItem, error) {
	view, err := w.checkPaneRevision(pane, revision)
	if err != nil {
		return Snapshot{}, nil, err
	}
	if len(rows) < 2 || names != nil && len(rows) != len(names) {
		return Snapshot{}, nil, errors.New("select at least two items and provide a name for each")
	}
	items := make([]fileops.RenameItem, 0, len(rows))
	for index, row := range rows {
		if row < 0 || row >= len(view.Entries) {
			return Snapshot{}, nil, fileops.ErrSourceChanged
		}
		entry := view.Entries[row]
		if entry.info == nil {
			return Snapshot{}, nil, fileops.ErrSourceChanged
		}
		item := fileops.RenameItem{From: entry.Name, Info: entry.info}
		if names != nil {
			item.To = names[index]
		}
		items = append(items, item)
	}
	return view, items, nil
}

func (w *Workspace) ApplyRename(ctx context.Context, pane int, revision uint64, rows []int, names []string) (RenameResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if names == nil {
		return RenameResult{}, errors.New("preview the new names before renaming")
	}
	view, items, err := w.renameItems(pane, revision, rows, names)
	if err != nil {
		return RenameResult{}, err
	}
	changed, recovery, err := fileops.BatchRename(ctx, view.Path, items)
	if w.store.path != "" {
		log := RenameLog{Time: time.Now(), Directory: view.Path, Changed: changed, Recovery: recovery}
		if err != nil {
			log.Error = ErrorMessage(err)
		}
		for _, item := range items {
			if item.From != item.To {
				log.Items = append(log.Items, fileops.RenameItem{From: item.From, To: item.To})
			}
		}
		_, saveErr := w.store.update(func(state *diskState) error {
			state.RenameHistory = append(state.RenameHistory[max(0, len(state.RenameHistory)-19):], log)
			return nil
		})
		if saveErr != nil {
			err = errors.Join(err, fmt.Errorf("could not save rename history: %w", saveErr))
		}
	}
	_, refreshErr := w.panes[pane].selected().Apply(Refresh, "")
	result := RenameResult{Snapshot: w.snapshot(pane), Changed: changed, Recovery: recovery}
	if err = errors.Join(err, refreshErr); err != nil {
		result.Error = ErrorMessage(err)
	}
	return result, nil
}

func (w *Workspace) RenamePresets(action string, rule RenameRule) ([]RenameRule, error) {
	if action == "list" {
		state, err := w.store.read()
		return append([]RenameRule{}, state.RenamePresets...), err
	}
	rule.Name = strings.TrimSpace(rule.Name)
	if rule.Name == "" || len(rule.Name) > 256 {
		return nil, errors.New("provide a preset name of at most 256 bytes")
	}
	state, err := w.store.update(func(state *diskState) error {
		switch action {
		case "save":
			if _, err := rule.expression(); err != nil {
				return err
			}
			index := slices.IndexFunc(state.RenamePresets, func(item RenameRule) bool { return item.Name == rule.Name })
			if index >= 0 {
				state.RenamePresets[index] = rule
			} else {
				state.RenamePresets = append(state.RenamePresets, rule)
			}
		case "remove":
			state.RenamePresets = slices.DeleteFunc(state.RenamePresets, func(item RenameRule) bool { return item.Name == rule.Name })
		default:
			return fmt.Errorf("unknown preset action %q", action)
		}
		return nil
	})
	return append([]RenameRule{}, state.RenamePresets...), err
}

func (w *Workspace) RenameHistory() ([]RenameLog, error) {
	state, err := w.store.read()
	items := append([]RenameLog{}, state.RenameHistory...)
	slices.Reverse(items)
	return items, err
}
