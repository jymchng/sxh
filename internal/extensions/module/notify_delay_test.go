package extmodule_test

import (
	"time"

	extmodule "github.com/sxh-io/sxh/internal/extensions/module"
)

// The notification delays of Claude Code (6 s, 60 s) are shortened in
// the tests.
func init() {
	extmodule.PermissionNotificationDelay = 200 * time.Millisecond
	extmodule.IdleNotificationDelay = 300 * time.Millisecond
}
