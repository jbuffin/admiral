// Tests that one ref parser tells a crew member, a mission and a source apart.
package crewapi_test

import (
	"testing"

	"github.com/jbuffin/admiral/internal/crewapi"
)

func TestParseImportRefTellsTheKinds(t *testing.T) {
	t.Parallel()
	member := func(repo, name, ref string) *crewapi.ImportRef {
		return &crewapi.ImportRef{Owner: "o", Repo: repo, Name: name, Ref: ref}
	}
	mission := func(repo, name, ref string) *crewapi.ImportRef {
		return &crewapi.ImportRef{Owner: "o", Repo: repo, Name: name, Ref: ref, Mission: true}
	}
	source := &crewapi.ImportRef{Owner: "o", Repo: "r", Source: true}
	const blob, tree = "https://github.com/o/r/blob/", "https://github.com/o/r/tree/"
	for _, c := range []struct {
		in   string
		want *crewapi.ImportRef // nil for a refusal
	}{
		{"o/missions/x", member("missions", "x", "")},
		{"o/r/missions", member("r", "missions", "")},
		{"o/r/missions@v1", member("r", "missions", "v1")},
		{"o/r/missions/x", mission("r", "x", "")},
		{"o/r/missions/x.md", mission("r", "x", "")},
		{"o/r/missions/x@v1", mission("r", "x", "v1")},
		{"o/r/missions/x.md@feature/y", mission("r", "x", "feature/y")},
		{"o/missions/missions/x", mission("missions", "x", "")},
		{"o/r/missions/missions", mission("r", "missions", "")},
		{"o/r/crew/x", nil},
		{blob + "main/missions/x.md", mission("r", "x", "main")},
		{blob + "main/crew/missions.md", member("r", "missions", "main")},
		{blob + "main/missions/crew.md", mission("r", "crew", "main")},
		{blob + "feature/missions/crew/x.md", member("r", "x", "feature/missions")},
		{blob + "feature/crew/missions/x.md", mission("r", "x", "feature/crew")},
		{blob + "missions/missions/x.md", mission("r", "x", "missions")},
		{blob + "missions/x.md", nil},
		{tree + "main/crew", source},
		{tree + "main/missions", source},
		{tree + "feature/missions", source},
		{tree + "missions", nil},
		{tree + "../missions", nil},
	} {
		got, err := crewapi.ParseImportRef(c.in)
		switch {
		case c.want == nil && err == nil:
			t.Errorf("ParseImportRef(%q) = %+v, want an error", c.in, got)
		case c.want != nil && (err != nil || got != *c.want):
			t.Errorf("ParseImportRef(%q) = %+v, %v; want %+v", c.in, got, err, *c.want)
		}
	}
}
