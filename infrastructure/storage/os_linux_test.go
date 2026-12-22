//go:build linux

package storage

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// On a filesystem that shares blocks (btrfs, XFS), a clone has the source's content; elsewhere
// cloneInto reports false and leaves the target alone. Set TMPDIR to such a filesystem to run
// the first case.
func TestCloneInto(t *testing.T) {
	folder := t.TempDir()
	content := bytes.Repeat([]byte("retroxide"), 100_000)
	if err := os.WriteFile(filepath.Join(folder, "source"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	source, err := os.Open(filepath.Join(folder, "source"))
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	target, err := os.Create(filepath.Join(folder, "target"))
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	cloned := cloneInto(target, source)
	got, err := os.ReadFile(filepath.Join(folder, "target"))
	if err != nil {
		t.Fatal(err)
	}
	if !cloned {
		if len(got) != 0 {
			t.Fatalf("a failed clone wrote %d bytes", len(got))
		}
		t.Skip("this filesystem cannot share blocks")
	}
	if !bytes.Equal(got, content) {
		t.Fatal("the clone differs from its source")
	}
}
