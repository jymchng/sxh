package daemonlink

// GatePush: the daemon takes session.presence (feature
// push_notifications), PushNotification's presence check (PUSH-04).
const GatePush Gate = "push_notifications"

func init() { RegisterGate(GatePush, []string{"session.presence"}) }

// GateArtifactPages: the daemon lists the Artifact tool's pages (feature
// artifact_pages), for /artifacts (ART-11).
const GateArtifactPages Gate = "artifact_pages"

func init() { RegisterGate(GateArtifactPages, []string{"page.list"}) }
