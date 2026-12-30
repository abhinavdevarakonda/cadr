package analyzer

import (
	"os"
	"path/filepath"
	"testing"
)

// Version-control and Visual Studio metadata holds copies of source files; it
// must not reach the graph.
func TestScanSkipsMetadataDirectories(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"src/Program.cs", ".svn/pristine/a.svn-base", ".hg/store/b.i", ".vs/App/v17/c.json"} {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	scan, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(scan.Files) != 1 || filepath.Base(scan.Files[0]) != "Program.cs" {
		t.Fatalf("files = %v, want only src/Program.cs", scan.Files)
	}
}
