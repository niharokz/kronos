package jobs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The agenda goes to Omnimo as one briefing, and nothing is added to it.
func TestBriefingIsTheAgenda(t *testing.T) {
	c, dir, _ := testCtx(t, "2026-10-21", false)
	_ = os.MkdirAll(filepath.Join(dir, "outbox"), 0o755)
	put(t, filepath.Join(dir, "daily.md"), "# Overdue\n\n# Due Today\nEVENT: X\n\n# Upcoming\n")
	if err := nimoBriefing(c); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "outbox", "*.json"))
	if len(files) != 1 {
		t.Fatalf("outbox %v", files)
	}
	raw, _ := os.ReadFile(files[0])
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["kind"] != "briefing" || m["text"] != "# Overdue\n\n# Due Today\nEVENT: X\n\n# Upcoming" {
		t.Errorf("briefing: %s", raw)
	}
}
