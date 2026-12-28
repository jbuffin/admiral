package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func packed(t *testing.T, name string) []string {
	t.Helper()
	dist := t.TempDir()
	if err := os.Mkdir(filepath.Join(dist, name), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"admiral.exe", "admiralw.exe"} {
		if err := os.WriteFile(filepath.Join(dist, name, f), []byte(f), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := pack(dist, name); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(filepath.Join(dist, name+".zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = z.Close() }()
	var paths []string
	for _, f := range z.File {
		paths = append(paths, f.Name)
	}
	return paths
}

// WinGet unpacks an upgrade into the same folder, and the logon task stores admiralw.exe's full path.
func TestTwoVersionsUnpackToTheSamePaths(t *testing.T) {
	first := packed(t, "admiral-1.0.0-windows-arm64")
	next := packed(t, "admiral-1.1.0-windows-arm64")
	want := []string{"admiral/admiral.exe", "admiral/admiralw.exe"}
	if !slices.Equal(first, want) || !slices.Equal(next, want) {
		t.Errorf("1.0.0 unpacks to %v and 1.1.0 to %v, want %v for both", first, next, want)
	}
}
