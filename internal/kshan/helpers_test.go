package kshan

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gitlab.com/niharokz/kronos/internal/config"
	"gitlab.com/niharokz/kronos/internal/dates"
	"gitlab.com/niharokz/kronos/internal/job"
)

// testCtx: a job context on a temp dir (vault, state, outbox, events) with these options.
func testCtx(t *testing.T, name string, options map[string]any, dry bool) (*job.Ctx, string, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.Parse([]byte(`paths:
  logs: `+dir+`/logs
  state: `+dir+`/kronos/state.json
  outbox: `+dir+`/outbox
  vault: `+dir+`/vault
  events: `+dir+`/vault/data/event.md
  event_backup: `+dir+`/vault/data/event.md.bck
  kshan_events: `+dir+`/vault/logs/kshan/events.md
  kshan_events_old: `+dir+`/vault/logs/rahi/events.md
`), "test.yml")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(dir, "kronos"), 0o755)
	out := &bytes.Buffer{}
	c := job.NewCtx(context.Background(), cfg, config.Job{Name: name, Options: options}, dry, out)
	c.Now = time.Date(2026, 11, 12, 21, 20, 0, 0, time.Local)
	c.Today = dates.Today(c.Now)
	return c, dir, out
}

func put(t *testing.T, path, body string) {
	t.Helper()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
