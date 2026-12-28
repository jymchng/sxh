package transcript

import (
	"fmt"
	"testing"

	"github.com/alecthomas/chroma/v2/lexers"
)

func TestZZLex(t *testing.T) {
	for _, p := range [][2]string{{"x.js", "javascript"}, {"x.ts", "typescript"}, {"x.py", "python"}, {"x.go", "go"}, {"x.rs", "rust"}, {"x.java", "java"}, {"x.c", "c"}, {"x.cpp", "cpp"}, {"x.cs", "csharp"}, {"x.rb", "ruby"}, {"x.php", "php"}, {"x.sh", "bash"}, {"x.sql", "sql"}, {"x.html", "html"}, {"x.css", "css"}, {"x.json", "json"}, {"x.yaml", "yaml"}, {"x.tsx", "tsx"}, {"x.jsx", "jsx"}, {"x.h", "c"}, {"x.hpp", "c++"}, {"x.yml", "yml"}, {"x.kt", "kotlin"}, {"x.swift", "swift"}} {
		fmt.Printf("%s=%s %s=%s\n", p[0], diffLexerName(p[0]), p[1], lexers.Get(p[1]).Config().Name)
	}
}
