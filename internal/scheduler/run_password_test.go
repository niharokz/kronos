package scheduler

import (
	"strings"
	"testing"
)

// Script jobs get the environment without the backup password.
func TestCommandsDoNotGetThePassword(t *testing.T) {
	got := strings.Join(withoutPassword([]string{"TZ=UTC", "KRONOS_BACKUP_PASSWORD=x", "KRONOS_CITY=y"}), " ")
	if got != "TZ=UTC KRONOS_CITY=y" {
		t.Errorf("env %q", got)
	}
}
