package fileops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type SyncChoice struct {
	Path   string `json:"path"`
	Action string `json:"action"`
}

type SyncPlan struct {
	Items       []FolderDifference
	left, right syncRoot
}

type syncRoot struct {
	path string
	info fs.FileInfo
}

type SyncResult struct {
	Completed  int      `json:"completed"`
	Recoveries []string `json:"recoveries"`
	Error      string   `json:"error"`
}

func PlanSync(ctx context.Context, left, right string, filter FolderFilter) (SyncPlan, error) {
	a, err := readSyncRoot(left)
	if err != nil {
		return SyncPlan{}, err
	}
	b, err := readSyncRoot(right)
	if err != nil {
		return SyncPlan{}, err
	}
	overlap := rejectDescendant(a.info, b.path) != nil || rejectDescendant(b.info, a.path) != nil
	items, err := CompareFolders(ctx, a.path, b.path, filter)
	if err != nil {
		return SyncPlan{}, err
	}
	if overlap {
		for i := range items {
			items[i].Actions = nil
		}
	}
	return SyncPlan{Items: items, left: a, right: b}, nil
}

func readSyncRoot(path string) (syncRoot, error) {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return syncRoot{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return syncRoot{}, err
	}
	if !info.IsDir() {
		return syncRoot{}, errors.New("sync root is not a directory")
	}
	return syncRoot{path, info}, nil
}

func (plan SyncPlan) Run(ctx context.Context, choices []SyncChoice) (result SyncResult) {
	requests, err := plan.requests(choices)
	if err == nil {
		for _, request := range requests {
			var recoveries []string
			recoveries, err = request.run(ctx)
			result.Recoveries = append(result.Recoveries, recoveries...)
			if err != nil {
				err = fmt.Errorf("%s: %w", request.item.Path, err)
				break
			}
			result.Completed++
		}
	}
	if err != nil {
		result.Error = err.Error()
	}
	return result
}

type syncRequest struct {
	item                   FolderDifference
	source, target         syncRoot
	sourceInfo, targetInfo fs.FileInfo
	action                 string
}

func (plan SyncPlan) requests(choices []SyncChoice) ([]syncRequest, error) {
	if len(choices) == 0 {
		return nil, errors.New("choose at least one reviewed action")
	}
	items := make(map[string]FolderDifference, len(plan.Items))
	for _, item := range plan.Items {
		items[item.Path] = item
	}
	requests := make([]syncRequest, 0, len(choices))
	for _, choice := range choices {
		item, ok := items[choice.Path]
		if !ok || !slices.Contains(item.Actions, choice.Action) {
			return nil, fmt.Errorf("action %q was not in the review for %q", choice.Action, choice.Path)
		}
		delete(items, choice.Path)
		action, side, _ := strings.Cut(choice.Action, "-")
		req := syncRequest{item, plan.left, plan.right, item.left, item.right, action}
		if side == "right" {
			req.source, req.target = req.target, req.source
			req.sourceInfo, req.targetInfo = req.targetInfo, req.sourceInfo
		}
		if err := req.check(); err != nil {
			return nil, fmt.Errorf("%s: %w", item.Path, err)
		}
		requests = append(requests, req)
	}
	slices.SortStableFunc(requests, func(a, b syncRequest) int {
		return strings.Compare(a.item.Path, b.item.Path)
	})
	return requests, nil
}

func (r syncRequest) check() error {
	name, err := filepath.Localize(r.item.Path)
	if err != nil {
		return err
	}
	src, err := r.source.checkedPath(name)
	if err != nil {
		return err
	}
	current, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !unchanged(r.sourceInfo, current) {
		return ErrSourceChanged
	}
	if r.action == "recover" {
		return nil
	}
	dst, err := r.target.checkedPath(name)
	if err != nil {
		return err
	}
	if r.targetInfo == nil {
		return requireVacant(dst)
	}
	current, err = os.Lstat(dst)
	if err != nil {
		return err
	}
	if !unchanged(r.targetInfo, current) {
		return errors.New("sync target changed after comparison")
	}
	return nil
}

func (root syncRoot) checkedPath(name string) (string, error) {
	current, err := os.Lstat(root.path)
	if err != nil {
		return "", err
	}
	if !os.SameFile(root.info, current) {
		return "", errors.New("sync folder changed after comparison")
	}
	absolute := filepath.Join(root.path, name)
	for dir := filepath.Dir(absolute); dir != root.path; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if err == nil && !info.IsDir() {
			return "", fmt.Errorf("sync parent is not a directory: %s", dir)
		}
	}
	return absolute, nil
}

func (r syncRequest) run(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := r.check(); err != nil {
		return nil, err
	}
	name, _ := filepath.Localize(r.item.Path)
	source := filepath.Join(r.source.path, name)
	target := filepath.Join(r.target.path, name)
	if r.action == "recover" {
		path, err := retainOriginal(source, r.sourceInfo)
		if path != "" {
			return []string{path}, err
		}
		return nil, err
	}
	root, err := os.OpenRoot(r.target.path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return nil, err
	}
	if err := r.check(); err != nil {
		return nil, err
	}
	if r.sourceInfo.IsDir() {
		return nil, root.Mkdir(name, 0o755)
	}
	var parked string
	if r.targetInfo != nil {
		parked, err = retainOriginal(target, r.targetInfo)
		if err != nil {
			if parked != "" {
				return []string{parked}, err
			}
			return nil, err
		}
	}
	action := Copy
	if r.action == "move" {
		action = Move
	}
	result, err := Run(ctx, Request{Action: action, SourceDir: filepath.Dir(source), TargetDir: filepath.Dir(target),
		Name: filepath.Base(source), SourceInfo: r.sourceInfo})
	var kept []string
	if result.RecoveryPath != "" {
		kept = append(kept, result.RecoveryPath)
	}
	if parked != "" {
		if err != nil && result.Destination == "" {
			if restore := renameExclusive(parked, target); restore == nil {
				_ = os.Remove(filepath.Dir(parked))
				return kept, err
			} else {
				err = errors.Join(err, restore)
			}
		}
		kept = append(kept, parked)
	}
	return kept, err
}
