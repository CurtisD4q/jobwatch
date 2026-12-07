//go:build windows

package jw

func statSpace(path string) (total, free uint64, ok bool) { return 0, 0, false }
