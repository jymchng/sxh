package main

import (
	"io"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// restoreGlobalFromBackup is CLAUDE_CODE_RESTORE_CONFIG_FROM_BACKUP for
// a print-mode run (Claude Code 2.1.348, D348-03): a damaged ~/.sxh.json
// is restored from its newest good backup, the notice on stderr.
func restoreGlobalFromBackup(errw io.Writer) {
	if !truthy(envx.Get(sxhhome.EnvRestoreConfigFromBackup)) {
		return
	}
	l := sxhhome.Default()
	if !l.Valid() {
		return
	}
	msg, err := l.RestoreGlobalFromBackup()
	if err != nil {
		msg = "Could not restore the config file: " + err.Error() + "\n"
	}
	if msg != "" {
		_, _ = io.WriteString(errw, "\n"+msg+"\n")
	}
}
