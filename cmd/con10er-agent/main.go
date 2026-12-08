// Command con10er-agent runs on each Docker host and connects to the server.
//
// Milestone M0 only provides the skeleton; enrollment and the mTLS tunnel
// follow in M2 (see docs/konzept.md, section 7).
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/callmetechie/con10er/internal/logging"
	"github.com/callmetechie/con10er/internal/version"
)

func main() {
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("con10er-agent", version.String())
		return
	}

	log := logging.New(os.Stderr, "json", nil)
	log.Error("con10er-agent is not functional yet: the server connection arrives in milestone M2",
		"version", version.Version)
	os.Exit(2)
}
