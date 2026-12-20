package application

import (
	"fmt"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/settings"
)

func TestZZDbg(t *testing.T) {
	snap := presetSnap(map[settings.Scope]string{settings.ScopeUser: `{"sandbox":{"network":{"allowLocalPorts":[5432,3000]}}}`})
	e := snap.Entry("sandbox.network.allowLocalPorts")
	fmt.Printf("entry %+v\n", e)
	if e != nil {
		for sc, v := range e.ByScope {
			fmt.Printf("scope %v %T %#v\n", sc, v, v)
		}
	}
	fmt.Printf("tree %#v diag %+v\n", snap.Tree, snap.Diagnostics)
	out, err := config.SandboxWith(config.Sandbox{}, []byte(`{"network":{"allowLocalPorts":[5432,3000]}}`))
	fmt.Println(out.Network.AllowLocalPorts, err)
}
