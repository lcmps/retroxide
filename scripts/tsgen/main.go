// Command tsgen writes the TypeScript types of the API from its Go types, so the frontend's
// types cannot drift from what the server sends. Run it from the module root: go run ./scripts/tsgen
package main

import (
	"bytes"
	"fmt"
	"os"
)

// Output is where the types are written, relative to the module root.
const Output = "frontend/src/lib/api/generated.ts"

func main() {
	content, err := Generate(".", roots)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tsgen:", err)
		os.Exit(1)
	}
	if current, err := os.ReadFile(Output); err == nil && bytes.Equal(current, content) {
		return
	}
	if err := os.WriteFile(Output, content, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "tsgen:", err)
		os.Exit(1)
	}
}
