//go:build !darwin && !linux

package scanner

import "runtime"

func currentProcessPeakRSSBytes() uint64 {
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	return memory.Sys
}
