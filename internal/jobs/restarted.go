package jobs

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"gitlab.com/niharokz/kronos/internal/job"
	"gitlab.com/niharokz/kronos/internal/outbox"
)

// restarted sends a Telegram notice when Kronos starts after a host reboot, with
// the time, host uptime and RAM. A container restart (host up for longer) sends nothing.
//
// Options: label (default "Nimory") — the host name shown in the message.

func init() { job.Register("restarted", restarted) }

// rebootWindow is how long after a boot a start still counts as a reboot.
const rebootWindow = 10 * time.Minute

// uptimeFile is a variable so tests can use their own.
var uptimeFile = "/proc/uptime"

func restarted(c *job.Ctx) error {
	up, err := hostUptime()
	if err != nil {
		return err
	}
	uptime := fmt.Sprintf("%dh %dm", int(up.Hours()), int(up.Minutes())%60)
	if up >= rebootWindow {
		c.Log.Skip("Host up for %s – not a reboot, no notice", uptime)
		return nil
	}
	used, total, percent, err := ramUsage()
	if err != nil {
		return err
	}
	// kronos.yml: jobs.restarted.options.label (host name in the message)
	msg := fmt.Sprintf("🏠 %s: Kronos started\n\nTime: %s\nHost up: %s\nRAM: %.1f GB / %.1f GB (%.0f%%)",
		c.String("label", "Nimory"), c.Now.Format("2006-01-02 15:04:05"), uptime, used, total, percent)
	if err := c.Notify(outbox.Notice, "", msg); err != nil {
		return err
	}
	c.Log.OK("Startup notice sent")
	return nil
}

// ramUsage reads /proc/meminfo: used and total GB and percent used.
func ramUsage() (used, total, percent float64, err error) {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, 0, err
	}
	mem := map[string]float64{}
	for _, line := range strings.Split(string(raw), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if fields := strings.Fields(value); len(fields) > 0 {
			kb, _ := strconv.ParseFloat(fields[0], 64)
			mem[key] = kb
		}
	}
	if mem["MemTotal"] == 0 {
		return 0, 0, 0, fmt.Errorf("cannot read MemTotal from /proc/meminfo")
	}
	total = mem["MemTotal"] / 1024 / 1024
	used = total - mem["MemAvailable"]/1024/1024
	return used, total, used / total * 100, nil
}

// hostUptime reads /proc/uptime (not namespaced: the host's uptime).
func hostUptime() (time.Duration, error) {
	raw, err := os.ReadFile(uptimeFile)
	if err != nil {
		return 0, err
	}
	first, _, _ := strings.Cut(strings.TrimSpace(string(raw)), " ")
	secs, err := strconv.ParseFloat(first, 64)
	if err != nil {
		return 0, fmt.Errorf("cannot read %s: %v", uptimeFile, err)
	}
	return time.Duration(secs * float64(time.Second)), nil
}
