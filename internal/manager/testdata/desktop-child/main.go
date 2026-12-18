package main

import (
	"bytes"
	"fmt"
	"os"
	"time"
)

func main() {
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
	time.Sleep(time.Minute)
}
