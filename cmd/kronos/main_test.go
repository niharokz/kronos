package main

import "testing"

// --now sets a fake clock and needs --dry-run.
func TestTestOptions(t *testing.T) {
	o, err := testOptions(true, "2026-11-30 19:00")
	if err != nil || !o.DryRun || o.Now.Format("2006-01-02 15:04") != "2026-11-30 19:00" {
		t.Errorf("dry run with --now: %+v %v", o, err)
	}
	if o, err := testOptions(false, ""); err != nil || o.DryRun || !o.Now.IsZero() {
		t.Errorf("plain run: %+v %v", o, err)
	}
	if _, err := testOptions(false, "2026-11-30 19:00"); err == nil {
		t.Error("fake clock on real data accepted")
	}
	if _, err := testOptions(true, "30/11 19:00"); err == nil {
		t.Error("bad --now layout accepted")
	}
}
