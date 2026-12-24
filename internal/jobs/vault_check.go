package jobs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"gitlab.com/niharokz/kronos/internal/job"
	"gitlab.com/niharokz/kronos/internal/kshan"
	"gitlab.com/niharokz/kronos/internal/outbox"
	"gitlab.com/niharokz/kronos/internal/store"
)

// vault_check looks for trouble in the vault after the nightly jobs and the backup:
// Syncthing conflict copies anywhere, and data files that cannot be read or parsed.
// A missing file counts only when an enabled job needs it. It only reads the vault;
// problems go out as one Telegram message and one phone inbox card with file names only
// (parser errors can quote a file's text, so they are not even logged).
//
// Options:
//
//	exclude        []                   folders to skip (glob on the vault path or the name)
//	notify         [telegram, phone]    where problems are reported
//	location_file  data/location.md     saved places (Kshan and Natlas own the file)

func init() { job.Register("vault_check", vaultCheck) }

// conflictCopy is how Syncthing names a conflict copy.
const conflictCopy = "*.sync-conflict-*"

// maxNames is how many bytes of file names one message holds (Telegram's limit is 4096).
const maxNames = 3500

// vaultFile is one data file to check.
type vaultFile struct {
	path     string
	check    func(path string) error
	neededBy []string // jobs that fail or lose data without it; none = may be missing
}

func vaultCheck(c *job.Ctx) error {
	vault := c.Path("vault") // kronos.yml: paths.vault
	if !isDir(vault) {
		return missingDir(vault)
	}
	exclude := c.Strings("exclude", nil) // kronos.yml: jobs.vault_check.options.exclude

	conflicts, unreadable, err := scanVault(c, vault, exclude)
	if err != nil {
		return err
	}
	var missing []string
	checked := 0
	for _, f := range vaultFiles(c, vault) {
		name := vaultName(vault, f.path)
		if f.path == "" || inExcluded(name, exclude) {
			continue
		}
		if _, err := os.Stat(f.path); errors.Is(err, fs.ErrNotExist) {
			if anyEnabled(c, f.neededBy) {
				missing = append(missing, name)
			}
			continue
		}
		checked++
		if f.check(f.path) != nil {
			unreadable = append(unreadable, name)
		}
	}

	n := len(conflicts) + len(unreadable) + len(missing)
	if n == 0 {
		c.Log.OK("No problems: %d data files parse, no conflict copies", checked)
		return nil
	}
	text := problemText(
		problems{"Sync conflict copies", conflicts},
		problems{"Cannot be read or parsed", unreadable},
		problems{"Missing", missing},
	)
	for _, line := range strings.Split(text, "\n") {
		if line != "" {
			c.Log.Warn("%s", line)
		}
	}
	title := fmt.Sprintf("Vault check: %d problem(s)", n)
	c.Log.Warn("%s", title) // last, so it is the run's summary in Natlas
	return reportProblems(c, title, text)
}

// scanVault lists conflict copies and folders that cannot be opened, as vault paths.
func scanVault(c *job.Ctx, vault string, exclude []string) (conflicts, unreadable []string, err error) {
	err = filepath.WalkDir(vault, func(p string, d fs.DirEntry, err error) error {
		if cerr := c.Err(); cerr != nil {
			return cerr // timed out
		}
		name := vaultName(vault, p)
		switch {
		case errors.Is(err, fs.ErrNotExist): // gone while scanning
			return nil
		case err != nil:
			unreadable = append(unreadable, name)
			return nil
		case d.IsDir():
			if p != vault && store.Excluded(name, exclude) {
				return filepath.SkipDir
			}
			return nil
		}
		if ok, _ := path.Match(conflictCopy, d.Name()); ok {
			conflicts = append(conflicts, name)
		}
		return nil
	})
	return conflicts, unreadable, err
}

