package daemonlink

import "encoding/json"

// GateClientPrefs is sxhd's per-principal preference store
// (client.prefs.get / client.prefs.set, feature client_prefs; HUB-18).
const GateClientPrefs Gate = "client_prefs"

func init() {
	RegisterGate(GateClientPrefs, []string{"client.prefs.get", "client.prefs.set"})
}

// PrefsWatcher is implemented by links that hear client.prefs.changed:
// another connection of the same principal wrote a preference document.
type PrefsWatcher interface {
	// PrefsChanges carries the key of each changed document. It drops
	// keys when the reader is slow (one pending signal is enough: the
	// reader re-reads the document).
	PrefsChanges() <-chan string
}

var _ PrefsWatcher = (*Client)(nil)

// PrefsChanges implements PrefsWatcher.
func (l *Client) PrefsChanges() <-chan string { return l.prefsChanged }

// notified receives the daemon's notifications outside event streams
// (the SDK's read loop: never blocks).
func (l *Client) notified(method string, params json.RawMessage) {
	if method == "session.open.read" {
		l.openRead(params)
		return
	}
	if method != "client.prefs.changed" {
		return
	}
	var p struct {
		Key string `json:"key"`
	}
	if json.Unmarshal(params, &p) != nil || p.Key == "" {
		return
	}
	select {
	case l.prefsChanged <- p.Key:
	default:
	}
}
