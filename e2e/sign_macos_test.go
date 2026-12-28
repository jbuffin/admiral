//go:build packaging

// The macOS signing and notarization scripts, and the hardened Mac build, run against fake Apple tools.
package e2e

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

const (
	signTeam     = "5ABCD12345" // starts with a digit, so an unquoted requirement is a syntax error
	signIdentity = "Developer ID Application: Fake Person (5ABCD12345)"
	signKeyText  = "fake-notary-key-text"
	signKeyID    = "fake-notary-key-id"
	signIssuer   = "fake-notary-issuer-id"
	submissionID = "11111111-2222-3333-4444-555555555555"
	appleLogLine = "fake-apple-log: the signature of the binary is invalid"
)

var signVars = []string{"SIGN_IDENTITY", "APPLE_TEAM_ID", "NOTARY_KEY_FILE", "NOTARY_KEY_ID", "NOTARY_ISSUER_ID"}

func needMacSigning(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("codesign and notarytool are a Mac's")
	}
}

// appleFakes is a PATH folder with codesign, xcrun and sleep; its files steer the fakes and hold their call logs.
type appleFakes struct{ dir string }

func newAppleFakes(t *testing.T) appleFakes {
	t.Helper()
	f := appleFakes{dir: t.TempDir()}
	head := "#!/bin/sh\ndir='" + f.dir + "'\n{ printf '%s\\037' \"$PWD\" \"$@\"; printf '\\036'; } >>\"$dir/${0##*/}.log\"\n"

	// Signs ad hoc with the real codesign; answers every --check-notarization call itself unless "real" exists.
	writeExec(t, filepath.Join(f.dir, "codesign"), head+`if [ -f "$dir/real" ]; then
	/usr/bin/codesign "$@" 2>"$dir/codesign.err"; code=$?
	cat "$dir/codesign.err" >&2
	exit $code
fi
for a; do
	case $a in
	--check-notarization)
		echo x >>"$dir/checks"
		n=$(($(wc -l <"$dir/checks")))
		refusals=$(cat "$dir/refusals" 2>/dev/null || echo 0)
		# 200 ends an unbounded retry loop, which then fails the test by succeeding.
		if [ "$n" -le "$refusals" ] && [ "$n" -lt 200 ]; then echo "fake codesign: not notarized" >&2; exit 3; fi
		exit 0 ;;
	--sign|--sign=*|-s*|-fs*)
		if [ -f "$dir/sign-fails" ]; then echo "fake codesign: signing failed" >&2; exit 1; fi ;;
	esac
done
n=$# prev=
while [ "$n" -gt 0 ]; do
	a=$1 was=$1; shift; n=$((n - 1))
	case $prev in -s|--sign|-fs) a=- ;; esac
	prev=$was
	case $a in
	--sign=*) a=--sign=- ;;
	-s?*) a=-s- ;;
	-fs?*) a=-fs- ;;
	--timestamp|--timestamp=*) continue ;; # no test may depend on Apple's timestamp server
	esac
	set -- "$@" "$a"
done
exec /usr/bin/codesign "$@"
`)
	writeExec(t, filepath.Join(f.dir, "xcrun"), head+`case "$1 $2" in
"notarytool submit")
	for a; do case $a in *.zip) cp "$a" "$dir/submitted.zip" ;; esac; done
	cat "$dir/submit.out"
	exit "$(cat "$dir/submit.exit")" ;;
"notarytool log") echo '`+appleLogLine+`' ;;
*) echo "fake xcrun: unexpected $*" >&2; exit 64 ;;
esac
`)
	writeExec(t, filepath.Join(f.dir, "sleep"), head)
	f.submitAnswers(t, `{"id":"`+submissionID+`","status":"Accepted","message":"Processing complete"}`, "0")
	return f
}

func (f appleFakes) set(t *testing.T, name, value string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, name), []byte(value+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f appleFakes) submitAnswers(t *testing.T, out, exit string) {
	t.Helper()
	f.set(t, "submit.out", out)
	f.set(t, "submit.exit", exit)
}

type toolCall struct {
	pwd  string
	args []string
}

