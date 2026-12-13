//go:build !unix

package main

import "os"

func isTerminalFile(*os.File) bool { return false }

func newPausableInput(*os.File) *pausableInput { return nil }
