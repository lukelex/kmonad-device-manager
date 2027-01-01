package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"time"
)

func main() {
	if os.Args[1] == "--help" {
		fmt.Println("--status-json --control --state-file")
		return
	}
	if os.Args[1] == "--status-json" && os.Args[2] == "--control" {
		fmt.Println(`{"base":"base","layers":["nav"]}`)
		reader := bufio.NewScanner(os.Stdin)
		for reader.Scan() {
			if reader.Text() != "status" {
				os.Exit(3)
			}
			fmt.Println(`{"ok":true,"status":{"base":"base","keyLock":"armed"}}`)
		}
		return
	}
	if os.Args[1] == "--version" {
		fmt.Println("kmonad 0.4.5")
		return
	}
	data, err := os.ReadFile(os.Args[len(os.Args)-1])
	if err != nil || bytes.Contains(data, []byte("INVALID")) {
		os.Exit(1)
	}
	if os.Args[1] == "--dry-run" {
		return
	}
	if err := os.WriteFile(os.Getenv("KDM_TEST_LAUNCH"), data, 0o600); err != nil {
		panic(err)
	}
	for range 1200 {
		if os.Remove(os.Getenv("KDM_TEST_LAUNCH")+".crash") == nil {
			os.Exit(17)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
