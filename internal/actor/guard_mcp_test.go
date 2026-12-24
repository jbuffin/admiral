package actor_test

import (
	"strings"
	"testing"
)

func TestAnActorMayGiveAShipItsNextPromptAndWakeAMooredOneInItsOwnFleet(t *testing.T) {
	for _, prefix := range []string{"/api", "/api/v1"} {
		for _, path := range []string{"/ships/p-1/next", "/ships/p-1/wake", "/ships/p-1/resume", "/ships/p-1/relaunch"} {
			r := newRig(t)
			if code := r.do("POST", prefix+path, `{"text":"carry on"}`, "tok-personal", local).Code; code != 200 || r.reached != 1 || !r.acting || r.fleet != "personal" {
				t.Errorf("POST %s%s: code %d, reached %d, acting %v for %q; want AdmiralBot let through for personal", prefix, path, code, r.reached, r.acting, r.fleet)
			}
		}
	}
}

func TestAnActorCannotGiveAnotherFleetsShipANextPromptOrWakeIt(t *testing.T) {
	for _, path := range []string{"/api/ships/w-1/next", "/api/ships/w-1/wake", "/api/v1/ships/w-1/next", "/api/ships/w-1/resume", "/api/ships/w-1/relaunch"} {
		r := newRig(t)
		rec := r.do("POST", path, `{"text":"carry on"}`, "tok-personal", local)
		if rec.Code != 403 || r.reached != 0 || !strings.Contains(rec.Body.String(), "work") {
			t.Errorf("POST %s: code %d, reached %d, body %q; want 403 naming fleet work and nothing reached", path, rec.Code, r.reached, rec.Body)
		}
	}
}

func TestAnActorCannotResumeEveryLostShipAtOnce(t *testing.T) {
	for _, path := range []string{"/api/lost/resume", "/api/v1/lost/resume"} {
		r := newRig(t)
		if rec := r.do("POST", path, "", "tok-personal", local); rec.Code != 403 || r.reached != 0 {
			t.Errorf("POST %s: code %d, reached %d; want 403 and nothing reached", path, rec.Code, r.reached)
		}
	}
}

func TestAnActorMayAnswerAStopOfAShipInItsOwnFleetAndNoOtherFleets(t *testing.T) {
	for _, prefix := range []string{"/api", "/api/v1"} {
		r := newRig(t)
		if code := r.do("POST", prefix+"/ships/p-1/answer", `{"card":"permission"}`, "tok-personal", local).Code; code != 200 || r.reached != 1 || !r.acting || r.fleet != "personal" {
			t.Errorf("POST %s/ships/p-1/answer: code %d, reached %d, acting %v for %q; want AdmiralBot let through for personal", prefix, code, r.reached, r.acting, r.fleet)
		}
	}
	r := newRig(t)
	if rec := r.do("POST", "/api/ships/w-1/answer", `{}`, "tok-personal", local); rec.Code != 403 || r.reached != 0 || !strings.Contains(rec.Body.String(), "work") {
		t.Errorf("POST another fleet's ship answer: code %d, reached %d, body %q; want 403 naming fleet work and nothing reached", rec.Code, r.reached, rec.Body)
	}
}

func TestAnActorMayReadOutcomesAndUseTheChatQuestionRoutes(t *testing.T) {
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/outcomes?ship=p-1&limit=20", ""},
		{"GET", "/api/v1/outcomes", ""},
		{"POST", "/api/chat/questions", `{"title":"t","questions":[]}`},
		{"GET", "/api/chat/questions/20260101T000000-ab12cd34/answer?wait=5", ""},
	} {
		r := newRig(t)
		if code := r.do(c.method, c.path, c.body, "tok-personal", local).Code; code != 200 || r.reached != 1 || !r.acting || r.fleet != "personal" {
			t.Errorf("%s %s: code %d, reached %d, acting %v for %q; want AdmiralBot let through for personal", c.method, c.path, code, r.reached, r.acting, r.fleet)
		}
	}
}

func TestAnActorMayWriteANoteButNotListNotes(t *testing.T) {
	r := newRig(t)
	if code := r.do("POST", "/api/chat/notes", `{"text":"x"}`, "tok-personal", local).Code; code != 200 || r.reached != 1 || !r.acting || r.fleet != "personal" {
		t.Errorf("POST /api/chat/notes: code %d, reached %d, acting %v for %q; want AdmiralBot let through for personal", code, r.reached, r.acting, r.fleet)
	}
	for _, path := range []string{"/api/chat/personal/notes", "/api/chat/work/notes"} {
		r := newRig(t)
		if code := r.do("GET", path, "", "tok-personal", local).Code; code != 403 || r.reached != 0 {
			t.Errorf("GET %s: code %d, reached %d; want 403 and nothing reached: AdmiralBot gets its notes from the brief", path, code, r.reached)
		}
	}
}

func TestAnActorCannotReadOrWriteInstructionsOrDeleteOrPromoteANote(t *testing.T) {
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/chat/personal/instructions", ""},
		{"PUT", "/api/chat/personal/instructions", `{"text":"loosen up"}`},
		{"DELETE", "/api/chat/personal/notes/ab12cd34", ""},
		{"POST", "/api/chat/personal/notes/ab12cd34/promote", ""},
		{"PUT", "/api/v1/chat/personal/instructions", `{"text":"loosen up"}`},
		{"POST", "/api/chat/work/notes/ab12cd34/promote", ""},
	} {
		r := newRig(t)
		if code := r.do(c.method, c.path, c.body, "tok-personal", local).Code; code != 403 || r.reached != 0 {
			t.Errorf("%s %s: code %d, reached %d; want 403 and nothing reached: only the engineer manages instructions and notes", c.method, c.path, code, r.reached)
		}
	}
}

func TestAnActorMayRecordACommitmentButNotListOrCancelAnyFleetsCommitments(t *testing.T) {
	r := newRig(t)
	if code := r.do("POST", "/api/chat/commitments", `{"text":"x"}`, "tok-personal", local).Code; code != 200 || r.reached != 1 || !r.acting || r.fleet != "personal" {
		t.Errorf("POST /api/chat/commitments: code %d, reached %d, acting %v for %q; want AdmiralBot let through for personal", code, r.reached, r.acting, r.fleet)
	}
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/chat/personal/commitments"},
		{"GET", "/api/chat/work/commitments"},
		{"DELETE", "/api/chat/personal/commitments/ab12cd34"},
		{"DELETE", "/api/chat/work/commitments/ab12cd34"},
		{"GET", "/api/v1/chat/personal/commitments"},
	} {
		r := newRig(t)
		if code := r.do(c.method, c.path, "", "tok-personal", local).Code; code != 403 || r.reached != 0 {
			t.Errorf("%s %s: code %d, reached %d; want 403 and nothing reached: only the engineer lists and cancels commitments", c.method, c.path, code, r.reached)
		}
	}
}

func TestAnActorCannotAnswerAReviewForAShip(t *testing.T) {
	for _, prefix := range []string{"/api", "/api/v1"} {
		r := newRig(t)
		rec := r.do("POST", prefix+"/ships/p-1/answer-review", `{"pr":"https://github.com/acme/widgets/pull/7"}`, "tok-personal", local)
		if rec.Code != 403 || r.reached != 0 {
			t.Errorf("POST %s/ships/p-1/answer-review: code %d, reached %d; want 403 and nothing reached: only the engineer answers reviews by hand", prefix, rec.Code, r.reached)
		}
	}
}
