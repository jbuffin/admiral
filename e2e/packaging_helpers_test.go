//go:build packaging

package e2e

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

const (
	serviceLabel = "dev.jasonbuffin.admiral"
	releaseVer   = "9.8.7-test"
)

var repoRoot = func() string {
	p, err := filepath.Abs("..")
	if err != nil {
		panic(err)
	}
	return p
}()

// releaseTarget is one tarball make release writes.
type releaseTarget struct {
	goos, goarch string
	topDir       string // admiral-<v>-<goos>-<goarch>
	tarball      string
	sha          string // the checksum file
	extract      string // the tarball unpacked here; <extract>/<topDir>/...
	err          string // non-empty when the tarball is missing or won't unpack
}

// runnable reports whether the test process can execute this target's binary.
func (g releaseTarget) runnable() bool { return g.goos == runtime.GOOS && g.goarch == runtime.GOARCH }

// must fails the test when this target's tarball is missing or won't unpack.
func (g releaseTarget) must(t *testing.T) {
	t.Helper()
	if g.err != "" {
		t.Fatalf("%s: %s", g, g.err)
	}
}

func (g releaseTarget) String() string { return g.goos + "/" + g.goarch }

// releaseSet is what make release builds on this machine: a Mac builds darwin/arm64
// and both Linux targets, Linux builds only its two.
func releaseSet() []releaseTarget {
	var set []releaseTarget
	if runtime.GOOS == "darwin" {
		set = append(set, releaseTarget{goos: "darwin", goarch: "arm64"})
	}
	return append(set, releaseTarget{goos: "linux", goarch: "amd64"}, releaseTarget{goos: "linux", goarch: "arm64"})
}

// nativeTarget is the build machine's own target, the one BIN holds.
func nativeTarget() releaseTarget {
	if runtime.GOOS == "darwin" {
		return releaseTarget{goos: "darwin", goarch: "arm64"}
	}
	return releaseTarget{goos: "linux", goarch: runtime.GOARCH}
}

type release struct {
	root     string          // the temp dir holding everything below; removed after the run
	err      string          // non-empty when make release failed: every dependent test fails with it
	dir      string          // DIST
	bin      string          // the built binary (BIN): the build machine's own
	tarball  string          // the build machine's own tarball, as below
	sha      string          // the checksum file
	topDir   string          // admiral-<v>-<goos>-<goarch>
	extract  string          // the tarball unpacked here; <extract>/<topDir>/...
	targets  []releaseTarget // every tarball the build machine's make release writes
	skipWhy  string
	makeText string
}

var (
	relOnce sync.Once
	rel     release
)

func init() {
	afterRun = append(afterRun, func() {
		if rel.root != "" {
			_ = os.RemoveAll(rel.root)
		}
	})
}

func officialLogoFiles() []string {
	ents, _ := os.ReadDir(filepath.Join(repoRoot, "web", "logos", "official"))
	var names []string
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	return names
}

var releaseBuildMu sync.Mutex

// makeRelease runs one `make release` at a time: each rebuilds web/dist in the checkout.
func makeRelease(t *testing.T, args ...string) ([]byte, error) {
	t.Helper()
	releaseBuildMu.Lock()
	defer releaseBuildMu.Unlock()
	cmd := exec.CommandContext(testCtx(t), "make", append([]string{"release"}, args...)...)
	cmd.Dir = repoRoot
	return cmd.CombinedOutput()
}

// theRelease runs `make release` once for the whole test binary: it is slow
// (it rebuilds the UI) and every release check reads the same output.
func theRelease(t *testing.T) release {
	t.Helper()
	relOnce.Do(func() {
		if len(officialLogoFiles()) > 0 {
			rel.skipWhy = "web/logos/official/ holds personal logos: the shared release build needs a checkout without them"
			return
		}
		tmp, err := os.MkdirTemp("", "admiral-release-")
		if err != nil {
			rel.err = err.Error()
			return
		}
		rel.root = tmp
		rel.dir = filepath.Join(tmp, "dist")
		rel.bin = filepath.Join(tmp, "admiral")
		// A leading v, as in a tag, so this one build also shows it is dropped.
		out, err := makeRelease(t, "VERSION=v"+releaseVer, "DIST="+rel.dir, "BIN="+rel.bin)
		rel.makeText = string(out)
		if err != nil {
			rel.err = "make release VERSION=v" + releaseVer + ": " + err.Error() + "\n" + tail(string(out), 1500)
			return
		}
		rel.targets = unpackTargets(tmp, rel.dir, releaseVer, &rel.err)
		if rel.err != "" {
			return
		}
		native := nativeTarget()
		for _, g := range rel.targets {
			if g.goos == native.goos && g.goarch == native.goarch {
				if g.err != "" {
					rel.err = g.String() + ": " + g.err
					return
				}
				rel.topDir, rel.tarball, rel.sha, rel.extract = g.topDir, g.tarball, g.sha, g.extract
			}
		}
	})
	if rel.skipWhy != "" {
		t.Skip(rel.skipWhy)
	}
	if rel.err != "" {
		t.Fatal(rel.err)
	}
	return rel
}

// unpackTargets names every tarball of this machine's release set under dist and
// unpacks each below root, or sets *errText.
func unpackTargets(root, dist, version string, errText *string) []releaseTarget {
	var out []releaseTarget
	for _, g := range releaseSet() {
		g.topDir = "admiral-" + version + "-" + g.goos + "-" + g.goarch
		g.tarball = filepath.Join(dist, g.topDir+".tar.gz")
		g.sha = g.tarball + ".sha256"
		g.extract = filepath.Join(root, "unpacked", g.goos+"-"+g.goarch)
		if err := os.MkdirAll(g.extract, 0o755); err != nil {
			*errText = err.Error()
			return nil
		}
		if o, err := exec.Command("tar", "-xzf", g.tarball, "-C", g.extract).CombinedOutput(); err != nil {
			g.err = "unpack " + g.tarball + ": " + err.Error() + " " + string(o)
		}
		out = append(out, g)
	}
	return out
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}

func tarEntries(t *testing.T, tarball string) map[string]*tar.Header {
	t.Helper()
	f, err := os.Open(tarball)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("%s is not a gzip file: %v", tarball, err)
	}
	tr := tar.NewReader(gz)
	got := map[string]*tar.Header{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return got
		}
		if err != nil {
			t.Fatal(err)
		}
		got[strings.TrimSuffix(h.Name, "/")] = h
	}
}

func sha256Hex(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

var versionLine = regexp.MustCompile(`^admiral (\S+) \(([0-9a-f]{7,40})(-dirty)?\)\n$`)

func run(t *testing.T, o runOpts, name string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	ctx := testCtx(t)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = o.dir
	cmd.Env = o.env
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
	case asExit(err, &ee) && ctx.Err() == nil:
		code = ee.ExitCode()
	default:
		failRequest(t, fmt.Sprintf("%s %v\nstdout: %s\nstderr: %s", name, args, out.String(), errb.String()), err)
	}
	return out.String(), errb.String(), code
}

type runOpts struct {
	dir string
	env []string
}

func asExit(err error, ee **exec.ExitError) bool {
	e, ok := err.(*exec.ExitError)
	if ok {
		*ee = e
	}
	return ok
}

func writeExec(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	testexe.Write(t, path, content)
}

func keys[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func execOutput(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return string(out), err
}
