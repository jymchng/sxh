package instructions

import "github.com/sxh-io/sxh/internal/workspace/facts"

// fsys is how discovery reads the file system: the daemon's workspace
// fact cache (PERF-DMN-15), whose answers are dropped the moment a file
// or folder they depend on changes, so an edit, a new or removed
// instruction file or rule counts at the very next discovery, as when
// every discovery walked the folders.
var fsys = facts.Cached
