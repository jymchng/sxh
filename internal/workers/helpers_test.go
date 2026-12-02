package workers

import (
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// newManagerWithDB builds a second manager over an existing database.
func newManagerWithDB(t *testing.T, db *sqlite.DB) (*Manager, *sqlite.Repos, error) {
	t.Helper()
	repos := sqlite.NewRepos(db)
	return NewManager(db, repos, Config{LeaseTTL: 5 * time.Second, HeartbeatInterval: 2 * time.Second, MaxConcurrent: 4}, nil, nil), repos, nil
}
