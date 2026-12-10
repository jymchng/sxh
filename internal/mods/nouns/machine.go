package nouns

import (
	"os/exec"
	"runtime"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/jsrt"
)

var machineOnce struct {
	sync.Once
	sysname, release, machine string
	pms, runtimes             []string
}

// machine is $.session.machine: the kernel, the CPU, and the package
// managers and runtimes on PATH (read once per process).
func machine() *jsrt.Object {
	m := &machineOnce
	m.Do(func() {
		m.sysname = map[string]string{"linux": "Linux", "darwin": "Darwin", "windows": "Windows_NT"}[runtime.GOOS]
		if m.sysname == "" {
			m.sysname = runtime.GOOS
		}
		m.machine = map[string]string{"amd64": "x86_64", "arm64": "arm64", "386": "i686"}[runtime.GOARCH]
		if m.machine == "" {
			m.machine = runtime.GOARCH
		}
		if out, err := exec.Command("uname", "-r").Output(); err == nil {
			m.release = strings.TrimSpace(string(out))
		}
		for _, p := range []string{"npm", "yarn", "pnpm", "bun", "pip", "uv", "cargo", "go", "brew", "apt", "dnf", "pacman"} {
			if _, err := exec.LookPath(p); err == nil {
				m.pms = append(m.pms, p)
			}
		}
		for _, r := range []string{"node", "bun", "deno", "python3", "python", "go", "rustc", "java", "ruby"} {
			if _, err := exec.LookPath(r); err == nil {
				m.runtimes = append(m.runtimes, r)
			}
		}
	})
	return jsrt.NewObject("sysname", m.sysname, "release", m.release, "machine", m.machine,
		"packageManagers", strList(m.pms), "runtimes", strList(m.runtimes))
}
