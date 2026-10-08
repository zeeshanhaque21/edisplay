package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestProvisionReservesBeforeCallAndDoesNotRepeat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "receipt.json")
	calls := 0
	ensure := func() (string, error) {
		calls++
		if _, err := os.Stat(path + ".pending"); err != nil {
			t.Fatal("remote call made without durable reservation")
		}
		return "FAKE_FOCUS_CALENDAR", nil
	}
	r, err := provision(path, "FAKE_ACCOUNT", ensure)
	if err != nil || r.CalendarID != "FAKE_FOCUS_CALENDAR" {
		t.Fatal("provision did not record the verified calendar")
	}
	if _, err := provision(path, "FAKE_ACCOUNT", ensure); err == nil || calls != 1 {
		t.Fatal("repeat setup must not repeat the external call")
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatal("receipt is not owner-only")
	}
}

func TestAmbiguousFailureKeepsReservationAndDiskFailureMakesNoCall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "receipt.json")
	calls := 0
	ensure := func() (string, error) {
		calls++
		return "", errors.New("FAKE_TIMEOUT_AFTER_CREATE")
	}
	if _, err := provision(path, "FAKE_ACCOUNT", ensure); err == nil {
		t.Fatal("ambiguous failure must not become success")
	}
	if _, err := provision(path, "FAKE_ACCOUNT", ensure); err == nil || calls != 1 {
		t.Fatal("ambiguous provisioning must not repeat")
	}
	badPath := filepath.Join(t.TempDir(), "missing", "receipt.json")
	if _, err := provision(badPath, "FAKE_ACCOUNT", ensure); err == nil || calls != 1 {
		t.Fatal("failed reservation must make zero external calls")
	}
}
