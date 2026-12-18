// Private KMonad-compatible adapter and launchd entry point.
package main

import (
	"log"

	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

func main() {
	if err := platform.RunLaunchAdapter(); err != nil {
		log.Fatal(err)
	}
}
