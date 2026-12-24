package natlas

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"gitlab.com/niharokz/kronos/internal/config"
	"gitlab.com/niharokz/kronos/internal/scheduler"
	"gitlab.com/niharokz/kronos/internal/store"
)

const runsHeader = "Kronos run requests from Natlas: Natlas adds queued requests, Kronos answers. See integrations/natlas/CONTRACT.md."

// process reads runs.md, takes up new requests, re-applies known results and writes it back
// if anything changed. Called with b.mu held.
func (b *Bridge) process(now time.Time) {
	b.retry = false
	raw, sig, err := readFile(b.runsPath)
	if errors.Is(err, os.ErrNotExist) {
		raw = []byte{}
	} else if err != nil {
		b.log.Warn("%v", err)
		return
	}
	root, err := store.ParseMapping(raw, "runs.md")
	if err == nil {
		_, err = store.RecordList(store.Get(root, "runs"), "runs.md", "runs")
	}
	if err != nil { // never treated as empty: nothing written until it parses again
		if !b.parseAlerted {
			b.alert(fmt.Sprintf("runs.md cannot be read, Natlas run requests are paused (nothing changed): %v", err))
			b.parseAlerted = true
		}
		return
	}
	if b.parseAlerted {
		b.log.OK("runs.md readable again")
		b.parseAlerted = false
	}
	changed := len(raw) == 0
	if !store.Has(root, "runs") || store.IsNull(store.Get(root, "runs")) {
		store.Set(root, "runs", store.Seq())
		changed = true
	}
	seq := store.Get(root, "runs")
	merged, mergedChanged := b.mergeConflicts(seq)
	changed = changed || mergedChanged

	present := map[string]bool{}
	for _, rec := range seq.Content {
		rec = store.Resolve(rec)
		id := store.Field(rec, "id")
		key := reqKey(id, store.Field(rec, "requested"))
		present[key] = true
		q := b.reqs[key]
		if q == nil {
			if store.Field(rec, "status") != RunQueued {
				continue // not a new request: history or someone else's record
			}
			if id == "" {
				id = fmt.Sprintf("%s-%s", orDefault(store.Field(rec, "job"), "request"), now.Format("20060102-150405"))
				store.Set(rec, "id", store.Text(id))
				changed = true
			}
			q = b.decide(rec, id, now)
			q.Key = key
			b.reqs[key] = q
		}
		if q.Status == RunQueued && !q.Submitted {
			b.submit(q, now)
		}
		changed = applyResult(rec, q) || changed
	}
	for key, q := range b.reqs { // finished requests gone from runs.md are forgotten after a day
		if !present[key] && finished(q.Status) && now.Sub(q.Seen) > 24*time.Hour {
			delete(b.reqs, key)
		}
	}
	if b.trim(seq, now) {
		changed = true
	}
	b.saveOwn()
	if !changed {
		return
	}
	if len(raw) == 0 {
		store.Set(root, "type", store.Text("kronos-runs"))
		moveFirst(root, "type")
	}
	if len(root.Content) > 0 && root.Content[0].HeadComment == "" {
		root.Content[0].HeadComment = runsHeader
	}
	store.Set(root, "updated", store.Quoted(now.Format(stamp)))
	moveFirst(root, "updated")
	out, err := store.Encode(root)
	if err != nil {
		b.log.Warn("runs.md: %v", err)
		return
	}
	if _, now2, _ := readFile(b.runsPath); now2 != sig { // Natlas wrote meanwhile: start over with its version
		b.retry = true
		return
	}
	if err := os.MkdirAll(filepath.Dir(b.runsPath), 0o755); err == nil {
		err = store.AtomicWrite(b.runsPath, out)
		if err != nil {
			b.log.Warn("runs.md not written: %v", err)
			return
		}
	}
	for _, m := range merged {
		_ = os.Remove(m)
	}
}

