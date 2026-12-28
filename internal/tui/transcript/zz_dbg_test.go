package transcript

import (
	"fmt"
	"os"
	"testing"

	"github.com/alecthomas/chroma/v2/lexers"
)

func TestZZDbg(t *testing.T) {
	lx := lexers.Get(os.Getenv("L"))
	it, _ := lx.Tokenise(nil, os.Getenv("C")+"\n")
	for _, tk := range refineTokens(lx.Config().Name, it.Tokens()) {
		fmt.Printf("%q %v(%d)\n", tk.Value, tk.Type, tk.Type)
	}
}
