//go:build !linux && !darwin

package httpapi

func photoProcessMillis() int64 { return -1 }
