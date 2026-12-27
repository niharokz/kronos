package jobs

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gitlab.com/niharokz/kronos/internal/job"
	"gitlab.com/niharokz/kronos/internal/natlas"
	"gitlab.com/niharokz/kronos/internal/outbox"
)

// weekly_digest sends one Telegram notice with the failed runs of the 7 days before it runs.
// It reads the monthly Kronos logs (paths.logs/kronos_YYYYMM.log) and changes no data file.
//
// A run is a START line followed by "Completed" or a FAIL line. Runs without an end (this
// one, or one cut off by a restart) are not counted, and dry runs are never in the logs.
// An unreadable log, or a week without any run, fails the job: missing data is not good news.
//
// Options: none.

func init() { job.Register("weekly_digest", weeklyDigest) }

// maxError is how many characters of an error the digest shows.
const maxError = 120

// logLine matches "[time] [LEVEL] [job] message" (see job.Logger).
var logLine = regexp.MustCompile(`^\[(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d)\] \[ *([A-Z]+) *\] \[([^\]]+)\] (.*)$`)

// loggedRun is one real run found in the logs.
type loggedRun struct {
	start  time.Time
	done   bool // it reached its end
	failed bool
	err    string // first line of its last error
}

// jobFailures is one job's part of the digest.
type jobFailures struct {
	title   string
	count   int
	last    loggedRun // the latest failed run
	failing bool      // the job's latest run failed
}

// weeklyDigest sends one message about the jobs that failed in the last 7 days.
func weeklyDigest(c *job.Ctx) error {
	from := c.Now.AddDate(0, 0, -7).Truncate(time.Second) // log times have whole seconds
	week := from.Format("2 Jan") + " to " + c.Now.Format("2 Jan")

	text, err := readLogs(c.Path("logs"), from, c.Now) // kronos.yml: paths.logs
	if err != nil {
		return err
	}
	var failures []jobFailures
	var removed []string
	seen := false
	for name, runs := range parseRuns(text) {
		runs = finishedBetween(runs, from, c.Now)
		if len(runs) == 0 {
			continue
		}
		j, ok := c.Cfg.Job(name)
		if !ok {
			removed = append(removed, name)
			continue
		}
		seen = true
		if f := failuresOf(j.DisplayTitle(), runs); f.count > 0 {
			failures = append(failures, f)
		}
	}
	if len(removed) > 0 {
		sort.Strings(removed)
		c.Log.Info("Left out, no longer in kronos.yml: %s", strings.Join(removed, ", "))
	}
	if !seen {
		return fmt.Errorf("The Kronos logs show no job runs from %s, so failures are unknown", week)
	}

	summary, body := digestText(failures)
	if err := c.Notify(outbox.Notice, "Weekly digest", "Kronos week, "+week+"\n"+body); err != nil {
		return err
	}
	c.Log.OK("%s", summary)
	return nil
}

// readLogs joins the monthly logs from one time to another; every one of them must be readable.
// Exact names, so Syncthing conflict copies are never read.
func readLogs(dir string, from, to time.Time) (string, error) {
	months := []string{from.Format("200601")}
	if m := to.Format("200601"); m != months[0] {
		months = append(months, m)
	}
	var b strings.Builder
	for _, m := range months {
		text, err := readText(filepath.Join(dir, "kronos_"+m+".log"))
		if err != nil {
			return "", fmt.Errorf("Cannot read the Kronos log: %w", err)
		}
		b.WriteString(text + "\n")
	}
	return b.String(), nil
}

// parseRuns finds every run in the log text, by job name, oldest first.
func parseRuns(text string) map[string][]*loggedRun {
	runs := map[string][]*loggedRun{}
	open := map[string]*loggedRun{} // runs that may still log an error
	for _, line := range strings.Split(text, "\n") {
		m := logLine.FindStringSubmatch(line)
		if m == nil { // a further line of an error
			continue
		}
		level, name, msg := m[2], m[3], m[4]
		switch r := open[name]; {
		case level == "START":
			at, err := time.ParseInLocation("2006-01-02 15:04:05", m[1], time.Local)
			if err != nil {
				continue
			}
			r = &loggedRun{start: at}
			open[name] = r
			runs[name] = append(runs[name], r)
		case r == nil: // no run: a load error, a skipped slot
		case level == "FAIL" && !strings.HasSuffix(msg, "– job skipped"): // that one is a load error too
			r.done, r.failed, r.err = true, true, msg
		case level == "OK" && msg == "Completed": // it ended well, whatever it logged before
			r.done, r.failed = true, false
			delete(open, name)
		}
	}
	return runs
}

// finishedBetween keeps the finished runs that started between two times.
func finishedBetween(runs []*loggedRun, from, to time.Time) []*loggedRun {
	var out []*loggedRun
	for _, r := range runs {
		if r.done && !r.start.Before(from) && !r.start.After(to) {
			out = append(out, r)
		}
	}
	return out
}

// failuresOf sums up one job's runs (oldest first, at least one).
func failuresOf(title string, runs []*loggedRun) jobFailures {
	f := jobFailures{title: title, failing: runs[len(runs)-1].failed}
	for _, r := range runs {
		if r.failed {
			f.count++
			f.last = *r
		}
	}
	return f
}

// digestText is the one-line summary and the message below its heading.
func digestText(failures []jobFailures) (summary, body string) {
	if len(failures) == 0 {
		return "No failures", "Jobs: no failures"
	}
	sort.Slice(failures, func(a, b int) bool { // still failing first, then the latest failure, then the title
		x, y := failures[a], failures[b]
		if x.failing != y.failing {
			return x.failing
		}
		if !x.last.start.Equal(y.last.start) {
			return x.last.start.After(y.last.start)
		}
		return x.title < y.title
	})
	total := 0
	var b strings.Builder
	for _, f := range failures {
		total += f.count
		now := "ok since"
		if f.failing {
			now = "still failing"
		}
		fmt.Fprintf(&b, "\n%s: failed %s, last %s, %s\n  %s", f.title, plural(f.count, "time"),
			f.last.start.Format("Mon 2 Jan 15:04"), now, shortError(f.last.err))
	}
	summary = plural(total, "failed run") + " in " + plural(len(failures), "job")
	return summary, summary + "\n" + b.String()
}

// shortError hides secrets like the Natlas log does, then cuts (a cut secret would not be recognised).
func shortError(s string) string {
	r := []rune(natlas.Redact(strings.TrimSpace(s)))
	if len(r) > maxError {
		r = r[:maxError]
	}
	return string(r)
}

// plural is "1 job", "2 jobs".
func plural(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}
