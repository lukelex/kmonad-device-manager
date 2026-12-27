// Package idle samples counters at the boundaries of a Linux idle run.
// It never opens input nodes, environment files or process command lines.
package idle

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Usage excludes waited-for children and avoids /proc sampling overhead when
// measuring the test process itself.
func Usage() syscall.Rusage {
	var r syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &r); err != nil {
		panic(err)
	}
	return r
}

type thread struct{ ns, voluntary, involuntary int64 }

type Sample struct {
	when                                      time.Time
	start, user, system, reads, writes, bytes int64
	rss, pss, anon                            int64
	threads                                   map[string]thread
}

func number(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		panic(err)
	}
	return n
}

func read(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func field(text, key string) int64 {
	for line := range strings.SplitSeq(text, "\n") {
		if value, ok := strings.CutPrefix(line, key+":"); ok {
			return number(strings.Fields(value)[0])
		}
	}
	panic("missing " + key)
}

func Take(pid int) Sample {
	root := fmt.Sprintf("/proc/%d/", pid)
	stat := read(root + "stat")
	fields := strings.Fields(stat[strings.LastIndex(stat, ") ")+2:])
	io := read(root + "io")
	mem := read(root + "smaps_rollup")
	s := Sample{when: time.Now(), start: number(fields[19]), user: number(fields[11]), system: number(fields[12]),
		reads: field(io, "syscr"), writes: field(io, "syscw"), bytes: field(io, "rchar"),
		rss: field(mem, "Rss"), pss: field(mem, "Pss"), anon: field(mem, "Anonymous"), threads: make(map[string]thread)}
	tasks, err := filepath.Glob(root + "task/*")
	if err != nil {
		panic(err)
	}
	for _, task := range tasks {
		status, err := os.ReadFile(task + "/status")
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			panic(err)
		}
		sched, err := os.ReadFile(task + "/schedstat")
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			panic(err)
		}
		s.threads[task] = thread{number(strings.Fields(string(sched))[0]), field(string(status), "voluntary_ctxt_switches"), field(string(status), "nonvoluntary_ctxt_switches")}
	}
	return s
}

// Use scheduler nanoseconds for CPU: user/system ticks alone are coarse.
func (a Sample) Delta(b Sample) string {
	if a.start != b.start {
		panic("process changed")
	}
	var total thread
	var matched int
	for tid, x := range a.threads {
		if y, ok := b.threads[tid]; ok {
			total.ns += y.ns - x.ns
			total.voluntary += y.voluntary - x.voluntary
			total.involuntary += y.involuntary - x.involuntary
			matched++
		}
	}
	elapsed := b.when.Sub(a.when)
	return fmt.Sprintf("s=%.3f cpu_pct=%.5f cpu_ms=%.3f user_ticks=%d sys_ticks=%d threads=%d/%d/%d vcs=%d ivcs=%d reads=%d writes=%d rchar=%d rss_KiB=%d pss_KiB=%d anon_KiB=%d",
		elapsed.Seconds(), 100*float64(total.ns)/float64(elapsed), float64(total.ns)/1e6, b.user-a.user, b.system-a.system, matched, len(a.threads), len(b.threads), total.voluntary, total.involuntary, b.reads-a.reads, b.writes-a.writes, b.bytes-a.bytes, b.rss, b.pss, b.anon)
}