// vaultFiles are the data files to check, each with the parser its job uses.
func vaultFiles(c *job.Ctx, vault string) []vaultFile {
	in := func(rel string) string { return filepath.Join(vault, rel) }
	weather, _ := c.Cfg.Job("kshan_weather")
	phoneLocation := weather.String("location_file", "logs/kshan/weather/location.md") // kronos.yml: jobs.kshan_weather.options.location_file
	if !filepath.IsAbs(phoneLocation) {
		phoneLocation = in(phoneLocation)
	}
	events := func(p string) error { _, err := store.LoadRecords(p, "events", true); return err }
	subscriptions := func(p string) error { _, err := loadSubscriptions(c, p); return err }
	return []vaultFile{
		{c.OptionalPath("events"), events, []string{"event_archive", "event_update", "subscription_update", "kshan_events"}},
		{c.OptionalPath("subscriptions"), subscriptions, []string{"subscription_update", "arthik_subscriptions"}},
		{c.OptionalPath("calendar"), listFile("events"), []string{"calendar_sync"}}, // it writes what daily_update reads
		{c.OptionalPath("calendar_local"), listFile("events"), nil},
		{c.VaultFile("location_file", "data/location.md"), validYAML, nil}, // kronos.yml: jobs.vault_check.options.location_file
		{in("data/bookmark.md"), validYAML, nil},
		{filepath.Join(c.Path("natlas"), "runs.md"), listFile("runs"), nil},
		{c.OptionalPath("kshan_events"), kshan.CheckDrafts, nil},
		{phoneLocation, kshan.CheckLocation, nil},
	}
}

// listFile checks a mapping whose key, if set, is a list of mappings (daily_update, the Natlas bridge).
func listFile(key string) func(string) error {
	return func(p string) error {
		root, err := store.LoadMapping(p, true)
		if err == nil {
			_, err = store.RecordList(store.Get(root, key), filepath.Base(p), key)
		}
		return err
	}
}

// validYAML checks a file Kronos has no parser for: readable, and YAML (or a --- frontmatter block).
func validYAML(p string) error {
	raw, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	var doc yaml.Node
	return yaml.Unmarshal(raw, &doc)
}

// vaultName is p relative to the vault, with slashes (its base name when it lies outside).
func vaultName(vault, p string) string {
	rel, err := filepath.Rel(vault, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return filepath.Base(p)
	}
	return filepath.ToSlash(rel)
}

// inExcluded reports whether a file lies in an excluded folder.
func inExcluded(name string, exclude []string) bool {
	for dir := path.Dir(name); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if store.Excluded(dir, exclude) {
			return true
		}
	}
	return false
}

// anyEnabled reports whether one of these jobs is in kronos.yml and switched on.
func anyEnabled(c *job.Ctx, names []string) bool {
	for _, n := range names {
		if j, ok := c.Cfg.Job(n); ok && j.IsEnabled() {
			return true
		}
	}
	return false
}

// problems is one section of the message.
type problems struct {
	heading string
	names   []string
}

// problemText lists the file names by heading; names beyond maxNames are only counted.
func problemText(sections ...problems) string {
	var b strings.Builder
	left := 0
	for _, s := range sections {
		if len(s.names) == 0 {
			continue
		}
		fmt.Fprintf(&b, "%s:\n", s.heading)
		for _, n := range s.names {
			if b.Len()+len(n) > maxNames {
				left++
				continue
			}
			b.WriteString("- " + n + "\n")
		}
		b.WriteString("\n")
	}
	if left > 0 {
		fmt.Fprintf(&b, "… and %d more\n", left)
	}
	return strings.TrimSpace(b.String())
}

// reportProblems sends one message per channel; one failing channel does not stop the other.
func reportProblems(c *job.Ctx, title, text string) error {
	var errs []error
	for _, ch := range c.Strings("notify", []string{"telegram", "phone"}) { // kronos.yml: jobs.vault_check.options.notify
		switch ch {
		case "telegram":
			errs = append(errs, c.Notify(outbox.Notice, title, title+"\n\n"+text))
		case "phone":
			errs = append(errs, c.PhoneInbox("vault-check-"+c.Now.Format("20060102"), title, text))
		default:
			c.Log.Warn("Unknown notify channel %q (use telegram, phone)", ch)
		}
	}
	return errors.Join(errs...)
}
