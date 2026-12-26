// The scripts windows-release.yml runs, against a scratch git repository and a fake gh.
package windowsrelease_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

const commit = "0123456789abcdef0123456789abcdef01234567"

// fakeGH answers `gh api <path> --jq <expr>` from <dir>/<path with _ for />.json, running the real
// expression, and records every upload.
const fakeGH = `#!/bin/sh
case "$1 $2" in
"release upload")
	# No flags: --clobber would replace a published file.
	[ $# -eq 4 ] || { echo "fake gh: unexpected $*" >&2; exit 2; }
	echo "$3 ${4##*/}" >> "$FAKE/uploads"; exit 0 ;;
esac
[ "$1" = api ] || { echo "fake gh: unexpected $*" >&2; exit 2; }
file=$FAKE/$(printf '%s' "$2" | tr / _).json
if [ -f "$FAKE/api-error" ]; then echo "gh: $(cat "$FAKE/api-error")" >&2; exit 1; fi
[ -f "$file" ] || { echo "gh: Not Found (HTTP 404)" >&2; exit 1; }
[ "$3" = --jq ] || { cat "$file"; exit 0; }
jq -r "$4" "$file"
`

type world struct {
	t   *testing.T
	dir string
	env []string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	testexe.NeedPOSIXShell(t)
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	testexe.Write(t, filepath.Join(bin, "gh"), fakeGH)
	return &world{t, dir, append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE="+dir, "GITHUB_STEP_SUMMARY="+filepath.Join(dir, "summary"), "GITHUB_REPOSITORY=jbuffin/admiral", "FORK_USER=someone",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")}
}

// newGHWorld is a world whose scripts ask the fake gh, which runs jq.
func newGHWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	if _, err := exec.LookPath("jq"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("CI has no jq")
		}
		t.Skip("needs jq")
	}
	return w
}

func (w *world) write(path, body string) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

// api sets what GitHub answers for one path.
func (w *world) api(path, body string) {
	w.write(filepath.Join(w.dir, strings.ReplaceAll(path, "/", "_")+".json"), body)
}

// run runs one of the scripts in wd and returns its stdout and stderr.
func (w *world) run(wd, script string, args ...string) (string, string, error) {
	w.t.Helper()
	abs, err := filepath.Abs(script)
	if err != nil {
		w.t.Fatal(err)
	}
	cmd := exec.Command("sh", append([]string{abs}, args...)...)
	cmd.Dir, cmd.Env = wd, w.env
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	return out.String(), errOut.String(), err
}

