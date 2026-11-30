package main

import (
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
