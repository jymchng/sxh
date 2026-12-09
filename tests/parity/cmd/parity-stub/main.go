// Command parity-stub runs the recording Messages API stand-in of the
// parity harness (package tests/parity/stub).
//
//	parity-stub -addr 127.0.0.1:0 -script scenario.json -log requests.jsonl -url-file url.txt
//
// It prints the base URL on its first line of standard output (and
// writes it to -url-file), then serves until it is interrupted.
// Sending SIGHUP reloads the script and resets its counters.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/sxh-io/sxh/tests/parity/stub"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "listen address")
	scriptPath := flag.String("script", "", "script file (JSON); empty: answer every request with a short text")
	logPath := flag.String("log", "", "JSON lines file the requests are appended to")
	urlFile := flag.String("url-file", "", "file the base URL is written to")
	caOut := flag.String("ca", "", "also act as an HTTPS proxy (CONNECT, TLS terminated with a fresh authority) and write the authority's PEM certificate to this file")
	secrets := flag.String("mask", "", "comma-separated values masked in the records (besides credential headers)")
	flag.Parse()

	load := func() *stub.Script {
		if *scriptPath == "" {
			return nil
		}
		sc, err := stub.LoadScript(*scriptPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "parity-stub:", err)
			os.Exit(2)
		}
		return sc
	}
	opts := stub.Options{}
	if *secrets != "" {
		opts.Secrets = strings.Split(*secrets, ",")
	}
	if *logPath != "" {
		f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			fmt.Fprintln(os.Stderr, "parity-stub:", err)
			os.Exit(2)
		}
		defer f.Close()
		opts.Log = f
	}
	s := stub.New(load(), opts)
	if *caOut != "" {
		ca, err := stub.NewCA()
		if err == nil {
			err = ca.WritePEM(*caOut)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "parity-stub:", err)
			os.Exit(2)
		}
		s.EnableProxy(ca)
	}
	if err := s.Start(*addr); err != nil {
		fmt.Fprintln(os.Stderr, "parity-stub:", err)
		os.Exit(2)
	}
	fmt.Println(s.URL())
	if *urlFile != "" {
		_ = os.WriteFile(*urlFile, []byte(s.URL()+"\n"), 0o600)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	for v := range sig {
		if v == syscall.SIGHUP {
			s.SetScript(load())
			continue
		}
		break
	}
	_ = s.Close()
}
