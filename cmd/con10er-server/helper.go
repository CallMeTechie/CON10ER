package main

import (
	"os"

	"github.com/callmetechie/con10er/internal/selfupdate"
)

// updateHelper runs inside the helper container of a self-update.
func updateHelper(args []string) int { return selfupdate.RunHelper(args, os.Stderr) }
