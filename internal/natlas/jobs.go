package natlas

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"gitlab.com/niharokz/kronos/internal/config"
	"gitlab.com/niharokz/kronos/internal/store"
)

const jobsHeader = "Kronos jobs for Natlas — written only by Kronos (read-only in Natlas). See integrations/natlas/CONTRACT.md."

// writeJobs rewrites jobs.md when anything but the time changed (force: always, at start).
func (b *Bridge) writeJobs(now time.Time, force bool) {
	seq := store.Seq()
	for _, j := range b.cfg.Jobs {
		seq.Content = append(seq.Content, b.jobRecord(j))
	}
	body, err := store.Encode(seq)
	if err != nil {
		b.log.Warn("jobs.md: %v", err)
		return
	}
	if !force && string(body) == b.jobsBody {
		return
	}
	root := store.NewMapping()
	store.Set(root, "type", store.Text("kronos-jobs"))
	store.Set(root, "updated", store.Quoted(now.Format(stamp)))
	store.Set(root, "kronos", store.Text(b.version))
	store.Set(root, "jobs", seq)
	root.Content[0].HeadComment = jobsHeader
	out, err := store.Encode(root)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(b.jobsPath), 0o755)
	}
	if err == nil {
		err = store.AtomicWrite(b.jobsPath, out)
	}
	if err != nil {
		b.log.Warn("jobs.md not written: %v", err)
		return
	}
	b.jobsBody = string(body)
	removeConflicts(b.jobsPath) // only Kronos writes jobs.md: a sync conflict copy is stale
}

// jobRecord is one job's entry (JobFields order).
func (b *Bridge) jobRecord(j config.Job) *yaml.Node {
	mode := b.cfg.NatlasMode(j)
	can := b.cfg.Natlas.Enabled && j.IsEnabled() && b.run.Scheduled(j.Name) && j.Schedule != "@startup" && j.Schedule != "@daemon"
	l := b.last[j.Name]
	if l == nil {
		l = &lastRun{Status: JobNever}
	}
	status := l.Status
	if _, ok := b.running[j.Name]; ok {
		status = JobRunning
	}
	m := store.NewMapping()
	set := func(k string, v *yaml.Node) { store.Set(m, k, v) }
	set("id", store.Text(j.Name))
	set("title", store.Text(j.DisplayTitle()))
	set("group", store.Text(orDefault(j.Group, "other")))
	set("description", store.Text(j.Description))
	set("schedule", store.Text(Human(j)))
	set("cron", store.Text(j.Schedule))
	set("enabled", store.Bool(j.IsEnabled()))
	if !can {
		mode = config.NatlasOff
	}
	set("natlas_run", store.Bool(mode != config.NatlasOff)) // Natlas may ask (Run or Dry run)
	set("natlas_mode", store.Text(mode))                    // run | dry (a real run is refused) | off
	set("next_run", timeNode(b.run.NextRun(j.Name)))
	set("last_run", timeNode(l.Run))
	set("last_status", store.Text(status))
	set("last_ok", timeNode(l.OK))
	set("duration_s", store.Number(fmt.Sprintf("%.1f", l.Dur)))
	set("last_error", store.Lines(l.Err))
	set("log_tail", store.Lines(strings.Join(l.Tail, "\n")))
	set("updated", timeNode(l.Changed))
	return m
}

// timeNode is a quoted local timestamp, or ” for none.
func timeNode(t time.Time) *yaml.Node {
	if t.IsZero() {
		return store.Quoted("")
	}
	return store.Quoted(t.Local().Format(stamp))
}

// orDefault is s, or def when s is empty.
func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// previousJobs reads the old jobs.md (if any) for log tails across restarts.
func previousJobs(path string) map[string]*lastRun {
	out := map[string]*lastRun{}
	recs, err := store.LoadRecords(path, "jobs", false)
	if err != nil {
		return out
	}
	for _, r := range recs {
		t, _ := parseStamp(store.Field(r, "last_run"))
		tail := store.Field(r, "log_tail")
		l := &lastRun{Run: t, Status: store.Field(r, "last_status")}
		if tail != "" {
			l.Tail = strings.Split(tail, "\n")
		}
		out[store.Field(r, "id")] = l
	}
	return out
}

// removeConflicts deletes Syncthing conflict copies of a file Kronos alone owns.
func removeConflicts(path string) {
	ext := filepath.Ext(path)
	matches, _ := filepath.Glob(strings.TrimSuffix(path, ext) + ".sync-conflict-*" + ext)
	for _, m := range matches {
		_ = os.Remove(m)
	}
}
