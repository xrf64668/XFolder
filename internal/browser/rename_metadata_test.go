package browser

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRenameWithImageVariablesAndCollisionSuffix(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	for _, name := range []string{"a.png", "b.png", "13-15.png"} {
		file, err := os.Create(filepath.Join(source, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(file, image.NewRGBA(image.Rect(0, 0, 13, 15))); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(source, "notes.txt"), []byte("no dimensions"), 0o600); err != nil {
		t.Fatal(err)
	}
	workspace, err := NewWorkspace([2]string{source, target})
	if err != nil {
		t.Fatal(err)
	}
	view, err := workspace.Navigate(0, View, "")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := workspace.PlanRename(0, view.Revision, []int{1, 2, 3}, RenameRule{
		Pattern: "$width-$height", SkipEmpty: true, SuffixConflicts: true,
	}, nil)
	if err != nil || plan.Problem != "" || len(plan.Items) != 3 {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	if plan.Items[0].To != "13-15 2.png" || plan.Items[1].To != "13-15 3.png" || plan.Items[2].To != "notes.txt" {
		t.Fatalf("metadata or suffix produced unexpected names: %+v", plan.Items)
	}
}

func TestRenameStepsPlaceholderDateAndResultEdits(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	modified := time.Date(2022, time.January, 15, 12, 0, 0, 0, time.UTC)
	for _, name := range []string{"ALPHA.txt", "BETA.txt", "alpha_003_2022_unknown-duplicate-2.md"} {
		path := filepath.Join(source, name)
		if err := os.WriteFile(path, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	workspace, err := NewWorkspace([2]string{source, target})
	if err != nil {
		t.Fatal(err)
	}
	view := navigateTest(t, workspace, 0, View, "")
	var rows []int
	for _, name := range []string{"ALPHA.txt", "BETA.txt"} {
		for i, entry := range view.Entries {
			if entry.Name == name {
				rows = append(rows, i)
			}
		}
	}
	rule := RenameRule{Pattern: "$name + $n + $date(yyyy) + $artist", MissingValue: "unknown", Start: 3, Width: 3, Step: 4,
		DateSource: "modified", NameCase: "lower", AfterFind: ` +\+ +`, AfterReplace: "_", AfterRegex: true,
		Extension: "md", SuffixConflicts: true, ConflictSuffix: "-duplicate-$n"}
	plan, err := workspace.PlanRename(0, view.Revision, rows, rule, nil)
	if err != nil || plan.Problem != "" || len(plan.Items) != 2 || plan.Items[0].To != "alpha_003_2022_unknown.md" || plan.Items[1].To != "beta_007_2022_unknown.md" {
		t.Fatalf("advanced rename: %+v, %v", plan, err)
	}
	if err := os.WriteFile(filepath.Join(source, plan.Items[0].To), []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err = workspace.PlanRename(0, view.Revision, rows, rule, nil)
	if err != nil || plan.Problem != "" || plan.Items[0].To != "alpha_003_2022_unknown-duplicate-3.md" {
		t.Fatalf("custom conflict suffix: %+v, %v", plan, err)
	}
	rule.ConflictSuffix = "-no-counter"
	if _, err := workspace.PlanRename(0, view.Revision, rows, rule, nil); err == nil {
		t.Fatal("accepted non-varying suffix")
	}
	workspace.panes[0].selected().view.Entries[rows[0]].info = nil
	if _, err := workspace.PlanRename(0, view.Revision, rows, RenameRule{}, nil); err == nil {
		t.Fatal("planned a rename without file information")
	}
}
