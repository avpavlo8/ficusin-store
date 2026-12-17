//go:build linux || darwin

package httpapi

import "syscall"

// Includes all goroutines. Compare the delta with wall time and host metrics.
func photoProcessMillis() int64 {
	var r syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &r) != nil {
		return -1
	}
	return (r.Utime.Nano() + r.Stime.Nano()) / 1e6
}
