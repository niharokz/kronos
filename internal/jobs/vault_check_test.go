package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/niharokz/kronos/internal/config"
	"gitlab.com/niharokz/kronos/internal/job"
)

const checkJobs = `
jobs:
  event_update: { schedule: "55 2 * * *" }
  subscription_update: { schedule: "35 2 * * *" }
  calendar_sync: { schedule: "15 3 * * *", enabled: false }
  vault_check: { schedule: "58 3 * * *" }
`

// goodVault is a small vault without problems (calendar.md is missing, but calendar_sync is off).
var goodVault = map[string]string{
	"data/event.md":                      "updated: 2026-12-24 02:55:00\n\nevents:\n  - id: e1\n    title: Dentist\n    date: '2026-12-30'\n    status: open\n",
	"data/subscription.md":               "subscriptions:\n  - name: Music\n    status: active\n    next_due_date: '2027-01-05'\n    cycle: monthly\n",
	"data/calendar-local.md":             "type: calendar\nevents: []\n",
	"data/location.md":                   "---\nlocations:\n- name: Sample Cafe\n  lat: 10.5\n  lon: 20.25\n---\n# Notes: [not yaml\n",
	"data/bookmark.md":                   "bookmarks:\n- title: Example\n  url: https://example.com\n",
	"data/kronos/runs.md":                "type: kronos-runs\nruns: []\n",
	"logs/kshan/events.md":               "drafts:\n- text: dentist fri 5pm\n  created: '2026-12-23 19:30:00'\n",
	"logs/kshan/weather/location.md":     "lat: 10.5\nlon: 20.25\nplace: Sample Town\n",
	"notes/my note.md":                   "# Free text: [anything goes\n",
	"notes/about sync-conflict rules.md": "not a conflict copy\n",
}

// vaultCtx builds goodVault in a temp dir, changed by edits ("" deletes a file).
func vaultCtx(t *testing.T, edits map[string]string, options map[string]any, dry bool) (*job.Ctx, string, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	for _, set := range []map[string]string{goodVault, edits} {
		for name, body := range set {
			p := filepath.Join(vault, name)
			if body == "" {
				_ = os.Remove(p)
				continue
			}
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			put(t, p, body)
		}
	}
	cfg, err := config.Parse([]byte("paths: { vault: "+vault+", logs: "+dir+"/logs, state: "+dir+"/state.json }\n"+checkJobs), "test.yml")
	if err != nil {
		t.Fatal(err)
	}
	j, _ := cfg.Job("vault_check")
	j.Options = options
	out := &bytes.Buffer{}
	return job.NewCtx(context.Background(), cfg, j, dry, out), vault, out
}

// messages returns the Telegram texts and phone cards the run left in the vault.
func messages(t *testing.T, vault string) (telegram, cards []string) {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(vault, "data", "outbox", "*.json"))
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil || m["kind"] != "notice" {
			t.Errorf("outbox %s: %v", raw, err)
		}
		telegram = append(telegram, m["text"].(string))
	}
	files, _ = filepath.Glob(filepath.Join(vault, "logs", "kshan", "inbox", "*.md"))
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		cards = append(cards, string(raw))
	}
	return telegram, cards
}

