package jobs

import (
	"path/filepath"
	"strings"
	"testing"
)

// A start within 10 minutes of the host's boot sends one notice; a later one sends none.
func TestRestartedOnlyAfterReboot(t *testing.T) {
	old := uptimeFile
	defer func() { uptimeFile = old }()
	for _, tc := range []struct {
		uptime string
		want   int
	}{
		{"42.17 80.00\n", 1},
		{"599.99 900.00\n", 1},
		{"600.00 900.00\n", 0},
		{"864000.50 1.00\n", 0},
	} {
		c, dir, out := testCtx(t, "2026-12-24", false)
		uptimeFile = filepath.Join(dir, "uptime")
		put(t, uptimeFile, tc.uptime)
		if err := restarted(c); err != nil {
			t.Fatal(err)
		}
		files, _ := filepath.Glob(filepath.Join(dir, "outbox", "*.json"))
		if len(files) != tc.want {
			t.Errorf("uptime %q: %d notices, want %d", tc.uptime, len(files), tc.want)
		}
		if tc.want == 0 && !strings.Contains(out.String(), "not a reboot") {
			t.Errorf("uptime %q: no skip line: %s", tc.uptime, out)
		}
	}
	c, dir, _ := testCtx(t, "2026-12-24", false)
	uptimeFile = filepath.Join(dir, "uptime")
	put(t, uptimeFile, "\n")
	if restarted(c) == nil {
		t.Error("an unreadable uptime should fail")
	}
}
