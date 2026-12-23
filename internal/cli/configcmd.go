package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/savefile"
)

func Config(args []string, std IO) error {
	if len(args) != 1 {
		return usagef("usage: admiral config show | validate | edit")
	}
	dir, err := admiralHome()
	if err != nil {
		return err
	}
	switch args[0] {
	case "show":
		data, err := savefile.ReadFile(filepath.Join(dir, config.FileName))
		if err != nil {
			return err
		}
		_, err = std.Out.Write(data)
		return err
	case "validate":
		data, err := config.ReadConfig(dir)
		if err != nil {
			return err
		}
		if _, err := config.Parse(data); err != nil {
			return fmt.Errorf("%s: %w", filepath.Join(dir, config.FileName), err)
		}
		return nil
	case "edit":
		return configEdit(dir, std)
	}
	return usagef("unknown command %q: want show, validate or edit", "config "+args[0])
}

// configEdit saves only an edit that loads, so it also works on a file that is
// invalid now; an edit that doesn't load is kept in the temporary file.
func configEdit(dir string, std IO) error {
	data, err := config.ReadConfig(dir)
	if err != nil {
		return err
	}
	editor, err := editorCommand()
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "admiral-config-")
	if err != nil {
		return err
	}
	path := filepath.Join(tmp, config.FileName)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	cmd := editor(path)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = std.In, std.Out, std.Err
	if f, ok := std.In.(*os.File); ok {
		cmd.Stdin = f
	}
	if err := cmd.Run(); err != nil {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("the editor failed: %w", err)
	}
	edited, err := savefile.ReadFile(path)
	if err != nil {
		return err
	}
	if string(edited) == string(data) {
		_ = os.RemoveAll(tmp)
		fmt.Fprintln(std.Out, "No changes.")
		return nil
	}
	if err := config.WriteFile(dir, edited); err != nil {
		return fmt.Errorf("%w\nconfig.json was not changed; your edit is in %s", err, path)
	}
	_ = os.RemoveAll(tmp)
	fmt.Fprintln(std.Out, "Saved config.json.")
	return nil
}

// editorCommand is how to open a file in $EDITOR, or in the platform's editor without one.
func editorCommand() (func(path string) *exec.Cmd, error) {
	editor := os.Getenv("EDITOR")
	if editor == "" {
		if hostGOOS == "windows" {
			return func(path string) *exec.Cmd { return exec.Command("notepad.exe", path) }, nil
		}
		editor = "vi"
	}
	shell, ok := stringShell()
	if !ok {
		return nil, errors.New("Git for Windows is needed to run $EDITOR")
	}
	return func(path string) *exec.Cmd {
		cmd := exec.Command(shell, "-c", editor+` "$1"`, "sh", path)
		keepArgsForGitBash(cmd)
		return cmd
	}, nil
}
