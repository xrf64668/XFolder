package fileops

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFolderSyncReviewAndRecovery(t *testing.T) {
	left, right := t.TempDir(), t.TempDir()
	writeFile(t, left, "both.txt", "new")
	writeFile(t, right, "both.txt", "old")
	writeFile(t, left, "first.txt", "left bytes")
	writeFile(t, right, "second.txt", "right bytes")
	writeFile(t, left, ".hidden", "hidden")
	when := time.Now().Add(-time.Hour)
	for _, dir := range []string{left, right} {
		if err := os.Chtimes(filepath.Join(dir, "both.txt"), when, when); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	plan, err := PlanSync(ctx, left, right, FolderFilter{Include: []string{"*.txt"}})
	if err != nil || len(plan.Items) != 3 || plan.Items[0].Kind != "different" {
		t.Fatalf("compare: %+v, %v", plan.Items, err)
	}
	writeFile(t, right, "first.txt", "outside change")
	result := plan.Run(ctx, []SyncChoice{{"both.txt", "copy-left"}, {"first.txt", "copy-left"}})
	if result.Completed != 0 || result.Error == "" {
		t.Fatalf("stale plan applied: %+v", result)
	}
	assertFile(t, filepath.Join(right, "first.txt"), "outside change")
	assertFile(t, filepath.Join(right, "both.txt"), "old")

	plan, err = PlanSync(ctx, left, right, FolderFilter{Include: []string{"*.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	result = plan.Run(ctx, []SyncChoice{{"both.txt", "copy-left"}, {"second.txt", "move-right"}})
	if result.Error != "" || result.Completed != 2 || len(result.Recoveries) < 1 {
		t.Fatalf("sync: %+v", result)
	}
	assertFile(t, filepath.Join(right, "both.txt"), "new")
	assertFile(t, filepath.Join(filepath.Dir(result.Recoveries[0]), "both.txt"), "old")
	assertFile(t, filepath.Join(left, "second.txt"), "right bytes")
	assertMissing(t, filepath.Join(right, "second.txt"))
	assertMissing(t, filepath.Join(right, ".hidden"))
}
