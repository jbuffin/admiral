// Command makezip packs <dist>/<name> into <dist>/<name>.zip. Git Bash on Windows ships no zip.
package main

import (
	"archive/zip"
	"log"
	"os"
	"path/filepath"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: makezip <dist> <name>")
	}
	if err := pack(os.Args[1], os.Args[2]); err != nil {
		log.Fatalf("makezip: %v", err)
	}
}

func pack(dist, name string) error {
	out, err := os.Create(filepath.Join(dist, name+".zip"))
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()
	z := zip.NewWriter(out)
	entries, err := os.ReadDir(filepath.Join(dist, name))
	if err != nil {
		return err
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dist, name, e.Name()))
		if err != nil {
			return err
		}
		// The same folder in every version: WinGet upgrades in place, and the logon task stores admiralw.exe's path.
		w, err := z.Create("admiral/" + e.Name())
		if err != nil {
			return err
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
	}
	if err := z.Close(); err != nil {
		return err
	}
	return out.Close()
}
