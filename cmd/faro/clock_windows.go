package main

import (
	"syscall"
	"time"
	"unsafe"
)

// On Windows time.Now can advance in steps of about 0.5 ms or more, as long as a
// whole query on a small dataset, so latencies come from QueryPerformanceCounter.
var (
	kernel32  = syscall.NewLazyDLL("kernel32.dll")
	qpc       = kernel32.NewProc("QueryPerformanceCounter")
	clockFreq = func() int64 {
		var f int64
		kernel32.NewProc("QueryPerformanceFrequency").Call(uintptr(unsafe.Pointer(&f)))
		return f
	}()
)

// clock returns a monotonic reading for sinceClock.
func clock() int64 {
	var t int64
	qpc.Call(uintptr(unsafe.Pointer(&t)))
	return t
}

func sinceClock(start int64) time.Duration {
	return time.Duration(float64(clock()-start) * float64(time.Second) / float64(clockFreq))
}
