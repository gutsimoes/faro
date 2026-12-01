//go:build !windows

package main

import "time"

var clockBase = time.Now()

// clock returns a monotonic reading for sinceClock.
func clock() int64 { return int64(time.Since(clockBase)) }

func sinceClock(start int64) time.Duration { return time.Duration(clock() - start) }
