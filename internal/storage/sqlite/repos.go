package sqlite

// Repos bundles every repository over one database handle. It is the only
// database access surface handed to the application layer: no package
// outside internal/storage reaches raw SQL.
type Repos struct {
	DB          *DB
	Sessions    SessionRepo
	Prefs       PrefsRepo
	Turns       TurnRepo
	Items       ItemRepo
	Events      EventRepo
	EventStore  *EventStore
	Outbox      *OutboxStore
	Workers     WorkerRepo
	Leases      LeaseRepo
	Approvals   ApprovalRepo
	Attachments AttachmentRepo
	Artifacts   ArtifactRepo
	Checkpoints CheckpointRepo
	Idempotency IdempotencyRepo
	Actors      ActorRepo
}

// NewRepos wires all repositories over db.
func NewRepos(db *DB) *Repos {
	return &Repos{
		DB:         db,
		Events:     newEventRepo(),
		EventStore: NewEventStore(db),
		Outbox:     NewOutboxStore(db),
	}
}
