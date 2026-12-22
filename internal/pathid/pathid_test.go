package pathid_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/pathid"
)

// realDir is a temp dir spelled as the filesystem spells it (a Mac's /var is /private/var).
func realDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func mkdir(t *testing.T, parts ...string) string {
	t.Helper()
	p := filepath.Join(parts...)
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func link(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Skipf("cannot create a symlink here: %v", err)
	}
}

func TestResolveKeepsTheRestBelowTheDeepestExistingParent(t *testing.T) {
	dir := realDir(t)
	got, err := pathid.Resolve(filepath.Join(dir, "missing", "a", "b.txt"))
	if err != nil {
		t.Fatalf("Resolve of a path under a missing directory: %v", err)
	}
	if want := filepath.Join(dir, "missing", "a", "b.txt"); got != want {
		t.Errorf("Resolve = %q, want %q", got, want)
	}
}

func TestResolveFollowsALinkAboveTheMissingPart(t *testing.T) {
	dir := realDir(t)
	real := mkdir(t, dir, "real")
	link(t, real, filepath.Join(dir, "ln"))
	got, err := pathid.Resolve(filepath.Join(dir, "ln", "new", "f.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(real, "new", "f.txt"); got != want {
		t.Errorf("Resolve = %q, want %q", got, want)
	}
}

func TestResolveLetsADotDotAfterALinkClimbOutOfTheLinksTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a .. in a Windows path is not yet resolved through its link")
	}
	dir := realDir(t)
	target := mkdir(t, dir, "a", "b")
	link(t, target, filepath.Join(dir, "ln"))
	got, err := pathid.Resolve(dir + string(filepath.Separator) + "ln" + string(filepath.Separator) + ".." + string(filepath.Separator) + "f.txt")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "a", "f.txt"); got != want {
		t.Errorf("Resolve through ln/.. = %q, want %q (the parent of the link's target, not of the link)", got, want)
	}
}

func TestResolveRefusesALinkLoop(t *testing.T) {
	dir := realDir(t)
	link(t, filepath.Join(dir, "b"), filepath.Join(dir, "a"))
	link(t, filepath.Join(dir, "a"), filepath.Join(dir, "b"))
	if _, err := pathid.Resolve(mkdir(t, dir, "ok")); err != nil {
		t.Errorf("control: Resolve of a plain directory: %v", err)
	}
	if got, err := pathid.Resolve(filepath.Join(dir, "a", "f.txt")); err == nil {
		t.Errorf("Resolve through a link loop = %q, nil; want an error", got)
	}
}

func TestResolveRefusesADanglingLinkInsteadOfAddingItsName(t *testing.T) {
	dir := realDir(t)
	link(t, filepath.Join(dir, "nowhere"), filepath.Join(dir, "dangling"))
	if _, err := pathid.Resolve(mkdir(t, dir, "ok")); err != nil {
		t.Errorf("control: Resolve of a plain directory: %v", err)
	}
	for _, p := range []string{filepath.Join(dir, "dangling"), filepath.Join(dir, "dangling", "f.txt")} {
		if got, err := pathid.Resolve(p); err == nil {
			t.Errorf("Resolve(%q) = %q, nil; want an error: a dangling link is not a path that does not exist yet", p, got)
		}
	}
}

func TestSameAnswersForTwoSpellingsOfOnePlace(t *testing.T) {
	dir := realDir(t)
	real := mkdir(t, dir, "real")
	mkdir(t, real, "x")
	link(t, real, filepath.Join(dir, "ln"))
	for name, c := range map[string]struct {
		a, b string
		want bool
	}{
		"a link and its target":          {filepath.Join(dir, "ln"), real, true},
		"a dot segment":                  {filepath.Join(real, "x") + string(filepath.Separator) + ".." + string(filepath.Separator) + "y", filepath.Join(real, "y"), true},
		"a missing leaf through a link":  {filepath.Join(dir, "ln", "new"), filepath.Join(real, "new"), true},
		"two different directories":      {real, dir, false},
		"two different missing children": {filepath.Join(real, "x"), filepath.Join(real, "y"), false},
	} {
		got, err := pathid.Same(c.a, c.b)
		if err != nil || got != c.want {
			t.Errorf("%s: Same(%q, %q) = %v, %v; want %v, nil", name, c.a, c.b, got, err, c.want)
		}
	}
}

func TestSameRefusesWhenEitherResolveFails(t *testing.T) {
	dir := realDir(t)
	loop := filepath.Join(dir, "loop")
	link(t, loop, loop)
	ok := mkdir(t, dir, "ok")
	if got, err := pathid.Same(ok, ok); err != nil || !got {
		t.Errorf("control: Same(ok, ok) = %v, %v; want true, nil", got, err)
	}
	for name, c := range map[string][2]string{
		"the same spelling twice": {loop, loop},
		"first fails":             {loop, ok},
		"second fails":            {ok, loop},
	} {
		if got, err := pathid.Same(c[0], c[1]); got || err == nil {
			t.Errorf("%s: Same = %v, %v; want false and an error, never an answer from spelling", name, got, err)
		}
	}
}

