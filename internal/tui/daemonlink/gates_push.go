package daemonlink

// GatePush: the daemon takes session.presence (feature
// push_notifications), PushNotification's presence check (PUSH-04).
const GatePush Gate = "push_notifications"

func init() { RegisterGate(GatePush, []string{"session.presence"}) }
