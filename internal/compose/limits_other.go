//go:build !linux

package compose

import "errors"

var errGone = errors.New("the command has ended")

func limitMemory(int, uint64) error { return nil }

func serverMemory() uint64 { return 0 }
