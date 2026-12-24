package store

import (
	"strings"
	"testing"
)

// Strings PyYAML would misread are single-quoted; ordinary ones stay plain.
func TestText(t *testing.T) {
	for _, s := range []string{"yes", "No", "on", "OFF", "~", "null", "123", "1_000", "0x1F", "1:20", "3.5", ".inf", "2026-12-24", "2026-12-24 18:41:10", "", "<<"} {
		if !PyImplicit(s) {
			t.Errorf("%q should need quotes", s)
		}
	}
	for _, s := range []string{"Home", "notes_backup", "12a", "daily 03:55", "v1.2.5", "Bengaluru, India"} {
		if PyImplicit(s) {
			t.Errorf("%q should stay plain", s)
		}
	}
	m := NewMapping()
	Set(m, "a", Text("yes"))
	Set(m, "b", Lines("one\ntwo"))
	Set(m, "c", Number("12.5"))
	Set(m, "d", Bool(true))
	out, _ := Encode(m)
	if want := "a: 'yes'\nb: |-\n  one\n  two\nc: 12.5\nd: true\n"; string(out) != want {
		t.Errorf("got\n%s", out)
	}
	if !strings.Contains(string(out), "'yes'") {
		t.Error("yes not quoted")
	}
}
