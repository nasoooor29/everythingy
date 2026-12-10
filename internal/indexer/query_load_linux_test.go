package indexer

import (
	"os"
	"sort"
	"syscall"
	"testing"
	"time"

	"github.com/nasoooor29/everythingy/internal/search"
)

// TestQueryLoad is opt-in because it scans the complete database many times.
func TestQueryLoad(t *testing.T) {
	path := os.Getenv("INDEXERY_LOAD_DATABASE")
	if path == "" {
		t.Skip("set INDEXERY_LOAD_DATABASE to an existing index")
	}
	warmStart := time.Now()
	if err := search.Search(path, "config", func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	t.Logf("snapshot preparation and warmup=%s", time.Since(warmStart))
	var before, after syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &before); err != nil {
		t.Fatal(err)
	}
	queries := []string{"config", "comf", "file", "index", "nonexistent-query-3829"}
	var durations []time.Duration
	counts := make(map[string]int)
	start := time.Now()
	for n := 0; n < 30; n++ {
		query := queries[n%len(queries)]
		started := time.Now()
		count := 0
		err := search.Search(path, query, func(string) error { count++; return nil })
		durations = append(durations, time.Since(started))
		if err != nil {
			t.Fatal(err)
		}
		if previous, ok := counts[query]; ok && previous != count {
			t.Fatalf("match count changed for %q: %d to %d", query, previous, count)
		}
		counts[query] = count
	}
	elapsed := time.Since(start)
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &after); err != nil {
		t.Fatal(err)
	}
	cpu := time.Duration(after.Utime.Sec-before.Utime.Sec)*time.Second + time.Duration(after.Utime.Usec-before.Utime.Usec)*time.Microsecond + time.Duration(after.Stime.Sec-before.Stime.Sec)*time.Second + time.Duration(after.Stime.Usec-before.Stime.Usec)*time.Microsecond
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	t.Logf("queries=%d elapsed=%s median=%s p95=%s max=%s", len(durations), elapsed, (durations[14]+durations[15])/2, durations[28], durations[29])
	t.Logf("CPU time=%s average CPU=%.1f%% peak process RSS=%.1f MiB; matches=%v", cpu, 100*float64(cpu)/float64(elapsed), float64(after.Maxrss)/1024, counts)
}