// decide checks a new request (CONTRACT.md "Refusals") and returns it queued, refused or expired.
func (b *Bridge) decide(rec *yaml.Node, id string, now time.Time) *request {
	q := &request{ID: id, Job: store.Field(rec, "job"), Requested: store.Field(rec, "requested"), Status: RunQueued, Seen: now}
	refuse := func(f string, a ...any) *request {
		q.Status, q.Note, q.Finished = RunRefused, fmt.Sprintf(f, a...), now.Format(stamp)
		b.log.Warn("request %s refused: %s", id, q.Note)
		return q
	}
	if d := store.Get(rec, "dry_run"); !store.IsNull(d) {
		if d.Kind != yaml.ScalarNode || d.ShortTag() != "!!bool" {
			return refuse("dry_run must be true or false")
		}
		q.Dry = strings.EqualFold(d.Value, "true")
	}
	for i := 0; i+1 < len(rec.Content); i += 2 {
		k, v := rec.Content[i].Value, rec.Content[i+1]
		empty := store.IsNull(v) || (v.Kind == yaml.ScalarNode && v.Value == "")
		switch {
		case has(RequestFields, k):
		case has(ResultFields, k):
			if !empty {
				return refuse("field %s is written by Kronos, not by Natlas", k)
			}
		default:
			if !empty {
				return refuse("unexpected field %s: only dry_run can be chosen", k)
			}
		}
	}
	if src := store.Field(rec, "source"); src != Source {
		return refuse("source must be natlas (got %q)", src)
	}
	asked, err := parseStamp(q.Requested)
	if err != nil {
		return refuse("requested is missing or not a time ('YYYY-MM-DD HH:MM:SS' or ISO 8601)")
	}
	if late := now.Sub(asked); late > time.Duration(b.cfg.Natlas.ExpireMinutes)*time.Minute { // kronos.yml: natlas.expire_minutes
		q.Status, q.Finished = RunExpired, now.Format(stamp)
		q.Note = fmt.Sprintf("reached Kronos %d min after it was made (limit %d min); ask again", int(late.Minutes()), b.cfg.Natlas.ExpireMinutes)
		return q
	}
	j, ok := b.cfg.Job(q.Job)
	switch {
	case q.Job == "" || !ok:
		return refuse("unknown job %q", q.Job)
	case !j.IsEnabled():
		return refuse("the job is switched off in kronos.yml")
	case !b.run.Scheduled(q.Job):
		return refuse("the job is not loaded (see the Kronos log)")
	case j.Schedule == "@startup" || j.Schedule == "@daemon":
		return refuse("this job runs at start or always; it cannot be started on request")
	}
	switch mode := b.cfg.NatlasMode(j); {
	case mode == config.NatlasOff:
		return refuse("Natlas may not start this job")
	case mode == config.NatlasDry && !q.Dry:
		return refuse("only a dry run is allowed from Natlas (the job deletes or moves data)")
	}
	waiting := 0
	for _, o := range b.reqs {
		if !finished(o.Status) {
			if o.Job == q.Job {
				return refuse("the job is already running or queued")
			}
			waiting++
		}
	}
	if b.run.Busy(q.Job) {
		return refuse("the job is already running or queued")
	}
	if waiting >= b.cfg.Natlas.MaxQueued { // kronos.yml: natlas.max_queued
		return refuse("%d requests are already waiting; try again later", waiting)
	}
	b.log.Info("request %s accepted (%s%s)", id, q.Job, dryWord(q.Dry))
	return q
}

// submit hands an accepted request to the scheduler, unless the nightly hold is on or the job is busy.
func (b *Bridge) submit(q *request, now time.Time) {
	if until, held := b.held(now); held {
		q.Note = "waits for the nightly batch (until " + until + ")"
		return
	}
	switch err := b.run.Submit(q.Job, q.Dry, q.Key); {
	case err == nil:
		q.Submitted, q.Note = true, ""
	case errors.Is(err, scheduler.ErrBusy):
		q.Note = "waits for the job's current run to finish"
	default:
		q.Status, q.Note, q.Finished = RunRefused, err.Error(), now.Format(stamp)
	}
}

// held reports whether now is inside natlas.hold, and when the hold ends.
func (b *Bridge) held(now time.Time) (string, bool) {
	if !b.holdOn {
		return "", false
	}
	m := now.Hour()*60 + now.Minute()
	in := m >= b.holdFrom && m < b.holdTo
	if b.holdFrom > b.holdTo { // over midnight
		in = m >= b.holdFrom || m < b.holdTo
	}
	return fmt.Sprintf("%02d:%02d", b.holdTo/60, b.holdTo%60), in
}

// applyResult writes Kronos's view of a request into its record; true if a value changed.
func applyResult(rec *yaml.Node, q *request) bool {
	changed := false
	put := func(key string, n *yaml.Node, want string) {
		cur := store.Get(rec, key)
		if want == "" && (cur == nil || store.IsNull(cur) || cur.Value == "") {
			return
		}
		if cur != nil && cur.Kind == yaml.ScalarNode && !store.IsNull(cur) && cur.Value == n.Value {
			return
		}
		store.Set(rec, key, n)
		changed = true
	}
	put("status", store.Text(q.Status), q.Status)
	put("note", store.Text(q.Note), q.Note)
	put("started", store.Quoted(q.Started), q.Started)
	put("finished", store.Quoted(q.Finished), q.Finished)
	dur := ""
	if q.Finished != "" && q.Started != "" {
		dur = fmt.Sprintf("%.1f", q.Duration)
	}
	put("duration_s", store.Number(dur), dur)
	put("summary", store.Text(q.Summary), q.Summary)
	tail := strings.Join(q.Tail, "\n")
	put("log_tail", store.Lines(tail), tail)
	return changed
}