func (w *world) git(repo string, args ...string) string {
	w.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = repo, w.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		w.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func refused(t *testing.T, stderr string, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(stderr, want) || strings.Count(strings.TrimSpace(stderr), "\n") != 0 {
		t.Errorf("got %v with %q, want a one-line refusal naming %q", err, stderr, want)
	}
}

func TestCheckRefusesWhatCannotBeReleased(t *testing.T) {
	w := newWorld(t)
	repo := filepath.Join(w.dir, "repo")
	w.write(filepath.Join(repo, "cmd/admiral/main.go"), "x")
	w.git(repo, "init", "-q")
	w.git(repo, "add", "-A")
	w.git(repo, "commit", "-qm", "before Windows")
	w.git(repo, "tag", "-a", "v1.0.0", "-m", "v1.0.0")
	for _, f := range []string{"packaging/makezip/main.go", "packaging/install.ps1", "cmd/admiralw/main.go"} {
		w.write(filepath.Join(repo, f), "x")
	}
	w.git(repo, "add", "-A")
	w.git(repo, "commit", "-qm", "Windows")
	w.git(repo, "tag", "-a", "v1.1.0", "-m", "v1.1.0")
	head := w.git(repo, "rev-parse", "HEAD")
	for tag, path := range map[string]string{"v1.0.1": "packaging/install.ps1", "v1.0.2": "cmd/admiralw"} {
		w.git(repo, "rm", "-rqf", path)
		w.git(repo, "commit", "-qm", "without "+path)
		w.git(repo, "tag", tag)
		w.git(repo, "reset", "-q", "--hard", head)
	}

	for name, args := range map[string][]string{
		"a dry run":                         {"v1.1.0", "true", ""},
		"a dry run ignores a dry_run_id":    {"v1.1.0", "true", "nonsense"},
		"a real run that names its dry run": {"v1.1.0", "false", "42"},
	} {
		out, stderr, err := w.run(repo, "check.sh", args...)
		// The tag is annotated: the commit must be the tagged one, not the tag object.
		if want := "version=1.1.0\ncommit=" + head + "\n"; err != nil || out != want {
			t.Errorf("%s: %v %q %q, want %q", name, err, out, stderr, want)
		}
	}

	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"no v":                          {[]string{"1.1.0", "true", ""}, "v<x.y.z>"},
		"a second line":                 {[]string{"v1.1.0\nx", "true", ""}, "v<x.y.z>"},
		"no such tag":                   {[]string{"v9.9.9", "true", ""}, "no tag v9.9.9"},
		"a tag from before the port":    {[]string{"v1.0.0", "true", ""}, "packaging/makezip"},
		"a tag with no installer":       {[]string{"v1.0.1", "true", ""}, "packaging/install.ps1"},
		"a tag with no launcher":        {[]string{"v1.0.2", "true", ""}, "cmd/admiralw"},
		"a real run with no dry_run_id": {[]string{"v1.1.0", "false", ""}, "dry_run_id"},
		"an id with a second line":      {[]string{"v1.1.0", "false", "42\n43"}, "dry_run_id"},
		"a dry_run that is neither":     {[]string{"v1.1.0", "", ""}, "dry_run"},
	} {
		t.Run(name, func(t *testing.T) {
			_, stderr, err := w.run(repo, "check.sh", c.args...)
			refused(t, stderr, err, c.want)
		})
	}
}

const runPath = "repos/jbuffin/admiral/actions/runs/42"

func runJSON(repo, path, event, branch, conclusion string) string {
	return fmt.Sprintf(`{"repository":{"full_name":%q},"path":%q,"event":%q,"head_branch":%q,"conclusion":%q,"run_attempt":1}`,
		repo, path, event, branch, conclusion)
}

func TestDryRunIsAcceptedOnlyFromThisWorkflowOnMain(t *testing.T) {
	const (
		repo = "jbuffin/admiral"
		wf   = ".github/workflows/windows-release.yml"
	)
	good := runJSON(repo, wf, "workflow_dispatch", "main", "success")
	kept := `{"artifacts":[{"name":"windows-v1.1.0","expired":false}]}`
	for name, c := range map[string]struct{ run, artifacts, want string }{
		"a good dry run":       {good, kept, ""},
		"a ref on the path":    {runJSON(repo, wf+"@main", "workflow_dispatch", "main", "success"), kept, ""},
		"another repository":   {runJSON("x/admiral", wf, "workflow_dispatch", "main", "success"), kept, "repository"},
		"another workflow":     {runJSON(repo, ".github/workflows/ci.yml", "workflow_dispatch", "main", "success"), kept, "workflow"},
		"a pull request":       {runJSON(repo, wf, "pull_request", "main", "success"), kept, "workflow_dispatch"},
		"a branch":             {runJSON(repo, wf, "workflow_dispatch", "topic", "success"), kept, "main"},
		"a failed run":         {runJSON(repo, wf, "workflow_dispatch", "main", "failure"), kept, "succeed"},
		"a re-run":             {strings.Replace(good, `"run_attempt":1`, `"run_attempt":2`, 1), kept, "make a new dry run"},
		"no such run":          {"", kept, "404"},
		"a real run":           {good, `{"artifacts":[]}`, "windows-v1.1.0"},
		"an expired artifact":  {good, `{"artifacts":[{"name":"windows-v1.1.0","expired":true}]}`, "expired"},
		"another tag's upload": {good, `{"artifacts":[{"name":"windows-v1.0.0","expired":false}]}`, "windows-v1.1.0"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newGHWorld(t)
			if c.run != "" {
				w.api(runPath, c.run)
			}
			w.api(runPath+"/artifacts", c.artifacts)
			_, stderr, err := w.run(w.dir, "dryrun.sh", "42", "v1.1.0")
			if c.want == "" {
				if err != nil {
					t.Errorf("refused: %v %s", err, stderr)
				}
				return
			}
			if err == nil || !strings.Contains(stderr, c.want) {
				t.Errorf("got %v with %q, want a refusal naming %q", err, stderr, c.want)
			}
		})
	}
}

