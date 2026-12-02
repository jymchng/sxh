//go:build !unix

package lockfile

import "os"

// Non-unix platforms are not supported by the daemon (it serves a Unix
// socket); the lock degrades to a no-op so the package still builds.
func lockFile(*os.File) error   { return nil }
func unlockFile(*os.File) error { return nil }
