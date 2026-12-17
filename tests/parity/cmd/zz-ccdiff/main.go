package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/tests/parity"
)

func main() {
	gold, runs := os.Args[1], os.Args[2]
	fs, _ := filepath.Glob(filepath.Join(gold, "*.json"))
	for _, f := range fs {
		id := strings.TrimSuffix(filepath.Base(f), ".json")
		var a, b parity.Shape
		ga, _ := os.ReadFile(f)
		gb, err := os.ReadFile(filepath.Join(runs, "claude-code", id, "shape.json"))
		if err != nil {
			fmt.Println("MISSING", id)
			continue
		}
		json.Unmarshal(ga, &a)
		json.Unmarshal(gb, &b)
		for _, d := range parity.Compare(&a, &b) {
			d.Run = id
			l, _ := json.Marshal(d)
			fmt.Println(string(l))
		}
	}
}
