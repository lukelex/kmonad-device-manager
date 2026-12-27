// Read-only endpoint sampling of explicitly supplied, stable PIDs.
package main

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/lukelex/kmonad-device-manager/tests/idle"
)

func main() {
	duration := flag.Duration("duration", time.Minute, "window length")
	count := flag.Int("count", 3, "number of windows")
	flag.Parse()
	if flag.NArg() == 0 || *duration <= 0 || *count < 1 {
		fmt.Fprintln(os.Stderr, "usage: cmd [-duration 60s] [-count 3] PID ...")
		os.Exit(2)
	}
	samples := make(map[int]idle.Sample)
	for _, arg := range flag.Args() {
		pid, err := strconv.Atoi(arg)
		if err != nil || pid <= 0 {
			panic("invalid PID")
		}
		samples[pid] = idle.Take(pid)
	}
	for range *count {
		time.Sleep(*duration)
		for pid, start := range samples {
			end := idle.Take(pid)
			fmt.Println(pid, start.Delta(end))
			samples[pid] = end
		}
	}
}
