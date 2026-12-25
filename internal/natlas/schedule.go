package natlas

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"gitlab.com/niharokz/kronos/internal/config"
)

var months = []string{"", "Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}

// Human describes a job's schedule in words, for Natlas and `kronos list`: "daily 03:55", "Mon 11:35", "at start".
func Human(j config.Job) string {
	s := humanSchedule(j.Schedule)
	if j.RunAtStart {
		s += ", at start"
	}
	if len(j.Watch) > 0 {
		s += ", on change"
	}
	return s
}

// humanSchedule handles the shapes kronos.yml uses; anything else stays as written.
func humanSchedule(s string) string {
	switch s {
	case "@startup":
		return "at start"
	case "@manual":
		return "on request"
	case "@daemon":
		return "always running"
	}
	f := strings.Fields(s)
	if len(f) != 5 {
		return s
	}
	min, hour, dom, mon, dow := f[0], f[1], f[2], f[3], f[4]
	mins, okM := nums(min)
	hours, okH := nums(hour)
	if dow != "*" {
		if days, ok := weekdays(dow); ok && dom == "*" && mon == "*" && okM && okH && len(mins) == 1 && len(hours) == 1 {
			return fmt.Sprintf("%s %02d:%02d", days, hours[0], mins[0])
		}
		return s
	}
	switch {
	case okM && okH && dom == "*" && mon == "*":
		var at []string
		for _, h := range hours {
			for _, m := range mins {
				at = append(at, fmt.Sprintf("%02d:%02d", h, m))
			}
		}
		return "daily " + strings.Join(at, ", ")
	case okM && okH && len(hours) == 1 && len(mins) == 1 && isNum(dom) && isNum(mon):
		d, _ := strconv.Atoi(dom)
		m, _ := strconv.Atoi(mon)
		if m >= 1 && m <= 12 {
			return fmt.Sprintf("%d %s %02d:%02d", d, months[m], hours[0], mins[0])
		}
	case okM && hour == "*" && dom == "*" && mon == "*":
		var at []string
		for _, m := range mins {
			at = append(at, fmt.Sprintf(":%02d", m))
		}
		return "hourly at " + strings.Join(at, " and ")
	case okM && len(mins) == 1 && dom == "*" && mon == "*":
		if from, to, ok := strings.Cut(hour, "-"); ok && isNum(from) && isNum(to) {
			a, _ := strconv.Atoi(from)
			b, _ := strconv.Atoi(to)
			return fmt.Sprintf("hourly at :%02d, %02d:%02d–%02d:%02d", mins[0], a, mins[0], b, mins[0])
		}
	case strings.HasPrefix(min, "*/") && dom == "*" && mon == "*":
		every := strings.TrimPrefix(min, "*/")
		if from, to, ok := strings.Cut(hour, "-"); ok && isNum(from) && isNum(to) {
			a, _ := strconv.Atoi(from)
			b, _ := strconv.Atoi(to)
			return fmt.Sprintf("every %s min, %02d:00–%02d:59", every, a, b)
		}
		if hour == "*" {
			return "every " + every + " min"
		}
	}
	return s
}

// weekdays words a day-of-week field: "1" → Mon, "1,4" → Mon, Thu, "1-5" → Mon–Fri; 0 and 7 are Sun.
func weekdays(s string) (string, bool) {
	from, to, isRange := strings.Cut(s, "-")
	sep := ", "
	if isRange {
		s, sep = from+","+to, "–"
	}
	days, ok := nums(s)
	if !ok || isRange && (len(days) != 2 || days[0] >= days[1]) {
		return "", false
	}
	var names []string
	for _, d := range days {
		if d < 0 || d > 7 {
			return "", false
		}
		names = append(names, time.Weekday(d % 7).String()[:3])
	}
	return strings.Join(names, sep), true
}

// nums parses "5" or "17,47" into numbers.
func nums(s string) ([]int, bool) {
	var out []int
	for _, p := range strings.Split(s, ",") {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

// isNum reports whether s is a whole number.
func isNum(s string) bool { _, err := strconv.Atoi(s); return err == nil }