// trim keeps natlas.keep_runs records: the oldest finished ones move to logs/kronos/runs_YYYYMM.md.
func (b *Bridge) trim(seq *yaml.Node, now time.Time) bool {
	keep := b.cfg.Natlas.KeepRuns // kronos.yml: natlas.keep_runs
	if len(seq.Content) <= keep {
		return false
	}
	type item struct {
		n   *yaml.Node
		at  time.Time
		pos int
	}
	var done []item
	for i, n := range seq.Content {
		r := store.Resolve(n)
		if finished(store.Field(r, "status")) {
			at, _ := parseStamp(store.Field(r, "requested"))
			done = append(done, item{r, at, i})
		}
	}
	sort.SliceStable(done, func(i, k int) bool { return done[i].at.Before(done[k].at) })
	drop := len(seq.Content) - keep
	if drop > len(done) {
		drop = len(done)
	}
	if drop <= 0 {
		return false
	}
	gone := map[int]bool{}
	var moved []*yaml.Node
	for _, it := range done[:drop] {
		gone[it.pos] = true
		moved = append(moved, store.Copy(it.n))
	}
	if err := b.appendHistory(moved, now); err != nil {
		b.log.Warn("old runs kept in runs.md: %v", err)
		return false
	}
	kept := seq.Content[:0]
	for i, n := range seq.Content {
		if !gone[i] {
			kept = append(kept, n)
		}
	}
	seq.Content = kept
	for _, n := range moved {
		delete(b.reqs, reqKey(store.Field(n, "id"), store.Field(n, "requested")))
	}
	return true
}

// appendHistory adds finished runs to logs/kronos/runs_YYYYMM.md (one YAML list per month).
func (b *Bridge) appendHistory(recs []*yaml.Node, now time.Time) error {
	if b.histDir == "" {
		return fmt.Errorf("paths.logs is not set")
	}
	path := filepath.Join(b.histDir, "runs_"+now.Format("200601")+".md")
	body, err := store.Encode(store.Seq(recs...))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(b.histDir, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if info, _ := f.Stat(); info != nil && info.Size() == 0 {
		body = append([]byte("# Natlas run requests moved out of runs.md by Kronos (oldest first).\n"), body...)
	}
	if _, err := f.Write(body); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// mergeConflicts appends records that only a Syncthing conflict copy of runs.md has
// (a request made on the phone while the server changed the file); the copies are deleted
// after the merged runs.md is written. A copy that does not parse is left alone.
func (b *Bridge) mergeConflicts(seq *yaml.Node) (merged []string, changed bool) {
	ext := filepath.Ext(b.runsPath)
	matches, _ := filepath.Glob(strings.TrimSuffix(b.runsPath, ext) + ".sync-conflict-*" + ext)
	ids := map[string]bool{}
	for _, n := range seq.Content {
		r := store.Resolve(n)
		ids[reqKey(store.Field(r, "id"), store.Field(r, "requested"))] = true
	}
	for _, m := range matches {
		recs, err := store.LoadRecords(m, "runs", false)
		if err != nil {
			b.log.Warn("%s left as is: %v", filepath.Base(m), err)
			continue
		}
		for _, r := range recs {
			if k := reqKey(store.Field(r, "id"), store.Field(r, "requested")); store.Field(r, "id") != "" && !ids[k] {
				seq.Content = append(seq.Content, store.Copy(r))
				ids[k], changed = true, true
			}
		}
		merged = append(merged, m)
	}
	return merged, changed || len(merged) > 0
}

// moveFirst puts key first in a mapping (the updated line on top).
func moveFirst(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key && i > 0 {
			k, v := m.Content[i], m.Content[i+1]
			k.HeadComment, m.Content[0].HeadComment = m.Content[0].HeadComment, ""
			rest := append([]*yaml.Node{k, v}, m.Content[:i]...)
			m.Content = append(rest, m.Content[i+2:]...)
			return
		}
	}
}

// reqKey identifies a request: Natlas reuses ids (calendar-sync, calendar-sync-2 …) once old runs are gone.
func reqKey(id, requested string) string { return id + "@" + strings.TrimSpace(requested) }

// parseStamp reads 'YYYY-MM-DD HH:MM:SS' (or with T, or without seconds) as local time, or ISO 8601 with an offset (Natlas).
func parseStamp(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Local(), nil
	}
	for _, layout := range []string{stamp, "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02T15:04"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("bad time %q", s)
}

// readFile returns a file's bytes and a size/mtime signature.
func readFile(path string) ([]byte, string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, "missing", err
	}
	raw, err := os.ReadFile(path)
	return raw, fmt.Sprintf("%d/%d", info.Size(), info.ModTime().UnixNano()), err
}

// dryWord is ", dry run" for log lines about dry runs.
func dryWord(dry bool) string {
	if dry {
		return ", dry run"
	}
	return ""
}

// sortRequests orders requests by when Kronos first saw them.
func sortRequests(list []*request) {
	sort.SliceStable(list, func(i, k int) bool { return list[i].Seen.Before(list[k].Seen) })
}
