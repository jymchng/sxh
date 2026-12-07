package sxhhome

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Only a release build moves the files of earlier versions on its own.
func TestAutoModeRules(t *testing.T) {
	env := func(kv ...string) func(string) string {
		return func(k string) string {
			for i := 0; i+1 < len(kv); i += 2 {
				if kv[i] == k {
					return kv[i+1]
				}
			}
			return ""
		}
	}
	cases := []struct {
		name       string
		build      string
		inTest     bool
		overridden bool
		env        func(string) string
		want       autoMode
	}{
		{"release build", "release", false, false, env(), autoRun},
		{"source build", "source", false, false, env(), autoHeld},
		{"unstamped build", "", false, false, env(), autoHeld},
		{"source build, asked", "source", false, false, env(EnvMigrate, "1"), autoRun},
		{"source build, asked with another value", "source", false, false, env(EnvMigrate, "yes"), autoHeld},
		{"release build, turned off", "release", false, false, env(EnvNoMigrate, "1"), autoOff},
		{"turned off wins over asked", "source", false, false, env(EnvNoMigrate, "1", EnvMigrate, "1"), autoOff},
		{"another directory", "release", false, true, env(), autoOff},
		{"another directory, asked", "source", false, true, env(EnvMigrate, "1"), autoOff},
		{"go test, release build", "release", true, false, env(), autoOff},
		{"go test, asked", "source", true, false, env(EnvMigrate, "1"), autoOff},
	}
	for _, c := range cases {
		if got := autoModeOf(c.build, c.inTest, c.overridden, c.env); got != c.want {
			t.Errorf("%s: mode %d, want %d", c.name, got, c.want)
		}
	}
	if Build != "source" {
		t.Fatalf("Build = %q in a source build", Build)
	}
}

// A source build finds the directories of an earlier version: it moves
// nothing, creates nothing, and returns an error that says what to do.
func TestSourceBuildHoldsTheMove(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, ".sxh")
	lg := Legacy{
		ConfigDirs: []string{filepath.Join(root, ".config", "sxh")},
		StateDir:   filepath.Join(root, ".local", "state", "sxh"),
		DataDir:    filepath.Join(root, ".local", "share", "sxh"),
	}
	writeTree(t, lg.ConfigDirs[0], map[string]string{"tui.json": "{}"})
	writeTree(t, lg.StateDir, map[string]string{"history.jsonl": ""})
	writeTree(t, lg.DataDir, map[string]string{"sxh.db": "db"})
	untouched := func() {
		t.Helper()
		for _, d := range []string{lg.ConfigDirs[0], lg.StateDir, lg.DataDir} {
			if fi, err := os.Lstat(d); err != nil || !fi.IsDir() {
				t.Fatalf("%s is no longer a directory: %v", d, err)
			}
		}
		if _, err := os.Lstat(home); err == nil {
			t.Fatal("the new directory was created")
		}
	}

	rep, err := autoMigrateUser(autoHeld, home, lg)
	var held *ErrSourceBuild
	if !errors.As(err, &held) || !rep.Empty() {
		t.Fatalf("user: %+v %v", rep, err)
	}
	if len(held.Dirs) != 2 || held.Home != home {
		t.Fatalf("held %+v", held)
	}
	for _, want := range []string{"source build", lg.ConfigDirs[0], lg.StateDir, EnvMigrate + "=1", EnvNoMigrate + "=1", EnvDir} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the message does not name %q: %s", want, err)
		}
	}
	untouched()

	rep, err = autoMigrateData(autoHeld, home, home, lg.DataDir)
	if !errors.As(err, &held) || !rep.Empty() || len(held.Dirs) != 1 || held.Dirs[0] != lg.DataDir {
		t.Fatalf("data: %+v %v", rep, err)
	}
	untouched()
	// A daemon with its own data directory has nothing to move.
	if rep, err := autoMigrateData(autoHeld, home, filepath.Join(root, "data"), lg.DataDir); err != nil || !rep.Empty() {
		t.Fatalf("data elsewhere: %+v %v", rep, err)
	}
	// Off: nothing, and no complaint.
	if rep, err := autoMigrateUser(autoOff, home, lg); err != nil || !rep.Empty() {
		t.Fatalf("off: %+v %v", rep, err)
	}
	if rep, err := autoMigrateData(autoOff, home, home, lg.DataDir); err != nil || !rep.Empty() {
		t.Fatalf("off, data: %+v %v", rep, err)
	}
	untouched()

	// Nothing of an earlier version: a source build starts as usual.
	empty := Legacy{ConfigDirs: []string{filepath.Join(root, "none")}, StateDir: filepath.Join(root, "none2"), DataDir: filepath.Join(root, "none3")}
	if _, err := autoMigrateUser(autoHeld, home, empty); err != nil {
		t.Fatal(err)
	}
	if _, err := autoMigrateData(autoHeld, home, home, empty.DataDir); err != nil {
		t.Fatal(err)
	}

	// Asked for: the same call moves the files.
	rep, err = autoMigrateUser(autoRun, home, lg)
	if err != nil || len(rep.Moved) == 0 {
		t.Fatalf("run: %+v %v", rep, err)
	}
	if _, err := os.Stat(filepath.Join(home, "tui.json")); err != nil {
		t.Fatal(err)
	}
	// What was moved (now links) is not pending any more.
	if dirs := PendingUser(home, lg); len(dirs) != 0 {
		t.Fatalf("pending after the move: %v", dirs)
	}
	if _, err := autoMigrateUser(autoHeld, home, lg); err != nil {
		t.Fatal(err)
	}
}

// The release workflow is the only place that stamps a build as a
// release; without the stamp no published build would move anything.
func TestReleaseWorkflowStampsTheBuild(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "github.com/sxh-io/sxh/internal/sxhhome.Build=release") {
		t.Fatal("release.yml does not set internal/sxhhome.Build=release with -ldflags -X")
	}
	mk, err := os.ReadFile(filepath.Join("..", "..", "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(mk), "sxhhome.Build=release") {
		t.Fatal("the Makefile stamps a build as a release: make build is a source build")
	}
}
