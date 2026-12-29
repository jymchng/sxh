package procs

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/execution"
)

// Shell processes outlive the daemon (ARCH-19, feature shell_adopt).
//
// With Config.ShimBinary set, every child runs under a small supervisor,
// the shim: the daemon's own binary started as
//
//	<binary> __sxh_procshim <log> <status> <log cap> <managed 0|1> -- <argv...>
//
// in its own session and process group (the group the manager signals).
// The shim starts the command, writes its output to the process log
// itself (the same size-capped ring log, so offsets are the same) and
// forwards every chunk to the daemon on its stdout as a frame; when the
// command ends it writes the exit status to the status file. The daemon
// is therefore not on the output path: when it goes away (planned
// restart, crash) a background command keeps running and logging, and
// the next daemon adopts it (Manager.Recover, StartAdopted): it tails
// the log, sees the status file appear, records the exit and delivers
// the completion notice. Stop and kill signal the group as before.
//
// The shim's stdin is a control pipe from the daemon: the byte 'P'
// marks a foreground run as promoted to the background. End of file
// means the daemon went away; an unpromoted (foreground) run then ends
// with it, as it did when the daemon held its pipes.

// ShimArg is the first argument that turns the daemon binary into the
// shim (cmd/sxh-daemon checks it before anything else).
const ShimArg = "__sxh_procshim"

// IsShim reports whether args (os.Args) start the shim.
func IsShim(args []string) bool { return len(args) > 1 && args[1] == ShimArg }

// Shim file names beside the process log <dir>/<id>.log.
func shimStatusPath(logPath string) string { return strings.TrimSuffix(logPath, ".log") + ".status" }
func shimMarkerPath(logPath string) string { return strings.TrimSuffix(logPath, ".log") + ".shim" }

// shimStatus is the status file the shim writes when the command ended.
type shimStatus struct {
	ExitCode    int       `json:"exit_code"`
	Signal      string    `json:"signal,omitempty"`
	OutputBytes int64     `json:"output_bytes"`
	EndedAt     time.Time `json:"ended_at"`
	// Error is set when the command could not start.
	Error string `json:"error,omitempty"`
}

func readShimStatus(logPath string) (shimStatus, bool) {
	raw, err := os.ReadFile(shimStatusPath(logPath))
	if err != nil {
		return shimStatus{}, false
	}
	var st shimStatus
	if json.Unmarshal(raw, &st) != nil {
		return shimStatus{}, false
	}
	return st, true
}

