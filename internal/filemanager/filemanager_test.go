package filemanager

import (
	"path/filepath"
	"testing"
)

func TestPathTraversalBlocked(t *testing.T) {
	root := t.TempDir()
	fm, err := NewManager(root)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	// Normal relative path
	p, err := fm.Resolve("site1/public/index.html")
	if err != nil {
		t.Fatalf("expected valid path, got error: %v", err)
	}
	if filepath.Dir(filepath.Dir(filepath.Dir(p))) != fm.Root() {
		t.Fatalf("unexpected resolved path: %s", p)
	}

	// Attempted traversal should stay jailed or fail
	p2, err := fm.Resolve("../../../../etc/passwd")
	if err == nil && p2 == "/etc/passwd" {
		t.Fatalf("path traversal escaped root: %s", p2)
	}
}

func TestCompressAndExtractZip(t *testing.T) {
	root := t.TempDir()
	fm, err := NewManager(root)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	if err := fm.CreateDir("src"); err != nil {
		t.Fatal(err)
	}
	if err := fm.WriteText("src/hello.txt", "hello tengine"); err != nil {
		t.Fatal(err)
	}
	if err := fm.Compress([]string{"src"}, "backup.zip", "zip"); err != nil {
		t.Fatalf("Compress zip failed: %v", err)
	}
	if err := fm.Extract("backup.zip", "out"); err != nil {
		t.Fatalf("Extract zip failed: %v", err)
	}
	got, err := fm.ReadText("out/src/hello.txt")
	if err != nil {
		t.Fatalf("ReadText failed: %v", err)
	}
	if got != "hello tengine" {
		t.Fatalf("unexpected content: %q", got)
	}
}
