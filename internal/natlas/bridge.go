package natlas

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"gitlab.com/niharokz/kronos/internal/config"
	"gitlab.com/niharokz/kronos/internal/job"
	"gitlab.com/niharokz/kronos/internal/scheduler"
	"gitlab.com/niharokz/kronos/internal/state"
	"gitlab.com/niharokz/kronos/internal/store"
)

// Runner is what the bridge needs from the scheduler.
type Runner interface {
	Submit(name string, dry bool, ticket string) error
	Busy(name string) bool
	NextRun(name string) time.Time
	Scheduled(name string) bool
}

// stamp is the timestamp layout of both files (local time).
const stamp = "2006-01-02 15:04:05"

// lastRun is what jobs.md shows about a job's last real run.
type lastRun struct {
	Run     time.Time
	OK      time.Time
	Status  string
	Dur     float64
	Err     string
	Tail    []string
	Changed time.Time
}

// request is one runs.md record as Kronos tracks it (kept in natlas_runs.json across restarts).
type request struct {
	ID        string    `json:"id"`
	Key       string    `json:"-"` // reqKey(ID, Requested): the map key and the scheduler ticket
	Job       string    `json:"job"`
	Dry       bool      `json:"dry_run"`
	Requested string    `json:"requested"`
	Status    string    `json:"status"`
	Note      string    `json:"note,omitempty"`
	Started   string    `json:"started,omitempty"`
	Finished  string    `json:"finished,omitempty"`
	Duration  float64   `json:"duration_s,omitempty"`
	Summary   string    `json:"summary,omitempty"`
	Tail      []string  `json:"log_tail,omitempty"`
	Submitted bool      `json:"submitted,omitempty"` // handed to the scheduler
	Seen      time.Time `json:"seen"`                // when Kronos first read it
}

// Bridge keeps jobs.md and runs.md in step with the scheduler (it implements scheduler.Hooks).
type Bridge struct {
	cfg     *config.Config
	run     Runner
	log     *job.Logger
	version string
	now     func() time.Time
	Plugin  []byte // integrations/natlas/plugin.yml, written to <paths.natlas>/plugin.yml when natlas.plugin is on

	jobsPath, runsPath, ownPath, histDir string
	holdFrom, holdTo                     int
	holdOn                               bool

	mu           sync.Mutex
	last         map[string]*lastRun
	running      map[string]time.Time
	reqs         map[string]*request
	jobsBody     string // last jobs.md written (without its updated line)
	parseAlerted bool   // runs.md is broken and the alert went out
	retry        bool   // runs.md changed during our write: process again at once
	poke         chan struct{}
	ready        chan struct{} // closed by Ready: Loop waits for it
}

var _ scheduler.Hooks = (*Bridge)(nil)

// New prepares the bridge from config, state.json and the previous jobs.md (for log tails).
func New(cfg *config.Config, run Runner, version string, log *job.Logger) *Bridge {
	dir := cfg.Paths["natlas"] // kronos.yml: paths.natlas
	b := &Bridge{
		cfg: cfg, run: run, log: log, version: version, now: time.Now,
		jobsPath: filepath.Join(dir, "jobs.md"),
		runsPath: filepath.Join(dir, "runs.md"),
		ownPath:  filepath.Join(filepath.Dir(cfg.Paths["state"]), "natlas_runs.json"), // next to state.json
		histDir:  cfg.Paths["logs"],                                                   // runs_YYYYMM.md beside kronos_YYYYMM.log
		last:     map[string]*lastRun{},
		running:  map[string]time.Time{},
		reqs:     map[string]*request{},
		poke:     make(chan struct{}, 1),
		ready:    make(chan struct{}),
	}
	if cfg.Natlas.Hold != "" {
		b.holdFrom, b.holdTo, _ = config.ParseHold(cfg.Natlas.Hold)
		b.holdOn = true
	}
	b.seed()
	return b
}