var released = []string{
	"admiral-1.1.0-windows-amd64.zip.sha256",
	"admiral-1.1.0-windows-arm64.zip.sha256",
	"install.ps1",
	"admiral-1.1.0-windows-amd64.zip",
	"admiral-1.1.0-windows-arm64.zip",
}

func sum(body string) string {
	h := sha256.Sum256([]byte(body))
	return hex.EncodeToString(h[:])
}

// artifact is the folder a dry run of v1.1.0 uploads.
func (w *world) artifact() (string, map[string]string) {
	dir := filepath.Join(w.dir, "artifact")
	files := map[string]string{"install.ps1": "script", "dryrun.txt": "tag=v1.1.0\ncommit=" + commit + "\n"}
	for _, arch := range []string{"amd64", "arm64"} {
		name := "admiral-1.1.0-windows-" + arch + ".zip"
		files[name] = "zip " + arch
		// Git Bash's sha256sum marks a binary file with an asterisk.
		files[name+".sha256"] = sum("zip "+arch) + " *" + name + "\n"
	}
	for name, body := range files {
		w.write(filepath.Join(dir, name), body)
	}
	return dir, files
}

const releasePath = "repos/jbuffin/admiral/releases/tags/v1.1.0"

func releaseJSON(assets ...string) string {
	return `{"draft":false,"assets":[` + strings.Join(assets, ",") + `]}`
}

func asset(name, body string) string {
	return fmt.Sprintf(`{"name":%q,"state":"uploaded","digest":"sha256:%s"}`, name, sum(body))
}

func (w *world) uploads() []string {
	b, err := os.ReadFile(filepath.Join(w.dir, "uploads"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		w.t.Fatal(err)
	}
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		names = append(names, strings.TrimPrefix(line, "v1.1.0 "))
	}
	return names
}

func TestAttachUploadsTheDryRunsFiles(t *testing.T) {
	for name, c := range map[string]struct {
		onRelease []string
		want      []string
	}{
		"onto an empty release":         {nil, released},
		"finishing a half-done attempt": {[]string{asset("install.ps1", "script")}, slices.DeleteFunc(slices.Clone(released), func(s string) bool { return s == "install.ps1" })},
	} {
		t.Run(name, func(t *testing.T) {
			w := newGHWorld(t)
			dir, _ := w.artifact()
			w.api(releasePath, releaseJSON(append(c.onRelease, asset("admiral-1.1.0-darwin-arm64.tar.gz", "mac"))...))
			if _, stderr, err := w.run(w.dir, "attach.sh", "v1.1.0", commit, dir); err != nil {
				t.Fatalf("attach.sh: %v %s", err, stderr)
			}
			// The zips go last: the checksums and the installer are in place when a zip can be downloaded.
			if got := w.uploads(); !slices.Equal(got, c.want) {
				t.Errorf("uploaded %v, want %v", got, c.want)
			}
		})
	}
}

