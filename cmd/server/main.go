// Command server is the backward-compatible entrypoint for bin/server.
package main

import (
	"fmt"
	"os"

	"github.com/Md-Shahid-27/agent-registry/internal/bootstrap"
)

var version = "dev"

func main() {
	if err := bootstrap.Run(version); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
