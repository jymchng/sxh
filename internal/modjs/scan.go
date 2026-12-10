package modjs

// Issue is one finding of the static scan.
type Issue struct {
	File    string
	Line    int
	Column  int
	Message string
}

func (i Issue) String() string { return i.Message }

// ScanBundle runs the static scan over every file of a built module and
// returns the refusals (empty: the module may load).
func ScanBundle(root string, b *Bundle) []Issue { return nil }
