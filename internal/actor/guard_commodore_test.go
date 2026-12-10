// AdmiralBot reads and fixes Commodore on its own fleet only.
package actor_test

import (
	"strings"
	"testing"
)

func TestAnActorReadsAndFixesCommodoreOnItsOwnFleetOnly(t *testing.T) {
	for _, prefix := range []string{"/api", "/api/v1"} {
		for _, c := range []struct{ method, path, body string }{
			{"GET", "/commodore", ""},
			{"POST", "/commodore/fix", `{"harness":"codex"}`},
		} {
			r := newRig(t)
			own := prefix + "/fleets/personal" + c.path
			if rec := r.do(c.method, own, c.body, "tok-personal", local); rec.Code != 200 || r.reached != 1 || !r.acting {
				t.Errorf("%s %s: code %d %s, reached %d; want AdmiralBot let through as the actor", c.method, own, rec.Code, rec.Body, r.reached)
			}
			other := prefix + "/fleets/work" + c.path
			rec := r.do(c.method, other, c.body, "tok-personal", local)
			if rec.Code != 403 || r.reached != 0 || !strings.Contains(rec.Body.String(), "is not fleet") {
				t.Errorf("%s %s: code %d %s, reached %d; want the fleet fence's 403", c.method, other, rec.Code, rec.Body, r.reached)
			}
		}
	}
}
