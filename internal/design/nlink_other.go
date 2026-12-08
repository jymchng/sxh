//go:build !unix

package design

import "os"

func nlink(os.FileInfo) uint64 { return 1 }
