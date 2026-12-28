package transcript

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/alecthomas/chroma/v2/lexers"
)

// temporary: SXH_DUMP=ts go test -run TestZZDump
func TestZZDump(t *testing.T) {
	name := os.Getenv("SXH_DUMP")
	if name == "" {
		t.Skip()
	}
	raw, _ := os.ReadFile("testdata/cc-2.1.358-syntax/" + name + ".txt")
	var src []string
	lang := ""
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(l, "lang ") {
			lang = l[5:]
		}
		if strings.HasPrefix(l, "S") {
			src = append(src, strings.TrimPrefix(l[1:], " "))
		}
	}
	lx := lexers.Get(lang)
	it, _ := lx.Tokenise(nil, strings.Join(src, "\n"))
	var b strings.Builder
	for _, tk := range it.Tokens() {
		if strings.TrimSpace(tk.Value) == "" {
			if strings.Contains(tk.Value, "\n") {
				b.WriteString("\n")
			}
			continue
		}
		fmt.Fprintf(&b, "%s‹%s› ", strings.ReplaceAll(tk.Value, "\n", "⏎\n"), strings.NewReplacer("Literal", "L", "Keyword", "Kw", "Name", "N", "Punctuation", "P", "Operator", "Op", "String", "S", "Comment", "C", "Number", "Num").Replace(tk.Type.String()))
	}
	fmt.Println(lx.Config().Name)
	fmt.Println(b.String())
}
