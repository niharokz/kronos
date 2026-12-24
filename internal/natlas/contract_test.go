package natlas

import (
	"strings"
	"testing"

	plugin "gitlab.com/niharokz/kronos/integrations/natlas"
)

// The shipped plugin.yml names only contract fields and sends only valid requests.
func TestShippedPluginMatchesContract(t *testing.T) {
	if probs := ValidatePlugin(plugin.PluginYML); len(probs) > 0 {
		t.Fatalf("plugin.yml:\n%s", strings.Join(probs, "\n"))
	}
}

// A plugin that names an unknown field or sends arguments is caught.
func TestValidatePluginCatchesMistakes(t *testing.T) {
	bad := strings.Replace(string(plugin.PluginYML), "{ key: duration_s, label: Took (s), type: number }\n      - { key: last_error", "{ key: secret, type: text }\n      - { key: last_error", 1)
	bad = strings.Replace(bad, "request: { status: queued, source: natlas }", "request: { status: queued, source: natlas, args: x }", 1)
	bad = strings.Replace(bad, "{ key: summary, type: textarea }", "{ key: summary, type: textarea, default: x }", 1)
	probs := strings.Join(ValidatePlugin([]byte(bad)), "\n")
	if !strings.Contains(probs, `"secret"`) || !strings.Contains(probs, "jobs.request must be exactly") || !strings.Contains(probs, `"summary" must have no default`) {
		t.Errorf("problems:\n%s", probs)
	}
	if p := ValidatePlugin([]byte("view: list\n")); len(p) < 3 {
		t.Errorf("empty plugin: %v", p)
	}
}
