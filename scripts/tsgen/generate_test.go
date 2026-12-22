package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The committed types are the ones the Go types give: run `make types` after changing them.
func TestGeneratedTypesAreCurrent(t *testing.T) {
	root := filepath.Join("..", "..")
	want, err := Generate(root, roots)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, Output))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is out of date with the Go types: run `make types`", Output)
	}
}

func TestGenerateFollowsTheGoTypes(t *testing.T) {
	sample := "scripts/tsgen/testdata/sample"
	out, err := Generate(filepath.Join("..", ".."), []Root{
		{sample, "Color", "Color", false},
		{sample, "Size*", "Size", false},
		{sample, "Output", "Output", false},
		{sample, "Input", "Input", true},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	for _, want := range []string{
		"/** Color is a set of values. */\nexport type Color = 'red' | 'blue';\nexport const ColorValues: readonly Color[] = ['red', 'blue'];",
		"export type Size = 'small' | 'large';",
		"export type Output = {\n\tid: string;\n\t/** Name is documented. */\n\tname: string;\n",
		"\tnick: string | null;\n",
		"\tcount?: number;\n",
		"\ttags: string[];\n",
		"\tcolor: Color;\n",
		"\tcolors: Color[];\n",
		"\tlabels: Record<string, number>;\n",
		"\tat: string;\n",
		"\traw: unknown;\n",
		"\tchild?: Child | null;\n",
		"\tsize: Size;\n",
		// A type the frontend sends: optional unless required, and so are the types it holds.
		"export type Input = {\n\tname: string;\n\tnote?: string | null;\n\tchild?: Child;\n};",
		"/** Child lives in another package. */\nexport type Child = {\n\tvalue: number;\n};",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing:\n%s\n\nin:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"hidden", "internal"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("%s was generated", unwanted)
		}
	}
}

func TestGenerateRefusesWhatItCannotType(t *testing.T) {
	if _, err := Generate(filepath.Join("..", ".."), []Root{{"scripts/tsgen/testdata/sample", "Missing", "Missing", false}}); err == nil {
		t.Fatal("a missing type was accepted")
	}
	if _, err := Generate(filepath.Join("..", ".."), []Root{{"domain/dat", "Status", "Same", false}, {"domain/dat", "Flag", "Same", false}}); err == nil {
		t.Fatal("two roots of one name were accepted")
	}
}
