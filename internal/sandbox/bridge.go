package sandbox

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
)

// bridgeArg is the first argument of the re-executed bridge:
//
//	<this binary> __sxh_sandbox_bridge__ <proxy socket> <port> -- <command...>
//
// The bridge runs inside the sandbox. It listens on 127.0.0.1:<port> in
// the sandbox's private network namespace, forwards every connection to
// the daemon's proxy over the Unix socket, runs the command and exits
// with its exit code.
const bridgeArg = "__sxh_sandbox_bridge__"

// The bridge takes over any binary that links this package (the daemon,
// test binaries) when it is started with bridgeArg, before main runs.
func init() {
	if len(os.Args) >= 5 && os.Args[1] == bridgeArg {
		os.Exit(runBridge(os.Args[2:]))
	}
	if len(os.Args) == 5 && os.Args[1] == connectArg {
		os.Exit(runConnect(os.Args[2], os.Args[3], os.Args[4], os.Stdin, os.Stdout))
	}
}

// connectArg is ssh's ProxyCommand inside the sandbox (GIT_SSH_COMMAND):
//
//	<this binary> __sxh_proxy_connect__ <proxy addr> <host> <port>
//
// It opens a CONNECT tunnel to host:port through the sandbox proxy and
// joins it to stdin and stdout, as Claude Code's socat/nc ProxyCommand
// does.
const connectArg = "__sxh_proxy_connect__"

func runConnect(proxyAddr, host, port string, in io.Reader, out io.Writer) int {
	c, err := net.Dial("tcp", proxyAddr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sandbox proxy:", err)
		return 1
	}
	defer c.Close()
	target := net.JoinHostPort(host, port)
	if _, err := fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		fmt.Fprintln(os.Stderr, "sandbox proxy:", err)
		return 1
	}
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		fmt.Fprintf(os.Stderr, "sandbox proxy: %s: no answer\n", target)
		return 1
	}
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		fmt.Fprintf(os.Stderr, "sandbox proxy: %s: %s %s\n", target, resp.Status, strings.TrimSpace(string(msg)))
		return 1
	}
	go func() {
		_, _ = io.Copy(c, in)
		if cw, ok := c.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}()
	// The tunnel ends when the remote side does.
	_, _ = io.Copy(out, br)
	return 0
}

func runBridge(args []string) int {
	sock, port := args[0], args[1]
	if args[2] != "--" || len(args) < 4 {
		fmt.Fprintln(os.Stderr, "sxh sandbox bridge: bad arguments")
		return 125
	}
	argv := args[3:]
	if ln, err := net.Listen("tcp", "127.0.0.1:"+port); err != nil {
		// The command still runs; its network requests fail.
		fmt.Fprintln(os.Stderr, "sxh sandbox: network bridge failed:", err)
	} else {
		go serveBridge(ln, sock)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "sxh sandbox:", err)
		return 127
	}
	// Signals aimed at the bridge belong to the command.
	sigs := make(chan os.Signal, 8)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	go func() {
		for s := range sigs {
			_ = cmd.Process.Signal(s)
		}
	}()
	err := cmd.Wait()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ee):
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return ee.ExitCode()
	}
	return 126
}

func serveBridge(ln net.Listener, sock string) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			up, err := net.Dial("unix", sock)
			if err != nil {
				return
			}
			defer up.Close()
			pipe(c, up)
		}()
	}
}

// pipe copies both ways until one side ends.
func pipe(a, b net.Conn) {
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
		done <- struct{}{}
	}
	go cp(a, b)
	go cp(b, a)
	<-done
	<-done
}
