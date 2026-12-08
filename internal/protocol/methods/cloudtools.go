package methods

// Push notifications, artifact pages and design projects
// (docs/protocol/cloudtools.md).
const (
	// SessionPresence reports the attached terminal's focus and
	// keypresses (PushNotification's presence check).
	SessionPresence = "session.presence"

	// Pages published with the Artifact tool (artifact.* names the
	// daemon's content-addressed blobs).
	PageList        = "page.list"
	PageGet         = "page.get"
	PageDelete      = "page.delete"
	PageCommentList = "page.comment.list"
	PageCommentAdd  = "page.comment.add"

	// Design projects of the DesignSync tool.
	DesignProjectList = "design.project.list"
)
