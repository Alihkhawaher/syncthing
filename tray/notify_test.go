package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestNotifyGateOncePerDay(t *testing.T) {
	g := newNotifyGate()
	day := 24 * time.Hour
	t0 := time.Date(2026, 11, 30, 17, 0, 0, 0, time.UTC)
	if !g.allow(day, t0) {
		t.Fatal("first notification held back")
	}
	// Anything else the same day, of any kind, is held back.
	for _, after := range []time.Duration{10 * time.Second, time.Minute, time.Hour, 23 * time.Hour} {
		if g.allow(day, t0.Add(after)) {
			t.Fatalf("allowed again after %v", after)
		}
	}
	if !g.allow(day, t0.Add(day+time.Minute)) {
		t.Fatal("held back the next day")
	}
}

// The budget survives a restart of the tray.
func TestNotifyGatePersists(t *testing.T) {
	p := filepath.Join(t.TempDir(), "notify-state.json")
	now := time.Now()
	if !newNotifyGateFile(p).allow(24*time.Hour, now) {
		t.Fatal("first notification held back")
	}
	if newNotifyGateFile(p).allow(24*time.Hour, now.Add(time.Hour)) {
		t.Fatal("a restarted tray notified again the same day")
	}
}
