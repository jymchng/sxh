package methods

// /auto-mode-setup methods ("Teach auto mode about your environment").
// See docs/protocol/permissions.md, Auto mode setup.
const (
	// PermissionAutoModeSetupStatus says whether the setup can run and
	// whether the user settings already hold autoMode entries.
	PermissionAutoModeSetupStatus = "permission.auto_mode.setup.status"
	// PermissionAutoModeSetupPropose scans the project and asks the
	// model for a proposal; it answers when the proposal is ready.
	PermissionAutoModeSetupPropose = "permission.auto_mode.setup.propose"
	// PermissionAutoModeSetupCancel stops a running scan.
	PermissionAutoModeSetupCancel = "permission.auto_mode.setup.cancel"
	// PermissionAutoModeSetupWrite saves an accepted proposal or removes
	// rules from permissions.allow, in the user settings.
	PermissionAutoModeSetupWrite = "permission.auto_mode.setup.write"
)
