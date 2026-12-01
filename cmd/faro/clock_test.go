package main

import (
	"testing"
	"time"
)

func TestClockResolution(t *testing.T) {
	// Spin for 2 ms counting distinct readings; a clock with 0.5 ms steps gives about 4.
	start := clock()
	distinct, last := 0, start
	for sinceClock(start) < 2*time.Millisecond {
		if now := clock(); now != last {
			distinct, last = distinct+1, now
		}
	}
	if distinct < 100 {
		t.Errorf("clock changed %d times in 2 ms, want at least 100", distinct)
	}
}

func TestClockMatchesTime(t *testing.T) {
	start, wall := clock(), time.Now()
	time.Sleep(100 * time.Millisecond)
	got, want := sinceClock(start), time.Since(wall)
	if got < want*8/10 || got > want*12/10 {
		t.Errorf("clock measured %v while time measured %v", got, want)
	}
}
