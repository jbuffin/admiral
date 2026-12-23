package moor

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestALaunchRecordIsAPrivateFileUnderTheShipsName(t *testing.T) {
	home := t.TempDir()
	rec := LaunchRecord{Record: Record{Name: "Saltpaw II", Session: "saltpaw-ii"}, Socket: "/h/tmux.sock", LaunchText: "do it"}
	if err := WriteLaunch(home, rec); err != nil {
		t.Fatal(err)
	}

	got, err := ListLaunches(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != rec.Name || got[0].Socket != rec.Socket || got[0].LaunchText != rec.LaunchText {
		t.Errorf("ListLaunches = %+v, want the record written", got)
	}
	var files []string
	if err := filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == "Saltpaw II.json" {
			files = append(files, path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("files named for the ship = %v, want one", files)
	}
	for path, mode := range map[string]fs.FileMode{files[0]: 0o600, filepath.Dir(files[0]): 0o700} {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != mode {
			t.Errorf("%s is not mode %o (%v)", path, mode, err)
		}
	}
}

func TestALaunchRecordsNameIsNeverAPath(t *testing.T) {
	for _, name := range []string{"", "..", "../x", "a/b"} {
		if err := WriteLaunch(t.TempDir(), LaunchRecord{Record: Record{Name: name}}); err == nil {
			t.Errorf("WriteLaunch took the name %q", name)
		}
	}
}
