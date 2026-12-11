//go:build !unix

package credstore

import "os"

// ownedBy cannot tell on this platform: no program is trusted.
func ownedBy(os.FileInfo, int) bool { return false }
