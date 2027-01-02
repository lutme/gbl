// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package gbl

import (
	"os"
	"syscall"
	"testing"
)

// Never change the real console mode during automated runs.
func TestRedirectedConsole(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if detectTerminal(nil) || detectTerminal(w) || enableConsoleVT(w) || consoleSetMode(syscall.Handle(w.Fd()), enableVirtualTerminalProcessing) {
		t.Fatal("pipe treated as console")
	}
}
