//go:build !race

package scanner

import (
	"runtime"
	"slices"
	"testing"
	"time"
)

const (
	maxWarmScanDuration = 5 * time.Second
	maxScannerPeakRSS   = 750 * 1024 * 1024
	minSharedLockfile   = 400 * 1024
)

func TestLargeWorkspacePerformanceContract(t *testing.T) {
	fixture := newLargeWorkspaceFixture(t)
	scanner := New(fixture.root)

	warmup, err := scanner.Scan()
	if err != nil {
		t.Fatalf("warmup Scan returned error: %v", err)
	}
	assertLargeWorkspaceResult(t, warmup, fixture)
	if len(fixture.sharedLockfileBytes) != 2 {
		t.Fatalf("shared lockfiles = %d, want 2", len(fixture.sharedLockfileBytes))
	}
	for index, size := range fixture.sharedLockfileBytes {
		if size < minSharedLockfile {
			t.Fatalf("shared lockfile %d = %d bytes, want >= %d", index, size, minSharedLockfile)
		}
	}

	durations := make([]time.Duration, 0, 5)
	retainedHeap := make([]uint64, 0, 5)
	var latest *ScanResult
	for range 5 {
		start := time.Now()
		latest, err = scanner.Scan()
		durations = append(durations, time.Since(start))
		if err != nil {
			t.Fatalf("warm Scan returned error: %v", err)
		}
		assertLargeWorkspaceResult(t, latest, fixture)

		runtime.GC()
		runtime.GC()
		var memory runtime.MemStats
		runtime.ReadMemStats(&memory)
		retainedHeap = append(retainedHeap, memory.HeapAlloc)
		runtime.KeepAlive(latest)
	}

	slices.Sort(durations)
	median := durations[len(durations)/2]
	if median > maxWarmScanDuration {
		t.Fatalf("median warm scan = %s, want <= %s (samples: %v)", median, maxWarmScanDuration, durations)
	}

	firstHeap := retainedHeap[0]
	lastHeap := retainedHeap[len(retainedHeap)-1]
	maxLastHeap := firstHeap + firstHeap/10
	if lastHeap > maxLastHeap {
		t.Fatalf("retained heap grew %.1f%% over five rescans: first=%d last=%d limit=%d samples=%v",
			100*float64(lastHeap-firstHeap)/float64(firstHeap), firstHeap, lastHeap, maxLastHeap, retainedHeap)
	}

	peakRSS := currentProcessPeakRSSBytes()
	if peakRSS == 0 {
		t.Fatal("scanner test process peak RSS measurement is unavailable")
	}
	if peakRSS >= maxScannerPeakRSS {
		t.Fatalf("scanner test process peak RSS = %d bytes, want < %d", peakRSS, maxScannerPeakRSS)
	}

	t.Logf("large workspace: projects=%d usages=%d packages=%d lockfiles=%v median=%s retainedHeap=%v peakRSS=%d",
		fixture.projects, fixture.dependencyUsages, fixture.uniquePackages, fixture.sharedLockfileBytes, median, retainedHeap, peakRSS)
}

func BenchmarkLargeWorkspaceWarmScan(b *testing.B) {
	fixture := newLargeWorkspaceFixture(b)
	scanner := New(fixture.root)
	if _, err := scanner.Scan(); err != nil {
		b.Fatalf("warmup Scan returned error: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		result, err := scanner.Scan()
		if err != nil {
			b.Fatalf("Scan returned error: %v", err)
		}
		if len(result.Projects) != fixture.projects {
			b.Fatalf("projects = %d, want %d", len(result.Projects), fixture.projects)
		}
	}
}

func assertLargeWorkspaceResult(t *testing.T, result *ScanResult, fixture largeWorkspaceFixture) {
	t.Helper()
	if len(result.Projects) != fixture.projects {
		t.Fatalf("projects = %d, want %d", len(result.Projects), fixture.projects)
	}
	if result.TotalDeps != fixture.dependencyUsages {
		t.Fatalf("dependency usages = %d, want %d", result.TotalDeps, fixture.dependencyUsages)
	}
	if result.UniqueDeps != fixture.uniquePackages {
		t.Fatalf("unique packages = %d, want %d", result.UniqueDeps, fixture.uniquePackages)
	}
	for _, project := range result.Projects {
		if len(project.Dependencies) != fixture.dependenciesPerProject {
			t.Fatalf("project %q dependencies = %d, want %d", project.Name, len(project.Dependencies), fixture.dependenciesPerProject)
		}
		for _, dependency := range project.Dependencies {
			if dependency.Source != VersionSourceLockfile {
				t.Fatalf("project %q dependency %q source = %q, want %q",
					project.Name, dependency.Name, dependency.Source, VersionSourceLockfile)
			}
		}
	}
}