func writeShimStatus(path string, st shimStatus) error {
	raw, _ := json.Marshal(st)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// shimMarker is the marker file the daemon writes beside the log of a
// process that runs under a shim. Forwarded is the log offset up to
// which a daemon that handed the process over delivered its output
// (process.output); 0 after a crash.
type shimMarker struct {
	Forwarded int64 `json:"forwarded,omitempty"`
}

func readShimMarker(logPath string) (shimMarker, bool) {
	raw, err := os.ReadFile(shimMarkerPath(logPath))
	if err != nil {
		return shimMarker{}, false
	}
	var m shimMarker
	_ = json.Unmarshal(raw, &m)
	return m, true
}

func writeShimMarker(logPath string, m shimMarker) error {
	raw, _ := json.Marshal(m)
	return os.WriteFile(shimMarkerPath(logPath), raw, 0o600)
}

// removeShimFiles deletes the status and marker files of a process.
func removeShimFiles(logPath string) {
	_ = os.Remove(shimStatusPath(logPath))
	_ = os.Remove(shimStatusPath(logPath) + ".tmp")
	_ = os.Remove(shimMarkerPath(logPath))
}

// shimStopByte on the control pipe asks the shim to cut the output (the
// command is about to be stopped); frameStopped answers it.
const (
	shimStopByte = 'S'
	frameStopped = 'z'
)

// Frames on the shim's stdout: kind (1 byte: 'o' stdout, 'e' stderr,
// 'z' the output was cut at a stop),
// logical log offset (8 bytes), length (4 bytes), data.
const frameHeader = 13

func writeFrame(w io.Writer, kind byte, off int64, b []byte) error {
	buf := make([]byte, frameHeader+len(b))
	buf[0] = kind
	binary.BigEndian.PutUint64(buf[1:9], uint64(off))
	binary.BigEndian.PutUint32(buf[9:13], uint32(len(b)))
	copy(buf[frameHeader:], b)
	_, err := w.Write(buf)
	return err
}

func readFrame(r io.Reader) (stream string, off int64, b []byte, err error) {
	var hdr [frameHeader]byte
	if _, err = io.ReadFull(r, hdr[:]); err != nil {
		return "", 0, nil, err
	}
	n := binary.BigEndian.Uint32(hdr[9:13])
	if n > 1<<20 {
		return "", 0, nil, fmt.Errorf("procs: shim frame of %d bytes", n)
	}
	b = make([]byte, n)
	if _, err = io.ReadFull(r, b); err != nil {
		return "", 0, nil, err
	}
	stream = "stdout"
	switch hdr[0] {
	case 'e':
		stream = "stderr"
	case frameStopped:
		stream = "stopped"
	}
	return stream, int64(binary.BigEndian.Uint64(hdr[1:9])), b, nil
}

// RunShim runs the shim (args are os.Args after ShimArg) and returns
// its exit status.
func RunShim(args []string) int {
	// An optional "merge" before "--": stdout and stderr share one pipe.
	merge := len(args) > 4 && args[4] == shimMergeArg
	sep := 4
	if merge {
		sep = 5
	}
	if len(args) < sep+2 || args[sep] != "--" {
		fmt.Fprintln(os.Stderr, "usage: "+ShimArg+" <log> <status> <cap> <managed> ["+shimMergeArg+"] -- <argv...>")
		return 2
	}
	logPath, statusPath := args[0], args[1]
	capBytes, _ := strconv.ParseInt(args[2], 10, 64)
	var managed, ended atomic.Bool // ended: the command exited, its status is being written
	managed.Store(args[3] == "1")
	argv := args[sep+1:]

	// The group's signals are for the command: the shim stays to record
	// how it ended (SIGKILL still ends both). Caught signals are reset to
	// the default in the command, ignored ones would not be. SIGPIPE is
	// caught so a daemon gone away turns frame writes into EPIPE.
	sigs := make(chan os.Signal, 16)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGPIPE)
	go func() {
		for range sigs {
		}
	}()

	rl, err := openRingLog(logPath, capBytes)
	if err != nil {
		_ = writeShimStatus(statusPath, shimStatus{ExitCode: 127, EndedAt: time.Now().UTC(), Error: err.Error()})
		return 1
	}
	// The output is read under one lock (execution.OutputReader): a stop
	// ('S' from the daemon) cuts it at that instant, keeping what the
	// command wrote before even if it was still in the pipe.
	var (
		out     execution.OutputReader
		forward = true
		capKill = func() {}
	)
	sink := func(kind byte) func([]byte) {
		return func(b []byte) {
			off, _ := rl.write(b)
			if forward && writeFrame(os.Stdout, kind, off, b) != nil {
				forward = false // the daemon went away: the log goes on
			}
			if rl.takeExceeded() {
				// Claude Code's 5 GB output limit: the command is killed.
				if forward {
					_ = writeFrame(os.Stdout, kind, off+int64(len(b)), []byte("\n"+OutputCapKilled+"\n"))
				}
				capKill()
			}
		}
	}
	outW, err := out.Pipe(sink('o'))
	if err != nil {
		return 1
	}
	errW := outW
	if !merge {
		if errW, err = out.Pipe(sink('e')); err != nil {
			out.Abort()
			return 1
		}
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = outW, errW
	if err := cmd.Start(); err != nil {
		out.Abort()
		msg := fmt.Sprintf("%s: %v\n", argv[0], err)
		off, _ := rl.write([]byte(msg))
		_ = writeFrame(os.Stdout, 'e', off, []byte(msg))
		rl.close()
		_ = writeShimStatus(statusPath, shimStatus{ExitCode: 127, OutputBytes: rl.end(), EndedAt: time.Now().UTC(), Error: err.Error()})
		return 0
	}
	capKill = func() {
		// The group's other members get SIGTERM (the shim ignores it),
		// the command SIGKILL.
		_ = syscall.Kill(-syscall.Getpgrp(), syscall.SIGTERM)
		_ = cmd.Process.Kill()
	}
	out.Start()

	// Control pipe: 'P' promotes; 'S' cuts the output before the daemon
	// stops the command, answered by a stop frame once every chunk
	// written before is forwarded; end of file means the daemon is gone,
	// which ends a run nobody manages (no record, nothing to adopt).
	go func() {
		b := make([]byte, 1)
		for {
			n, err := os.Stdin.Read(b)
			if n == 1 && b[0] == 'P' {
				managed.Store(true)
			}
			if n == 1 && b[0] == shimStopByte {
				out.Stop()
				_ = writeFrame(os.Stdout, frameStopped, rl.end(), nil)
			}
			if err != nil {
				if !managed.Load() && !ended.Load() {
					rl.remove()
					removeShimFiles(logPath)
					_ = syscall.Kill(0, syscall.SIGKILL) // this group: the command and the shim
				}
				return
			}
		}
	}()

	waitErr := cmd.Wait()
	// The output ends with the command (as Claude Code 2.1.358 makes the
	// result when the shell exits): what is in the pipes now is the last
	// of it, a job the command left running adds nothing.
	out.Stop()
	ended.Store(true)
	code, sig := exitInfo(cmd, waitErr)
	rl.close()
	if err := writeShimStatus(statusPath, shimStatus{ExitCode: code, Signal: sig, OutputBytes: rl.end(), EndedAt: time.Now().UTC()}); err != nil {
		fmt.Fprintf(os.Stderr, "%s: status: %v\n", ShimArg, err)
		return 1
	}
	// The daemon is told now (end of the frames). The shim stays while
	// such a job holds the command's output, reading and dropping what
	// it writes, so that the job is neither blocked nor ended by a
	// closed pipe.
	_ = os.Stdout.Close()
	out.Wait()
	out.Close()
	return 0
}

// shimArgv is the command line of the shim running argv.
func (m *Manager) shimArgv(logPath string, managed, merge bool, argv []string) []string {
	flag := "0"
	if managed {
		flag = "1"
	}
	out := []string{m.cfg.ShimBinary, ShimArg, logPath, shimStatusPath(logPath),
		strconv.FormatInt(m.cfg.LogCapBytes, 10), flag}
	if merge {
		out = append(out, shimMergeArg)
	}
	out = append(out, "--")
	return append(out, argv...)
}

// shimMergeArg asks the shim for one pipe for stdout and stderr
// (StartSpec.MergeOutput).
const shimMergeArg = "merge"

// shimAlive reports whether the shim of an adopted process still runs:
// the recorded pid exists, is not a zombie and has the recorded start
// time (a reused pid is never taken for it).
func shimAlive(rec Process) bool {
	if rec.PID <= 1 {
		return false
	}
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(rec.PID), "stat"))
	if err != nil {
		return !errors.Is(err, os.ErrNotExist) && syscall.Kill(rec.PID, 0) == nil
	}
	s := string(raw)
	if i := strings.LastIndexByte(s, ')'); i > 0 && i+2 < len(s) && s[i+2] == 'Z' {
		return false
	}
	if rec.StartTicks == 0 {
		return true
	}
	ticks, ok := execution.ProcessStartTicks(rec.PID)
	return ok && ticks == rec.StartTicks
}
