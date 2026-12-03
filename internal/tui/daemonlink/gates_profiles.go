package daemonlink

// GateProfiles: settings profiles and the session flag scope
// (profiles.list; /profile, --profile, --settings, --setting-sources).
const GateProfiles Gate = "profiles"

func init() {
	RegisterGate(GateProfiles, []string{"profiles.list"})
}