func TestAttachUploadsNothingWhenSomethingIsWrong(t *testing.T) {
	for name, c := range map[string]struct {
		spoil func(w *world, dir string)
		want  string
	}{
		"no release": {func(w *world, _ string) {
			os.Remove(filepath.Join(w.dir, strings.ReplaceAll(releasePath, "/", "_")+".json"))
		}, "release"},
		"a draft release": {func(w *world, _ string) { w.api(releasePath, `{"draft":true,"assets":[]}`) }, "draft"},
		"a different file attached": {func(w *world, _ string) {
			w.api(releasePath, releaseJSON(asset("admiral-1.1.0-windows-arm64.zip", "old")))
		}, "admiral-1.1.0-windows-arm64.zip"},
		"a broken upload": {func(w *world, _ string) {
			w.api(releasePath, releaseJSON(`{"name":"admiral-1.1.0-windows-arm64.zip","state":"starter","digest":null}`))
		}, "gh release delete-asset v1.1.0 admiral-1.1.0-windows-arm64.zip -R jbuffin/admiral"},
		"a file GitHub has no digest for": {func(w *world, _ string) {
			w.api(releasePath, releaseJSON(`{"name":"install.ps1","state":"uploaded","digest":null}`))
		}, "cannot compare"},
		"a changed arm64 zip":         {func(w *world, dir string) { w.write(filepath.Join(dir, "admiral-1.1.0-windows-arm64.zip"), "other") }, "arm64.zip does not match"},
		"the tag moved":               {func(w *world, dir string) { w.write(filepath.Join(dir, "dryrun.txt"), "tag=v1.1.0\ncommit=ffff\n") }, "commit"},
		"a changed zip":               {func(w *world, dir string) { w.write(filepath.Join(dir, "admiral-1.1.0-windows-amd64.zip"), "other") }, "checksum"},
		"a missing file":              {func(w *world, dir string) { os.Remove(filepath.Join(dir, "install.ps1")) }, "install.ps1"},
		"a file that does not belong": {func(w *world, dir string) { w.write(filepath.Join(dir, "extra.exe"), "x") }, "extra.exe"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newGHWorld(t)
			dir, _ := w.artifact()
			w.api(releasePath, releaseJSON())
			c.spoil(w, dir)
			_, stderr, err := w.run(w.dir, "attach.sh", "v1.1.0", commit, dir)
			if err == nil || !strings.Contains(stderr, c.want) {
				t.Errorf("got %v with %q, want a refusal naming %q", err, stderr, c.want)
			}
			if got := w.uploads(); got != nil {
				t.Errorf("uploaded %v", got)
			}
		})
	}
}

const packagePath = "repos/microsoft/winget-pkgs/contents/manifests/j/jbuffin/Admiral"

func TestWinGetRunsOnlyForAPublishedPackageWithAToken(t *testing.T) {
	for name, c := range map[string]struct {
		set   func(w *world)
		ready string
		note  string
	}{
		"both":                   {func(w *world) { w.api(packagePath, `[]`) }, "true", ""},
		"not in winget-pkgs yet": {func(*world) {}, "false", "by hand"},
		"not set up": {func(w *world) {
			w.api(packagePath, `[]`)
			w.env = append(w.env, "FORK_USER=")
		}, "false", "WINGET_FORK_USER"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newGHWorld(t)
			c.set(w)
			out, stderr, err := w.run(w.dir, "wingetready.sh")
			if err != nil || out != "ready="+c.ready+"\n" || !strings.Contains(stderr, c.note) {
				t.Errorf("got %v %q %q, want ready=%s and a note naming %q", err, out, stderr, c.ready, c.note)
			}
			summary, _ := os.ReadFile(filepath.Join(w.dir, "summary"))
			if !strings.Contains(string(summary), c.note) {
				t.Errorf("run summary %q, want it to name %q", summary, c.note)
			}
		})
	}
	t.Run("GitHub cannot be asked", func(t *testing.T) {
		w := newGHWorld(t)
		w.write(filepath.Join(w.dir, "api-error"), "rate limit exceeded (HTTP 403)")
		out, stderr, err := w.run(w.dir, "wingetready.sh")
		if err == nil || out != "" || !strings.Contains(stderr, "rate limit") {
			t.Errorf("got %v %q %q, want a failure that shows GitHub's answer", err, out, stderr)
		}
	})
}