func TestInsideAnswersByPathNotByNamePrefix(t *testing.T) {
	dir := realDir(t)
	root := mkdir(t, dir, "b")
	mkdir(t, dir, "bc")
	outside := mkdir(t, dir, "other")
	link(t, outside, filepath.Join(root, "escape"))
	sep := string(filepath.Separator)
	for name, c := range map[string]struct {
		p    string
		want bool
	}{
		"the root itself":                   {root, true},
		"a child":                           {filepath.Join(root, "x.go"), true},
		"a child below a missing directory": {filepath.Join(root, "new", "deep", "x.go"), true},
		"a sibling sharing the root's name": {filepath.Join(dir, "bc"), false},
		"a file of that sibling":            {filepath.Join(dir, "bc", "x.go"), false},
		"the root's parent":                 {dir, false},
		"a dot-dot escape":                  {root + sep + ".." + sep + "other", false},
		"a dot-dot escape that comes back":  {root + sep + ".." + sep + "b" + sep + "x.go", true},
		"a link leaving the root":           {filepath.Join(root, "escape", "x.go"), false},
	} {
		got, err := pathid.Inside(c.p, root)
		if err != nil || got != c.want {
			t.Errorf("%s: Inside(%q, root) = %v, %v; want %v, nil", name, c.p, got, err, c.want)
		}
	}
}

func TestInsideRefusesWhenEitherResolveFails(t *testing.T) {
	dir := realDir(t)
	loop := filepath.Join(dir, "loop")
	link(t, loop, loop)
	dangling := filepath.Join(dir, "dangling")
	link(t, filepath.Join(dir, "nowhere"), dangling)
	ok := mkdir(t, dir, "ok")
	if got, err := pathid.Inside(filepath.Join(ok, "f"), ok); err != nil || !got {
		t.Errorf("control: Inside(ok/f, ok) = %v, %v; want true, nil", got, err)
	}
	for name, c := range map[string][2]string{
		"a looping path in a root":             {filepath.Join(loop, "f"), ok},
		"a looping root":                       {filepath.Join(ok, "f"), loop},
		"the same looping spelling twice":      {loop, loop},
		"the same dangling spelling twice":     {dangling, dangling},
		"a child spelled below a dangling one": {filepath.Join(dangling, "f"), dangling},
	} {
		if got, err := pathid.Inside(c[0], c[1]); got || err == nil {
			t.Errorf("%s: Inside = %v, %v; want false and an error, never an answer from spelling", name, got, err)
		}
	}
}

func TestInsideReturnsAtAVolumeRoot(t *testing.T) {
	dir := realDir(t)
	root := filepath.VolumeName(dir) + string(filepath.Separator)
	for name, c := range map[string]struct {
		p, root string
		want    bool
	}{
		"a directory in the volume root": {dir, root, true},
		"the volume root in a directory": {root, dir, false},
		"the volume root in itself":      {root, root, true},
	} {
		got, err := pathid.Inside(c.p, c.root)
		if err != nil || got != c.want {
			t.Errorf("%s: Inside(%q, %q) = %v, %v; want %v, nil", name, c.p, c.root, got, err, c.want)
		}
	}
}

// onAMac skips unless the temp dir is on a case-insensitive volume of a Mac, where other spellings name one checkout.
func onAMac(t *testing.T, dir string) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("a case-insensitive volume and firmlinks are a Mac's")
	}
	if _, err := os.Stat(strings.ToUpper(dir)); err != nil {
		t.Skip("the volume is case-sensitive")
	}
}

func TestInsideAndSameSeeThroughAnotherLetterCaseOnAMac(t *testing.T) {
	dir := realDir(t)
	onAMac(t, dir)
	root := mkdir(t, dir, "co")
	file := filepath.Join(root, "a.go")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	upperRoot := strings.ToUpper(root)
	if got, err := pathid.Same(upperRoot, root); err != nil || !got {
		t.Errorf("Same(%q, %q) = %v, %v; want true, nil", upperRoot, root, got, err)
	}
	for name, p := range map[string]string{
		"an existing file": filepath.Join(upperRoot, "a.go"),
		"a missing file":   filepath.Join(upperRoot, "new.go"),
	} {
		if got, err := pathid.Inside(p, root); err != nil || !got {
			t.Errorf("%s: Inside(%q, %q) = %v, %v; want true, nil", name, p, root, got, err)
		}
	}
}

func TestInsideSeesThroughTheDataVolumeOnAMac(t *testing.T) {
	dir := realDir(t)
	onAMac(t, dir)
	root := mkdir(t, dir, "co")
	viaData := "/System/Volumes/Data" + root
	if _, err := os.Stat(viaData); err != nil {
		t.Skip("the spelling does not reach the checkout here")
	}
	if got, err := pathid.Inside(viaData+"/a.go", root); err != nil || !got {
		t.Errorf("Inside(%q, %q) = %v, %v; want true, nil", viaData+"/a.go", root, got, err)
	}
	if got, err := pathid.Same(viaData, root); err != nil || !got {
		t.Errorf("Same(%q, %q) = %v, %v; want true, nil", viaData, root, got, err)
	}
}

func TestInsideTakesABackslashForAFileNameOffWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a backslash separates names on Windows")
	}
	dir := realDir(t)
	root := mkdir(t, dir, "co")
	mkdir(t, dir, "other")
	if got, err := pathid.Inside(root+`/x\..\..\other`, root); err != nil || !got {
		t.Errorf(`Inside(root/x\..\..\other, root) = %v, %v; want true, nil: the backslashes are part of one file name`, got, err)
	}
}

func TestInsideRefusesADotDotBelowAPartThatDoesNotExist(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a .. in a Windows path is not yet resolved through its link")
	}
	dir := realDir(t)
	root := mkdir(t, dir, "co")
	if got, err := pathid.Inside(filepath.Join(root, "x"), root); err != nil || !got {
		t.Errorf("control: Inside(root/x, root) = %v, %v; want true, nil", got, err)
	}
	sep := string(filepath.Separator)
	for _, p := range []string{root + sep + "nope" + sep + ".." + sep + "x", root + sep + "nope" + sep + ".." + sep + ".." + sep + "other"} {
		if got, err := pathid.Inside(p, root); got || err == nil {
			t.Errorf("Inside(%q, root) = %v, %v; want false and an error, never an answer from spelling", p, got, err)
		}
	}
}
