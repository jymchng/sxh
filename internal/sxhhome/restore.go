package sxhhome

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// EnvRestoreConfigFromBackup is Claude Code 2.1.348's
// CLAUDE_CODE_RESTORE_CONFIG_FROM_BACKUP (D348-03): with it set, a
// print-mode run restores a damaged global state file from its newest
// good backup. (Claude Code exits without it; sxh's readers already
// carry on with a damaged file, and UpdateGlobal leaves it alone.)
const EnvRestoreConfigFromBackup = "CLAUDE_CODE_RESTORE_CONFIG_FROM_BACKUP"

// RestoreGlobalFromBackup replaces a global state file that does not
// parse with its newest backup that does. The damaged file is kept in
// backups/ as <name>.corrupted.<unix ms>. It returns Claude Code's
// notice lines for stderr, "" when the file parses (or is missing).
func (l Layout) RestoreGlobalFromBackup() (string, error) {
	path := l.GlobalFile()
	if path == "" || !l.Valid() {
		return "", nil
	}
	lock, err := acquireWait(path+".lock", 5*time.Second)
	if err != nil {
		return "", err
	}
	defer func() { _ = lock.Release() }()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if len(strings.TrimSpace(string(data))) == 0 || json.Valid(data) {
		return "", nil
	}
	var perr error
	if err := json.Unmarshal(data, &map[string]any{}); err != nil {
		perr = err
	}
	head := fmt.Sprintf("Claude configuration file at %s is corrupted: %v\n", path, perr)
	dir := l.Backups()
	base := filepath.Base(path)
	names := backupNames(dir, base+".backup.")
	var good string
	var goodData []byte
	for i := len(names) - 1; i >= 0; i-- {
		b, err := os.ReadFile(filepath.Join(dir, names[i]))
		if err == nil && json.Valid(b) && len(strings.TrimSpace(string(b))) > 0 {
			good, goodData = filepath.Join(dir, names[i]), b
			break
		}
	}
	if good == "" {
		return head + "No backup of this file was found.\n", nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	kept := filepath.Join(dir, base+".corrupted."+strconv.FormatInt(time.Now().UnixMilli(), 10))
	if err := WriteFileAtomic(kept, data, 0o600); err != nil {
		return "", err
	}
	if err := WriteFileAtomic(path, goodData, 0o600); err != nil {
		return head + "Could not restore the config file: " + err.Error() + "\n", nil
	}
	return head + "The corrupted file has been backed up to: " + kept + "\n\n" +
		"Restored " + path + " from " + good + ". Changes made since that backup are lost.\n", nil
}
