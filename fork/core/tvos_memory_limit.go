package core

import (
	"runtime/debug"
	"testing"
)

func init() {
	if testing.Testing() {
		return
	}
	debug.SetMemoryLimit(48 << 20)
	debug.SetGCPercent(50)
}
