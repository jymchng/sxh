package memory

// Change operations.
const (
	OpCreated = "created"
	OpUpdated = "updated"
	OpDeleted = "deleted"
	OpRenamed = "renamed"
)

// Change is one file changed by a command.
type Change struct {
	Scope string `json:"scope"`
	Path  string `json:"path"`
	Op    string `json:"op"`
	// FromScope/FromPath are set for OpRenamed.
	FromScope string `json:"from_scope,omitempty"`
	FromPath  string `json:"from_path,omitempty"`
}
