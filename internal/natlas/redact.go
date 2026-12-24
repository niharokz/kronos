package natlas

import "regexp"

// redactions replace secrets in log lines before they reach Natlas (and the phone).
var redactions = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]+`), "${1}«redacted»"},
	{regexp.MustCompile(`(?i)\b((?:access|refresh|id)_token|client_secret|password|passwd|api[_-]?key|secret|token|authorization)("?\s*[:=]\s*"?)([^\s"',&]+)`), "${1}${2}«redacted»"},
	{regexp.MustCompile(`(?i)([?&](?:key|token|sig|signature|code|auth)=)[^&\s"]+`), "${1}«redacted»"},
	{regexp.MustCompile(`\b[A-Za-z0-9_-]*[0-9][A-Za-z0-9_-]*[A-Za-z][A-Za-z0-9_-]{30,}\b`), "«redacted»"},
}

// Redact hides tokens, passwords and key-like strings in one line.
func Redact(s string) string {
	for _, r := range redactions {
		s = r.re.ReplaceAllString(s, r.with)
	}
	return s
}

// RedactAll redacts every line.
func RedactAll(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = Redact(l)
	}
	return out
}