// snapshot maps every vault path to its mode, time and contents, without the two message folders.
func snapshot(t *testing.T, vault string) map[string]string {
	t.Helper()
	m := map[string]string{}
	err := filepath.WalkDir(vault, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(vault, p)
		if rel == "data/outbox" || rel == "logs/kshan/inbox" {
			return filepath.SkipDir
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			m[rel] = info.Mode().String()
			return nil
		}
		raw, err := os.ReadFile(p)
		m[rel] = fmt.Sprint(info.Mode(), info.ModTime().UnixNano(), string(raw))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// Each kind of problem gives one Telegram message and one phone card with the file's name,
// never its contents, and no vault file changes.
func TestVaultCheckProblems(t *testing.T) {
	const secret = "SECRETWORD"
	for name, tc := range map[string]struct {
		edits map[string]string
		want  []string // file names in both messages
	}{
		"conflict copies": {map[string]string{
			"notes/deep/plan.sync-conflict-20261223-101500-ABCDEFG.md": secret,
			"data/event.sync-conflict-20261223-101500-ABCDEFG.md":      secret,
		}, []string{"notes/deep/plan.sync-conflict-20261223-101500-ABCDEFG.md", "data/event.sync-conflict-20261223-101500-ABCDEFG.md"}},
		"broken event.md":       {map[string]string{"data/event.md": "events: [" + secret + "\n"}, []string{"data/event.md"}},
		"events not a list":     {map[string]string{"data/event.md": "events: " + secret + "\n"}, []string{"data/event.md"}},
		"broken subscription":   {map[string]string{"data/subscription.md": secret + ": 1\n"}, []string{"data/subscription.md"}},
		"broken calendar":       {map[string]string{"data/calendar.md": "events:\n- " + secret + "\n"}, []string{"data/calendar.md"}},
		"broken own calendar":   {map[string]string{"data/calendar-local.md": "- " + secret + "\n"}, []string{"data/calendar-local.md"}},
		"broken places":         {map[string]string{"data/location.md": "locations: {" + secret + "\n"}, []string{"data/location.md"}},
		"broken bookmarks":      {map[string]string{"data/bookmark.md": "a: b: " + secret + "\n"}, []string{"data/bookmark.md"}},
		"broken runs":           {map[string]string{"data/kronos/runs.md": "runs: " + secret + "\n"}, []string{"data/kronos/runs.md"}},
		"broken drafts":         {map[string]string{"logs/kshan/events.md": "drafts: " + secret + "\n"}, []string{"logs/kshan/events.md"}},
		"broken phone location": {map[string]string{"logs/kshan/weather/location.md": "lat: " + secret + "\n"}, []string{"logs/kshan/weather/location.md"}},
		"missing": {map[string]string{"data/event.md": "", "data/subscription.md": ""},
			[]string{"data/event.md", "data/subscription.md"}},
	} {
		t.Run(name, func(t *testing.T) {
			c, vault, out := vaultCtx(t, tc.edits, nil, false)
			before := snapshot(t, vault)
			if err := vaultCheck(c); err != nil {
				t.Fatal(err)
			}
			telegram, cards := messages(t, vault)
			if len(telegram) != 1 || len(cards) != 1 {
				t.Fatalf("%d Telegram messages, %d cards\n%s", len(telegram), len(cards), out)
			}
			for _, msg := range []string{telegram[0], cards[0]} {
				if got := strings.Count(msg, "\n- "); got != len(tc.want) {
					t.Errorf("%d names, want %d:\n%s", got, len(tc.want), msg)
				}
				for _, w := range tc.want {
					if !strings.Contains(msg, "- "+w+"\n") && !strings.HasSuffix(msg, "- "+w) {
						t.Errorf("%s not named in:\n%s", w, msg)
					}
				}
			}
			if strings.Contains(telegram[0]+cards[0]+out.String(), secret) {
				t.Errorf("file contents shown:\n%s\n%s", telegram[0], out)
			}
			sameVault(t, before, snapshot(t, vault))
		})
	}
}

func sameVault(t *testing.T, before, after map[string]string) {
	t.Helper()
	for p, v := range before {
		if after[p] != v {
			t.Errorf("%s was changed, moved or deleted", p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("%s was added", p)
		}
	}
}

// Nothing wrong: no message, no folder made, no file touched. Files no enabled job needs may be missing.
func TestVaultCheckNothingWrong(t *testing.T) {
	for name, edits := range map[string]map[string]string{
		"all there": nil,
		"optional files missing": {"data/calendar-local.md": "", "data/location.md": "", "data/bookmark.md": "",
			"data/kronos/runs.md": "", "logs/kshan/events.md": "", "logs/kshan/weather/location.md": ""},
	} {
		c, vault, out := vaultCtx(t, edits, nil, false)
		before := snapshot(t, vault)
		if err := vaultCheck(c); err != nil {
			t.Fatal(err)
		}
		if telegram, cards := messages(t, vault); len(telegram)+len(cards) != 0 || !strings.Contains(out.String(), "No problems") {
			t.Errorf("%s: %v %v\n%s", name, telegram, cards, out)
		}
		if _, err := os.Stat(filepath.Join(vault, "data", "outbox")); err == nil {
			t.Errorf("%s: outbox made without a message", name)
		}
		sameVault(t, before, snapshot(t, vault))
	}
}

// Excluded folders are skipped whole; notify chooses the channels; a dry run sends nothing.
func TestVaultCheckOptions(t *testing.T) {
	edits := map[string]string{
		".stversions/old.sync-conflict-20261201-080000-ABCDEFG.md": "x",
		"logs/kshan/events.md": "drafts: [broken\n",
	}
	run := func(options map[string]any, dry bool) (string, []string, []string, string) {
		c, vault, out := vaultCtx(t, edits, options, dry)
		if err := vaultCheck(c); err != nil {
			t.Fatal(err)
		}
		telegram, cards := messages(t, vault)
		return vault, telegram, cards, out.String()
	}
	if _, tg, cards, out := run(map[string]any{"exclude": []any{".stversions", "logs/kshan"}}, false); len(tg)+len(cards) != 0 {
		t.Errorf("excluded folders reported: %v\n%s", tg, out)
	}
	if _, tg, cards, _ := run(map[string]any{"notify": []any{"telegram"}}, false); len(tg) != 1 || len(cards) != 0 {
		t.Errorf("telegram only: %d %d", len(tg), len(cards))
	}
	if _, tg, cards, _ := run(map[string]any{"notify": []any{"phone"}}, false); len(tg) != 0 || len(cards) != 1 {
		t.Errorf("phone only: %d %d", len(tg), len(cards))
	}
	if _, tg, cards, out := run(map[string]any{"notify": []any{}}, false); len(tg)+len(cards) != 0 || !strings.Contains(out, "2 problem(s)") {
		t.Errorf("notify off: %d %d\n%s", len(tg), len(cards), out)
	}
	if _, tg, cards, out := run(nil, true); len(tg)+len(cards) != 0 || !strings.Contains(out, "would send") {
		t.Errorf("dry run: %d %d\n%s", len(tg), len(cards), out)
	}
}

// The saved-places path is vault_check's own setting.
func TestVaultCheckLocationFile(t *testing.T) {
	c, vault, _ := vaultCtx(t, map[string]string{"data/places.md": "locations: [broken\n"}, map[string]any{"location_file": "data/places.md"}, false)
	if err := vaultCheck(c); err != nil {
		t.Fatal(err)
	}
	if tg, _ := messages(t, vault); len(tg) != 1 || !strings.Contains(tg[0], "data/places.md") {
		t.Errorf("messages %v", tg)
	}
}

// A long list stays under Telegram's limit and says how many names are left out.
func TestProblemTextIsShort(t *testing.T) {
	var names []string
	for i := 0; i < 500; i++ {
		names = append(names, fmt.Sprintf("notes/some folder/file %03d.sync-conflict-20261223-101500-ABCDEFG.md", i))
	}
	s := problemText(problems{"Sync conflict copies", names})
	shown := strings.Count(s, "\n- ")
	if len(s) > 3900 || !strings.HasSuffix(s, fmt.Sprintf("… and %d more", 500-shown)) {
		t.Errorf("%d bytes, %d shown: …%s", len(s), shown, s[len(s)-40:])
	}
}