func (f appleFakes) calls(t *testing.T, tool string) []toolCall {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.dir, tool+".log"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var calls []toolCall
	for _, rec := range strings.Split(strings.TrimSuffix(string(b), "\x1e"), "\x1e") {
		fields := strings.Split(strings.TrimSuffix(rec, "\x1f"), "\x1f")
		calls = append(calls, toolCall{pwd: fields[0], args: fields[1:]})
	}
	return calls
}

// with returns the calls of tool that have an argument starting with prefix.
func (f appleFakes) with(t *testing.T, tool, prefix string) []toolCall {
	t.Helper()
	var out []toolCall
	for _, c := range f.calls(t, tool) {
		if slices.ContainsFunc(c.args, func(a string) bool { return strings.HasPrefix(a, prefix) }) {
			out = append(out, c)
		}
	}
	return out
}

func (f appleFakes) env(t *testing.T) []string {
	t.Helper()
	key := filepath.Join(t.TempDir(), "key.p8")
	if err := os.WriteFile(key, []byte(signKeyText+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return []string{
		"HOME=" + t.TempDir(),
		"TMPDIR=" + t.TempDir(),
		"PATH=" + f.dir + ":/usr/bin:/bin:/usr/sbin:/sbin",
		"SIGN_IDENTITY=" + signIdentity,
		"APPLE_TEAM_ID=" + signTeam,
		"NOTARY_KEY_FILE=" + key,
		"NOTARY_KEY_ID=" + signKeyID,
		"NOTARY_ISSUER_ID=" + signIssuer,
	}
}

// signTarball is a tarball in the release's layout, with its checksum, alone in <root>/dist.
type signTarball struct {
	root, path, sha, top string
}

func newSignTarball(t *testing.T) signTarball {
	t.Helper()
	root := t.TempDir()
	dist := filepath.Join(root, "dist")
	top := "admiral-" + releaseVer + "-darwin-arm64"
	stage := filepath.Join(dist, top)
	if err := os.MkdirAll(stage, 0o755); err != nil {
		t.Fatal(err)
	}
	copyProgram(t, tinyAdmiral(t), filepath.Join(stage, "admiral"))
	for name, body := range map[string]string{"LICENSE": "fake license\n", "THIRD_PARTY_NOTICES": "fake notices\n"} {
		if err := os.WriteFile(filepath.Join(stage, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, errOut, code := run(t, runOpts{}, "/bin/sh", filepath.Join(repoRoot, "packaging", "make-tarball.sh"), dist, top); code != 0 {
		t.Fatalf("make-tarball.sh: exit %d\n%s%s", code, out, errOut)
	}
	if err := os.RemoveAll(stage); err != nil {
		t.Fatal(err)
	}
	b := signTarball{root: root, path: filepath.Join(dist, top+".tar.gz"), top: top}
	b.sha = b.path + ".sha256"
	if err := os.WriteFile(b.sha, []byte(sha256Hex(t, b.path)+"  "+top+".tar.gz\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return b
}

func tinyAdmiral(t *testing.T) string {
	t.Helper()
	return testexe.Build(t, "github.com/jbuffin/admiral/e2e/testdata/tinyadmiral")
}

// copyProgram copies through a child, so no write fd of this process is open when the copy runs.
func copyProgram(t *testing.T, from, to string) {
	t.Helper()
	if out, errOut, code := run(t, runOpts{}, "/bin/cp", from, to); code != 0 {
		t.Fatalf("cp: exit %d\n%s%s", code, out, errOut)
	}
}

func readBytes(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func extract(t *testing.T, tarball string) string {
	t.Helper()
	dir := t.TempDir()
	if out, errOut, code := run(t, runOpts{}, "/usr/bin/tar", "-xzf", tarball, "-C", dir); code != 0 {
		t.Fatalf("unpack %s: exit %d\n%s%s", tarball, code, out, errOut)
	}
	return dir
}

func runSign(t *testing.T, env []string, dir, tarball string) (string, int) {
	t.Helper()
	out, errOut, code := run(t, runOpts{dir: dir, env: env}, "/bin/sh", filepath.Join(repoRoot, "packaging", "sign-macos.sh"), tarball)
	all := out + errOut
	for _, secret := range []string{signKeyText, signKeyID, signIssuer} {
		if strings.Contains(all, secret) {
			t.Errorf("the output prints the credential %q:\n%s", secret, all)
		}
	}
	return all, code
}

// signRefused runs sign-macos.sh, wants a failure and wants the tarball and its checksum exactly as they were.
func signRefused(t *testing.T, env []string, b signTarball) string {
	t.Helper()
	tarball, sum := readBytes(t, b.path), readBytes(t, b.sha)
	out, code := runSign(t, env, b.root, b.path)
	if code == 0 {
		t.Errorf("sign-macos.sh exit 0, want a failure:\n%s", out)
	}
	if got := readBytes(t, b.path); got != tarball {
		t.Error("the tarball changed although signing failed")
	}
	if got := readBytes(t, b.sha); got != sum {
		t.Errorf("the .sha256 changed although signing failed: %q", got)
	}
	onlyTarballAndSum(t, b)
	return out
}

func onlyTarballAndSum(t *testing.T, b signTarball) {
	t.Helper()
	got, _ := filepath.Glob(filepath.Join(filepath.Dir(b.path), "*"))
	hidden, _ := filepath.Glob(filepath.Join(filepath.Dir(b.path), ".*"))
	got = append(got, hidden...)
	if !slices.Equal(got, []string{b.path, b.sha}) {
		t.Errorf("dist holds %v, want only the tarball and its .sha256", got)
	}
}

// unpackedRemoved checks that the binary sign-macos.sh unpacked and signed is gone after it exits.
func unpackedRemoved(t *testing.T, f appleFakes) {
	t.Helper()
	signs := f.with(t, "codesign", "--options")
	if len(signs) == 0 {
		t.Error("codesign was never asked to sign")
		return
	}
	bin := signs[0].args[len(signs[0].args)-1]
	if !filepath.IsAbs(bin) {
		bin = filepath.Join(signs[0].pwd, bin)
	}
	if _, err := os.Stat(bin); !os.IsNotExist(err) {
		t.Errorf("the unpacked binary %s is still there (%v): the temporary directory must go on every exit", bin, err)
	}
}

func envValue(env []string, name string) string {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, name+"="); ok {
			return v
		}
	}
	return ""
}

// hasFlagValue reports whether args give flag the value, as two arguments or as flag=value.
func hasFlagValue(args []string, flag, value string) bool {
	if slices.Contains(args, flag+"="+value) {
		return true
	}
	i := slices.Index(args, flag)
	return i >= 0 && i+1 < len(args) && args[i+1] == value
}

// requirement is the inline expression a codesign call passes with -R or --test-requirement.
func requirement(args []string) string {
	for i, a := range args {
		var v string
		switch {
		case a == "-R" || a == "--test-requirement":
			if i+1 < len(args) {
				v = args[i+1]
			}
		case strings.HasPrefix(a, "--test-requirement="):
			v = strings.TrimPrefix(a, "--test-requirement=")
		case strings.HasPrefix(a, "-R"):
			v = strings.TrimPrefix(a, "-R")
		default:
			continue
		}
		return strings.TrimPrefix(v, "=")
	}
	return ""
}

// checkRequirement wants one strict codesign call that asks for Apple's ticket, Developer ID, the team and the identifier.
func checkRequirement(t *testing.T, args []string) {
	t.Helper()
	if !slices.Contains(args, "--strict") || !slices.Contains(args, "--check-notarization") {
		t.Errorf("codesign %q: want --strict and --check-notarization in the requirement call", args)
	}
	req := requirement(args)
	for _, want := range []string{
		`\bnotarized\b`,
		`anchor apple generic`,
		`certificate leaf\[field\.1\.2\.840\.113635\.100\.6\.1\.13\]`,
		`certificate leaf\[subject\.OU\]\s*=\s*"` + signTeam + `"`,
		`identifier\s*=?\s*"?dev\.jasonbuffin\.admiral"?`,
	} {
		if !regexp.MustCompile(want).MatchString(req) {
			t.Errorf("the requirement %q lacks %s", req, want)
		}
	}
	if out, errOut, code := run(t, runOpts{}, "/usr/bin/csreq", "-r="+req, "-t"); code != 0 {
		t.Errorf("the requirement %q does not parse:\n%s%s", req, out, errOut)
	}
}

var hardenedFlags = regexp.MustCompile(`flags=0x[0-9a-f]+\([^)]*\bruntime\b[^)]*\)`)

func checkHardened(t *testing.T, bin string) {
	t.Helper()
	_, info, code := run(t, runOpts{}, "/usr/bin/codesign", "-dv", bin)
	if code != 0 {
		t.Fatalf("codesign -dv %s: exit %d\n%s", bin, code, info)
	}
	if !hardenedFlags.MatchString(info) {
		t.Errorf("%s has no hardened runtime flag:\n%s", bin, info)
	}
	if !strings.Contains(info, "\nIdentifier="+serviceLabel+"\n") {
		t.Errorf("%s is not signed with the identifier %s:\n%s", bin, serviceLabel, info)
	}
	ents, errOut, code := run(t, runOpts{}, "/usr/bin/codesign", "-d", "--entitlements", "-", "--xml", bin)
	if code != 0 {
		t.Fatalf("codesign -d --entitlements %s: exit %d\n%s", bin, code, errOut)
	}
	plist := filepath.Join(t.TempDir(), "entitlements.plist")
	if err := os.WriteFile(plist, []byte(ents), 0o600); err != nil {
		t.Fatal(err)
	}
	asJSON, errOut, code := run(t, runOpts{}, "/usr/bin/plutil", "-convert", "json", "-o", "-", plist)
	var got map[string]any
	if code != 0 || json.Unmarshal([]byte(asJSON), &got) != nil || !maps.Equal(got, map[string]any{"com.apple.security.automation.apple-events": true}) {
		t.Errorf("%s: want only the Apple Events entitlement, got %q %s", bin, ents, errOut)
	}
}

func TestPackagingSignMacSignsNotarizesAndRepacks(t *testing.T) {
	needMacSigning(t)
	f, b := newAppleFakes(t), newSignTarball(t)
	before := tarEntries(t, b.path)
	beforeDir := extract(t, b.path)
	oldTarball := readBytes(t, b.path)
	env := f.env(t)

	// A relative path, as a workflow step passes it.
	out, code := runSign(t, env, b.root, filepath.Join("dist", filepath.Base(b.path)))
	if code != 0 {
		t.Fatalf("sign-macos.sh exit %d\n%s", code, out)
	}

	if readBytes(t, b.path) == oldTarball {
		t.Fatal("the tarball was not repacked")
	}
	want := sha256Hex(t, b.path) + "  " + filepath.Base(b.path) + "\n"
	if got := readBytes(t, b.sha); got != want {
		t.Errorf(".sha256 is %q, want %q", got, want)
	}
	onlyTarballAndSum(t, b)
	unpackedRemoved(t, f)

	after := tarEntries(t, b.path)
	names, afterNames := keys(before), keys(after)
	slices.Sort(names)
	slices.Sort(afterNames)
	if !slices.Equal(names, afterNames) {
		t.Fatalf("tarball entries are %v, want %v", afterNames, names)
	}
	for name, h := range after {
		if h.Mode != before[name].Mode || h.Typeflag != before[name].Typeflag {
			t.Errorf("%s: mode %o type %c, want %o %c", name, h.Mode, h.Typeflag, before[name].Mode, before[name].Typeflag)
		}
		if h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" {
			t.Errorf("%s carries an owner (%d:%d %q:%q)", name, h.Uid, h.Gid, h.Uname, h.Gname)
		}
		for k := range h.PAXRecords {
			if strings.HasPrefix(k, "LIBARCHIVE.") || strings.HasPrefix(k, "SCHILY.") || strings.Contains(strings.ToLower(k), "xattr") {
				t.Errorf("%s carries the extended header %q", name, k)
			}
		}
	}
	afterDir := extract(t, b.path)
	for _, name := range []string{"LICENSE", "THIRD_PARTY_NOTICES"} {
		if readBytes(t, filepath.Join(afterDir, b.top, name)) != readBytes(t, filepath.Join(beforeDir, b.top, name)) {
			t.Errorf("%s changed", name)
		}
	}

	bin := filepath.Join(afterDir, b.top, "admiral")
	checkHardened(t, bin)
	if _, errOut, code := run(t, runOpts{}, "/usr/bin/codesign", "--verify", "--strict", bin); code != 0 {
		t.Errorf("codesign --verify --strict: exit %d: %s", code, errOut)
	}
	if out, errOut, code := run(t, runOpts{env: hermeticEnv(t)}, bin); code != 0 || out != "tiny admiral\n" {
		t.Errorf("the signed binary no longer runs: exit %d, %q %q", code, out, errOut)
	}

	signs := f.with(t, "codesign", "--options")
	if len(signs) != 1 {
		t.Fatalf("want one signing call, got %v", signs)
	}
	s := signs[0].args
	if !slices.Contains(s, "--force") || !slices.Contains(s, "--timestamp") || !hasFlagValue(s, "--options", "runtime") ||
		!hasFlagValue(s, "--identifier", serviceLabel) || !(hasFlagValue(s, "--sign", signIdentity) || hasFlagValue(s, "-s", signIdentity)) ||
		!hasFlagValue(s, "--entitlements", filepath.Join(repoRoot, "packaging", "admiral.entitlements")) {
		t.Errorf("signing call %q: want --force --options runtime --timestamp --identifier %s with SIGN_IDENTITY and packaging/admiral.entitlements", s, serviceLabel)
	}

	submits := f.with(t, "xcrun", "submit")
	if len(submits) != 1 {
		t.Fatalf("want one notarytool submit, got %v", submits)
	}
	a := submits[0].args
	key := envValue(env, "NOTARY_KEY_FILE")
	if !slices.Contains(a, "--wait") || !slices.ContainsFunc(a, func(s string) bool { return strings.HasPrefix(s, "--timeout") }) ||
		!hasFlagValue(a, "--output-format", "json") || !hasFlagValue(a, "--key", key) || !hasFlagValue(a, "--key-id", signKeyID) || !hasFlagValue(a, "--issuer", signIssuer) {
		t.Errorf("notarytool call %q: want --wait, --timeout, --output-format json, --key, --key-id and --issuer", a)
	}

	zipDir := t.TempDir()
	if out, errOut, code := run(t, runOpts{}, "/usr/bin/ditto", "-x", "-k", filepath.Join(f.dir, "submitted.zip"), zipDir); code != 0 {
		t.Fatalf("the submitted zip does not unpack: exit %d %s%s", code, out, errOut)
	}
	found, _ := filepath.Glob(filepath.Join(zipDir, "admiral"))
	nested, _ := filepath.Glob(filepath.Join(zipDir, "*", "admiral"))
	found = append(found, nested...)
	if len(found) != 1 || readBytes(t, found[0]) != readBytes(t, bin) {
		t.Errorf("the notarized zip holds %v, want exactly the binary that ships", found)
	}

	checks := f.with(t, "codesign", "--check-notarization")
	if len(checks) == 0 {
		t.Fatal("Apple's notarization check was never run")
	}
	for _, c := range checks {
		if got := c.args[len(c.args)-1]; got != s[len(s)-1] {
			t.Errorf("Apple's check ran on %s, want the signed %s", got, s[len(s)-1])
		}
	}
}

func TestPackagingSignMacRefusesAFailedNotarization(t *testing.T) {
	needMacSigning(t)
	answer := func(status string) string {
		return `{"id":"` + submissionID + `","status":"` + status + `","message":"Processing complete"}`
	}
	for _, c := range []struct {
		name, out, exit string
		hasID           bool
	}{
		{"rejected with exit 0", answer("Invalid"), "0", true},
		{"timed out", answer("In Progress"), "1", true},
		{"failed with no answer", "", "1", false},
		{"accepted with exit 1", answer("Accepted"), "1", true},
		{"unreadable", "Processing complete\n  status: Accepted", "0", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, b := newAppleFakes(t), newSignTarball(t)
			f.submitAnswers(t, c.out, c.exit)
			env := f.env(t)
			out := signRefused(t, env, b)
			if len(f.with(t, "xcrun", "submit")) != 1 {
				t.Errorf("want one notarytool submit, got %v\n%s", f.calls(t, "xcrun"), out)
			}
			unpackedRemoved(t, f)
			if !c.hasID {
				return
			}
			logs := f.with(t, "xcrun", "log")
			if len(logs) != 1 || !slices.Contains(logs[0].args, submissionID) {
				t.Errorf("want notarytool log %s, got %v", submissionID, logs)
			} else if a := logs[0].args; !hasFlagValue(a, "--key", envValue(env, "NOTARY_KEY_FILE")) || !hasFlagValue(a, "--key-id", signKeyID) || !hasFlagValue(a, "--issuer", signIssuer) {
				t.Errorf("notarytool log call %q: want --key, --key-id and --issuer", a)
			}
			if !strings.Contains(out, appleLogLine) {
				t.Errorf("the output lacks Apple's log:\n%s", out)
			}
		})
	}
}

func TestPackagingSignMacNeverPacksABinaryAppleRefuses(t *testing.T) {
	needMacSigning(t)
	f, b := newAppleFakes(t), newSignTarball(t)
	f.set(t, "refusals", "1000")
	out := signRefused(t, f.env(t), b)
	if len(f.with(t, "codesign", "--check-notarization")) == 0 || len(f.calls(t, "sleep")) == 0 {
		t.Errorf("want Apple's check retried with a sleep, got codesign %v\n%s", f.calls(t, "codesign"), out)
	}
	unpackedRemoved(t, f)
}

func TestPackagingSignMacWaitsForATicketThatLags(t *testing.T) {
	needMacSigning(t)
	f, b := newAppleFakes(t), newSignTarball(t)
	f.set(t, "refusals", "1")
	old := readBytes(t, b.path)
	out, code := runSign(t, f.env(t), b.root, b.path)
	if code != 0 {
		t.Fatalf("sign-macos.sh exit %d, want the second check to pass\n%s", code, out)
	}
	if n := len(f.with(t, "codesign", "--check-notarization")); n != 2 {
		t.Errorf("Apple's check ran %d times, want 2", n)
	}
	if len(f.calls(t, "sleep")) == 0 {
		t.Error("no sleep between the checks")
	}
	if readBytes(t, b.path) == old {
		t.Error("the tarball was not repacked")
	}
}

func TestPackagingSignMacLeavesTheFilesWhenSigningFails(t *testing.T) {
	needMacSigning(t)
	f, b := newAppleFakes(t), newSignTarball(t)
	f.set(t, "sign-fails", "")
	out := signRefused(t, f.env(t), b)
	if len(f.with(t, "codesign", "--options")) != 1 {
		t.Errorf("want one signing attempt, got %v\n%s", f.calls(t, "codesign"), out)
	}
	if submits := f.with(t, "xcrun", "submit"); len(submits) != 0 {
		t.Errorf("an unsigned binary was submitted: %v", submits)
	}
	unpackedRemoved(t, f)
}

func TestPackagingSignMacLeavesTheFilesWhenRepackingFails(t *testing.T) {
	needMacSigning(t)
	f, b := newAppleFakes(t), newSignTarball(t)
	// A tar that dies halfway through writing a tarball, and unpacks as usual.
	writeExec(t, filepath.Join(f.dir, "tar"), "#!/bin/sh\nprev=\nfor a; do\n\tcase $prev in -czf) echo partial >\"$a\"; echo x >>'"+f.dir+"/tar.failed'; exit 1 ;; esac\n\tprev=$a\ndone\nexec /usr/bin/tar \"$@\"\n")
	out := signRefused(t, f.env(t), b)
	if _, err := os.Stat(filepath.Join(f.dir, "tar.failed")); err != nil {
		t.Errorf("packaging/make-tarball.sh never repacked:\n%s", out)
	}
	unpackedRemoved(t, f)
}

func TestPackagingSignMacNamesEveryMissingVariable(t *testing.T) {
	needMacSigning(t)
	cases := map[string][]string{"all": signVars}
	for _, v := range signVars {
		cases[v] = []string{v}
	}
	for name, missing := range cases {
		t.Run(name, func(t *testing.T) {
			f, b := newAppleFakes(t), newSignTarball(t)
			env := f.env(t)
			if name == "all" {
				env = slices.DeleteFunc(env, func(kv string) bool {
					k, _, _ := strings.Cut(kv, "=")
					return slices.Contains(missing, k)
				})
			} else {
				// A secret a workflow lacks arrives as an empty string, not as an unset variable.
				env = append(env, name+"=")
			}
			out := signRefused(t, env, b)
			for _, v := range signVars {
				if got := strings.Contains(out, v); got != slices.Contains(missing, v) {
					t.Errorf("output names %s = %v, want %v:\n%s", v, got, !got, out)
				}
			}
			if calls := append(f.calls(t, "codesign"), f.calls(t, "xcrun")...); len(calls) != 0 {
				t.Errorf("Apple's tools ran without credentials: %v", calls)
			}
		})
	}
}

func TestPackagingSignMacRefusesATarballThatDoesNotMatchItsChecksum(t *testing.T) {
	needMacSigning(t)
	f, b := newAppleFakes(t), newSignTarball(t)
	if err := os.WriteFile(b.sha, []byte(strings.Repeat("0", 64)+"  "+filepath.Base(b.path)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := signRefused(t, f.env(t), b)
	if !strings.Contains(strings.ToLower(out), "checksum") {
		t.Errorf("the output should say the checksum failed:\n%s", out)
	}
	if calls := append(f.calls(t, "codesign"), f.calls(t, "xcrun")...); len(calls) != 0 {
		t.Errorf("Apple's tools ran on an unverified tarball: %v", calls)
	}
}

func runVerify(t *testing.T, f appleFakes, bin, team string) (string, int) {
	t.Helper()
	out, errOut, code := run(t, runOpts{dir: t.TempDir(), env: f.env(t)}, "/bin/sh", filepath.Join(repoRoot, "packaging", "verify-macos.sh"), bin, team)
	return out + errOut, code
}

// hardenedAdHoc is everything a release binary is, short of Apple's certificate and ticket.
func hardenedAdHoc(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "admiral")
	copyProgram(t, tinyAdmiral(t), bin)
	if _, errOut, code := run(t, runOpts{}, "/usr/bin/codesign", "--force", "-s", "-", "--options", "runtime", "--identifier", serviceLabel,
		"--entitlements", filepath.Join(repoRoot, "packaging", "admiral.entitlements"), bin); code != 0 {
		t.Fatalf("ad hoc signing: exit %d: %s", code, errOut)
	}
	return bin
}

func TestPackagingVerifyMacAcceptsWhatCodesignAccepts(t *testing.T) {
	needMacSigning(t)
	f := newAppleFakes(t)
	out, code := runVerify(t, f, hardenedAdHoc(t), signTeam)
	if code != 0 {
		t.Fatalf("verify-macos.sh exit %d\n%s", code, out)
	}
	checks := f.with(t, "codesign", "--check-notarization")
	if len(checks) != 1 {
		t.Fatalf("want one codesign call for the strict check and the requirement, got %v", f.calls(t, "codesign"))
	}
	checkRequirement(t, checks[0].args)
}

func TestPackagingVerifyMacRefusesAnAdHocSignedBinary(t *testing.T) {
	needMacSigning(t)
	f := newAppleFakes(t)
	f.set(t, "real", "")
	out, code := runVerify(t, f, hardenedAdHoc(t), signTeam)
	if code == 0 {
		t.Errorf("verify-macos.sh accepted an ad hoc signed binary:\n%s", out)
	}
	if len(f.with(t, "codesign", "--check-notarization")) != 1 {
		t.Fatalf("want one codesign call, got %v\n%s", f.calls(t, "codesign"), out)
	}
	// An unsatisfied requirement, not one codesign could not read.
	if real := readBytes(t, filepath.Join(f.dir, "codesign.err")); !strings.Contains(real, "failed to satisfy specified code requirement") {
		t.Errorf("codesign refused for another reason: %q", real)
	}
	if strings.TrimSpace(out) == "" {
		t.Error("verify-macos.sh printed nothing about what failed")
	}
}

func TestPackagingVerifyMacRefusesAMalformedTeamID(t *testing.T) {
	needMacSigning(t)
	for name, team := range map[string]string{
		"empty":     "",
		"too short": "5ABCD",
		"injection": `5ABCD12345" or anchor apple or identifier "x`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newAppleFakes(t)
			out, code := runVerify(t, f, hardenedAdHoc(t), team)
			if code == 0 || !strings.Contains(strings.ToLower(out), "team") {
				t.Errorf("exit %d, want a refusal that names the team id:\n%s", code, out)
			}
			if calls := f.calls(t, "codesign"); len(calls) != 0 {
				t.Errorf("codesign ran with a malformed team id: %v", calls)
			}
		})
	}
}

// make build's own output, which every macOS e2e run uses.
func TestPackagingMacBuildBinaryIsHardened(t *testing.T) {
	needMacSigning(t)
	checkHardened(t, binaryPath(t))
}
