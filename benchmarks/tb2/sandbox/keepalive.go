// This host-built static executable is mounted read-only into both phases.
// It never executes binaries, scripts or startup hooks from the task image.
package main

import "time"

func main() {
	for {
		time.Sleep(time.Hour)
	}
}
