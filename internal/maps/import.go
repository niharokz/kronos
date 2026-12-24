package maps

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gitlab.com/niharokz/kronos/internal/job"
	"gitlab.com/niharokz/kronos/internal/outbox"
	"gitlab.com/niharokz/kronos/internal/store"
)

// maps_import: Google Takeout files dropped into paths.maps_inbox become new places in
// paths.locations (location.md). Accepts a Takeout zip, "Saved Places.json" and list CSVs.
//
// Options:
//
//	dedupe_m   100    same name within this many metres = already known
//	types      {}     list name → location type, e.g. { "Want to go": places, Starred: places }
//	settle_s   60     files changed less than this long ago are still arriving: next run
//	notify     true   Telegram summary after an import
//
// Each file ends in <inbox>/done/ (imported, even if nothing was new) or <inbox>/failed/
// (could not be read; one alert). Places without coordinates are listed in the log and skipped.

func init() { job.Register("maps_import", mapsImport) }

// mapsImport imports every settled file in the inbox.
func mapsImport(c *job.Ctx) error {
	inbox := c.Path("maps_inbox") // kronos.yml: paths.maps_inbox
	entries, err := os.ReadDir(inbox)
	if os.IsNotExist(err) {
		c.Log.Skip("Nothing to import (%s does not exist yet)", filepath.Base(inbox))
		return nil
	}
	if err != nil {
		return err
	}
	types := map[string]string{}
	if m, ok := c.Job.Options["types"].(map[string]any); ok { // kronos.yml: jobs.maps_import.options.types
		for k, v := range m {
			types[k] = fmt.Sprint(v)
		}
	}
	settle := time.Duration(c.Int("settle_s", 60)) * time.Second
	var files []string
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || e.IsDir() || strings.HasPrefix(e.Name(), ".") || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		if c.Now.Sub(info.ModTime()) < settle && !c.DryRun {
			c.Log.Info("%s is still arriving – next run", e.Name())
			continue
		}
		files = append(files, e.Name())
	}
	if len(files) == 0 {
		c.Log.Skip("Nothing to import")
		return nil
	}
	sort.Strings(files)

	path := c.Path("locations") // kronos.yml: paths.locations
	pf, err := readPlaces(path)
	if err != nil {
		return err
	}
	dedupe := float64(c.Int("dedupe_m", 100))
	var add []Place
	var report, failed []string
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(inbox, name))
		var places []Place
		if err == nil {
			places, err = readTakeout(name, data, types)
		}
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		newN, dup, noCoord := 0, 0, []string{}
		for _, p := range places {
			switch {
			case !p.HasCoord:
				noCoord = append(noCoord, p.Name)
			case known(pf.places, p, dedupe) || known(add, p, dedupe):
				dup++
			default:
				add = append(add, p)
				newN++
			}
		}
		line := fmt.Sprintf("%s: %d new, %d already known", name, newN, dup)
		if len(noCoord) > 0 {
			line += fmt.Sprintf(", %d without coordinates skipped (%s)", len(noCoord), short(noCoord, 8))
		}
		report = append(report, line)
	}

	if len(add) > 0 {
		out, err := pf.withAppended(add, c.Today.Format("2006-01-02"))
		if err != nil {
			return err
		}
		if now, _ := os.ReadFile(path); string(now) != string(pf.raw) {
			return fmt.Errorf("location.md changed while importing – nothing written, next run tries again")
		}
		if err := c.WriteFile(path, out); err != nil {
			return err
		}
	}
	for _, line := range report {
		c.Log.OK("%s", line)
	}
	if err := moveAll(c, inbox, files, failed); err != nil {
		return err
	}
	if len(report) > 0 && c.Bool("notify", true) { // kronos.yml: jobs.maps_import.options.notify
		text := fmt.Sprintf("Places: %d added to location.md\n%s", len(add), strings.Join(report, "\n"))
		if err := c.Notify(outbox.Notice, "Places imported", text); err != nil {
			c.Log.Warn("Notice not sent: %v", err)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("could not read (moved to failed/): %s", strings.Join(failed, "; "))
	}
	return nil
}

// moveAll files read files into done/ and unreadable ones into failed/, stamped with the time.
func moveAll(c *job.Ctx, inbox string, files, failed []string) error {
	bad := map[string]bool{}
	for _, f := range failed {
		name, _, _ := strings.Cut(f, ":")
		bad[name] = true
	}
	for _, name := range files {
		dir := filepath.Join(inbox, "done")
		if bad[name] {
			dir = filepath.Join(inbox, "failed")
		}
		if err := c.MkdirAll(dir); err != nil {
			return err
		}
		dst := store.UniquePath(dir, c.Now.Format("20060102-150405")+"-"+name)
		if err := c.Move(filepath.Join(inbox, name), dst); err != nil {
			return err
		}
	}
	return nil
}

// short lists up to n names, then "+k more".
func short(names []string, n int) string {
	if len(names) <= n {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:n], ", ") + fmt.Sprintf(" +%d more", len(names)-n)
}
