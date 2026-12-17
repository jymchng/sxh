package main

import (
	"os"
	"strconv"
	"syscall"
	"testing"
)

// PERF-BOOT-04: the daemon takes the readiness pipe from its
// environment (the variable is removed, the descriptor is not passed to
// its children) and writes one byte to it when it listens.
func TestReadyPipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	// takeReadyPipe owns the descriptor it is given and closes it. Give
	// it a duplicate and close w now: left to the garbage collector, w's
	// finalizer would close its number again later, by then another
	// file's (a settings write in another test failed with "bad file
	// descriptor").
	fd, err := syscall.Dup(int(w.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	t.Setenv(readyFDEnv, strconv.Itoa(fd))
	f := takeReadyPipe()
	if f == nil {
		t.Fatal("no readiness pipe")
	}
	if _, ok := os.LookupEnv(readyFDEnv); ok {
		t.Error("the variable is still set")
	}
	flags, err := unixFcntlGetFD(int(f.Fd()))
	if err != nil || flags&syscall.FD_CLOEXEC == 0 {
		t.Errorf("the descriptor is passed to children: flags %d %v", flags, err)
	}
	signalReady(f)
	var b [2]byte
	n, _ := r.Read(b[:])
	if n != 1 || b[0] != '1' {
		t.Fatalf("read %q", b[:n])
	}
	if n, _ := r.Read(b[:]); n != 0 {
		t.Fatal("the pipe was not closed")
	}
	// Not a pipe, or not a number: nothing.
	file, err := os.CreateTemp(t.TempDir(), "f")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	for _, v := range []string{strconv.Itoa(int(file.Fd())), "x", "2"} {
		t.Setenv(readyFDEnv, v)
		if takeReadyPipe() != nil {
			t.Errorf("%s: taken as a readiness pipe", v)
		}
	}
	signalReady(nil)
}

func unixFcntlGetFD(fd int) (int, error) {
	r, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0)
	if errno != 0 {
		return 0, errno
	}
	return int(r), nil
}
