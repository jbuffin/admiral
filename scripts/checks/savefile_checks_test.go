// The two rules that keep saves and reads of saved files on internal/savefile.
package checks_test

import (
	"strings"
	"testing"
)

// replacedFileReaders are the files that read something Admiral replaces.
var replacedFileReaders = []string{
	"internal/allowrules/store.go",
	"internal/attention/attention.go",
	"internal/auth/devices.go",
	"internal/auth/spread.go",
	"internal/auth/stations.go",
	"internal/auth/stations_home.go",
	"internal/auth/stations_links.go",
	"internal/auth/stations_recents.go",
	"internal/campaigns/follow/store.go",
	"internal/capabilities/store.go",
	"internal/chat/needcard.go",
	"internal/chat/shipcard.go",
	"internal/chat/turns.go",
	"internal/cli/configcmd.go",
	"internal/cli/hookperm.go",
	"internal/cli/mcp.go",
	"internal/cli/statusline.go",
	"internal/commodore/commodore.go",
	"internal/commodore/marketplace.go",
	"internal/config/manager.go",
	"internal/config/migrate.go",
	"internal/config/write.go",
	"internal/crew/adhoc.go",
	"internal/crew/pin.go",
	"internal/findings/findings.go",
	"internal/harnessmodels/store.go",
	"internal/inbox/event_proposal.go",
	"internal/inbox/risk_held.go",
	"internal/launcher/allowrules.go",
	"internal/launchorders/skilluses.go",
	"internal/moor/record.go",
	"internal/moor/rounds.go",
	"internal/moor/wakestate.go",
	"internal/relay/store.go",
	"internal/riskaccept/riskaccept.go",
	"internal/routines/hold.go",
	"internal/routines/routines.go",
	"internal/routines/standingorders.go",
	"internal/ships/readyseen.go",
	"internal/skillindex/plugins.go",
	"internal/skillindex/skillindex.go",
	"internal/probes/restricted.go",
	"internal/crew/notes.go",
	"internal/crew/shared.go",
	"internal/crewapi/files.go",
	"internal/state/state.go",
	"internal/station/setname.go",
	"internal/station/station.go",
}

func replacedFileReads() map[string]string {
	files := map[string]string{}
	for _, path := range replacedFileReaders {
		files[path] = "package x\n\nfunc f() {\n\t_, _ = os.ReadFile(p)\n\t_, _ = os.Open(p)\n}\n"
	}
	return files
}

func init() {
	checkCases = append(checkCases, check{
		name: "replaced-file-read",
		hint: "read a file Admiral replaces with savefile.ReadFile or savefile.Open, which let Windows replace it while it is open",
		bad:  map[string]string{"internal/state/state.go": "package state\n\nfunc f() { _, _ = os.ReadFile(p) }\n"},
		want: "internal/state/state.go:3:",
		clean: map[string]string{
			"internal/state/state.go": strings.Join([]string{
				"package state",
				"func f() {",
				"\t_, _ = savefile.ReadFile(p)",
				"\t_, _ = savefile.Open(p)",
				"\t_, _ = root.ReadFile(p)", // os.Root shares delete already
				"\t_, _ = root.Open(p)",
				"\t_, _ = os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)",
				"}",
				"",
			}, "\n"),
			"internal/state/state_test.go":     "package state\n\nfunc f() { _, _ = os.ReadFile(p) }\n",
			"internal/chat/service.go":         "package chat\n\nfunc f() { _, _ = os.ReadFile(p) }\n", // only a harness writes these
			"internal/launcher/codexconfig.go": "package launcher\n\nfunc f() { _, _ = os.ReadFile(p) }\n",
			"internal/editors/editors.go":      "package editors\n\nfunc f() { _, _ = os.Open(p) }\n",
		},
	}, check{
		name: "direct-rename",
		hint: "save with savefile.Write or savefile.Rename, which can replace an open file on Windows",
		bad: map[string]string{
			"internal/a/a.go": "package a\n\nfunc f() error {\n\treturn os.Rename(tmp, path)\n}\n",
			"internal/b/b.go": "package b\n\nfunc f() error {\n\treturn dir.Rename(tmp, name)\n}\n",
		},
		want: "internal/a/a.go:4:",
		clean: map[string]string{
			"internal/a/a.go": strings.Join([]string{
				"package a",
				"func f() {",
				"\t_ = savefile.Rename(tmp, path, nil)",
				"\t_ = savefile.RenameIn(root, tmp, name, nil)",
				"\t_ = os.Rename(path, path+\".bad\")", // moving a corrupt file aside
				"}",
				"",
			}, "\n"),
			"internal/a/a_test.go":        "package a\n\nfunc f() { _ = os.Rename(a, b) }\n",
			"internal/savefile/x.go":      "package savefile\n\nfunc f() { _ = root.Rename(a, b) }\n",
			"internal/crewapi/members.go": "package crewapi\n\nfunc f() { _ = os.Rename(from, to) }\n", // moves a directory
			"internal/chatlog/log.go":     "package chatlog\n\nfunc f() { _ = dir.Rename(current, to) }\n",
		},
	})
}

func TestReplacedFileReadNamesEveryReader(t *testing.T) {
	res := run(t, fixtureRepo(t, replacedFileReads()), "scripts/checks/replaced-file-read.sh")
	if res.code != 1 {
		t.Fatalf("exit %d, want 1\nstderr: %s", res.code, res.stderr)
	}
	for _, path := range replacedFileReaders {
		for _, hit := range []string{path + ":4:", path + ":5:"} {
			if !strings.Contains(res.stderr, hit) {
				t.Errorf("stderr lacks %q", hit)
			}
		}
	}
}

func TestDirectRenameNamesARootedRenameToo(t *testing.T) {
	res := run(t, fixtureRepo(t, map[string]string{
		"internal/b/b.go": "package b\n\nfunc f() error {\n\treturn dir.Rename(tmp, name)\n}\n",
	}), "scripts/checks/direct-rename.sh")
	if res.code != 1 || !strings.Contains(res.stderr, "internal/b/b.go:4:") {
		t.Fatalf("exit %d, want 1 naming internal/b/b.go:4\nstderr: %s", res.code, res.stderr)
	}
}

// The tree itself holds every save and reader to savefile.
func TestSaveChecksPassOnTheTree(t *testing.T) {
	for _, name := range []string{"replaced-file-read", "direct-rename"} {
		res := run(t, repoRoot(t), "scripts/checks/"+name+".sh")
		if res.code != 0 || res.stdout != "" || res.stderr != "" {
			t.Errorf("%s: exit %d, want 0 and no output\nstderr: %s", name, res.code, res.stderr)
		}
	}
}