// seed loads the last results (state.json + log tails of the old jobs.md) and the tracked requests.
func (b *Bridge) seed() {
	st, err := state.Load(b.cfg.Paths["state"])
	if err != nil {
		b.log.Warn("%v", err)
	}
	old := previousJobs(b.jobsPath)
	for name, s := range st.Jobs {
		l := &lastRun{Run: s.LastRun, OK: s.LastOK, Status: s.LastStatus, Dur: float64(s.DurationMs) / 1000, Err: s.LastError, Changed: s.LastRun}
		if p, ok := old[name]; ok && p.Run.Equal(s.LastRun.Truncate(time.Second)) {
			l.Tail = p.Tail
			if p.Status == JobSkip {
				l.Status = JobSkip
			}
		}
		b.last[name] = l
	}
	raw, err := os.ReadFile(b.ownPath)
	if err == nil {
		var list []*request
		if json.Unmarshal(raw, &list) == nil {
			for _, r := range list {
				r.Key = reqKey(r.ID, r.Requested)
				b.reqs[r.Key] = r
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		b.log.Warn("%v", err)
	}
}

// Ready is called once the schedule is known: fix requests cut off by a restart, write both files.
func (b *Bridge) Ready() {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	for _, r := range b.reqs {
		switch {
		case r.Status == RunRunning:
			r.Status, r.Note, r.Finished = RunFailed, "Kronos restarted during the run", now.Format(stamp)
		case r.Status == RunQueued:
			r.Submitted = false // the queue did not survive the restart: hand it over again
		}
	}
	b.writePlugin()
	b.writeJobs(now, true)
	b.process(now)
	close(b.ready)
}

// writePlugin keeps <paths.natlas>/plugin.yml equal to the shipped one (Natlas loads the tab from there).
func (b *Bridge) writePlugin() {
	if !b.cfg.Natlas.Plugin || len(b.Plugin) == 0 {
		return
	}
	path := filepath.Join(filepath.Dir(b.jobsPath), "plugin.yml")
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, b.Plugin) {
		return
	}
	err := os.MkdirAll(filepath.Dir(path), 0o755)
	if err == nil {
		err = store.AtomicWrite(path, b.Plugin)
	}
	if err != nil {
		b.log.Warn("plugin.yml not written: %v", err)
		return
	}
	b.log.OK("Natlas plugin written to %s", path)
}

// JobStarted marks the job running in jobs.md (and its request in runs.md).
func (b *Bridge) JobStarted(r scheduler.Info) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !r.DryRun {
		b.running[r.Job] = r.Started
	}
	if q := b.reqs[r.Ticket]; r.Ticket != "" && q != nil {
		q.Status, q.Note, q.Started = RunRunning, "", r.Started.Format(stamp)
	}
	now := b.now()
	b.writeJobs(now, false)
	if r.Ticket != "" {
		b.process(now)
	}
}

// JobFinished records the result: jobs.md for real runs, runs.md for Natlas requests.
func (b *Bridge) JobFinished(r scheduler.Info) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	tail := RedactAll(r.Tail)
	if !r.DryRun {
		delete(b.running, r.Job)
		l := b.last[r.Job]
		if l == nil {
			l = &lastRun{}
			b.last[r.Job] = l
		}
		l.Run, l.Dur, l.Tail, l.Changed = r.Started, r.Duration.Seconds(), tail, now
		l.Status, l.Err = r.Status, ""
		if r.Err != nil {
			l.Err = Redact(r.Err.Error())
		} else {
			l.OK = r.Started
		}
	}
	if q := b.reqs[r.Ticket]; r.Ticket != "" && q != nil {
		q.Status = RunDone
		if r.Err != nil {
			q.Status = RunFailed
		}
		q.Finished, q.Duration = now.Format(stamp), r.Duration.Seconds()
		q.Summary, q.Tail = Redact(r.Summary), tail
		if r.Status == JobSkip && q.Summary != "" {
			q.Summary = "skipped: " + q.Summary
		}
	}
	b.writeJobs(now, false)
	b.process(now)
}

// Loop checks runs.md every poll_seconds until ctx ends.
func (b *Bridge) Loop(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-b.ready:
	}
	tick := time.NewTicker(time.Duration(b.cfg.Natlas.PollSeconds) * time.Second) // kronos.yml: natlas.poll_seconds
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-b.poke:
		}
		b.mu.Lock()
		b.process(b.now())
		again := b.retry
		b.mu.Unlock()
		if again {
			select {
			case b.poke <- struct{}{}:
			default:
			}
		}
	}
}

// saveOwn writes the tracked requests to natlas_runs.json.
func (b *Bridge) saveOwn() {
	list := make([]*request, 0, len(b.reqs))
	for _, r := range b.reqs {
		list = append(list, r)
	}
	sortRequests(list)
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return
	}
	if old, err := os.ReadFile(b.ownPath); err == nil && string(old) == string(raw)+"\n" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(b.ownPath), 0o755); err == nil {
		err = store.AtomicWrite(b.ownPath, append(raw, '\n'))
		if err != nil {
			b.log.Warn("%v", err)
		}
	}
}

// alert sends a Telegram alert (failures Natlas cannot show).
func (b *Bridge) alert(text string) {
	b.log.Fail("%s", text)
	scheduler.Alert(b.cfg, b.log, "natlas", text)
}
