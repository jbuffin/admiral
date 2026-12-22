// What the home's privacy check does with each answer the system can give, on every platform.
package home

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

const theHome = "/srv/admiral/home"

// folder is a home as the system would report it; keeps is whether what set writes is still there afterwards.
type folder struct {
	foreign, private, keeps bool
	readErr, setErr         error
	sets                    []string
}

func (f *folder) guard() guard {
	return guard{
		owned:   func(string) bool { return !f.foreign },
		private: func(string) (bool, error) { return f.private, f.readErr },
		set: func(dir string) error {
			f.sets = append(f.sets, dir)
			if f.setErr == nil && f.keeps {
				f.private = true
			}
			return f.setErr
		},
	}
}

func refusal(t *testing.T, f *folder, says ...string) {
	t.Helper()
	err := keepPrivate(theHome, f.guard())
	if err == nil {
		t.Fatal("the home is accepted")
	}
	for _, s := range append([]string{theHome}, says...) {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("the refusal %q does not say %q", err, s)
		}
	}
}

func TestAHomeThatIsAlreadyPrivateIsNotSetAgain(t *testing.T) {
	f := &folder{private: true, keeps: true}
	if err := keepPrivate(theHome, f.guard()); err != nil {
		t.Fatal(err)
	}
	if len(f.sets) != 0 {
		t.Errorf("set %v on a home that was already private", f.sets)
	}
}

func TestAHomeThatIsNotPrivateIsMadeSo(t *testing.T) {
	f := &folder{keeps: true}
	if err := keepPrivate(theHome, f.guard()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.sets, []string{theHome}) {
		t.Errorf("set %v, want the home once", f.sets)
	}
}

func TestAHomeThatCannotBeSetIsRefusedWithTheReason(t *testing.T) {
	refusal(t, &folder{setErr: errors.New("access is denied")}, "access is denied")
}

func TestAHomeOnADriveThatDoesNotKeepTheListIsRefused(t *testing.T) {
	refusal(t, &folder{}, "drive", "keep")
}

func TestAHomeWhoseListCannotBeReadIsRefusedWithTheReason(t *testing.T) {
	refusal(t, &folder{readErr: errors.New("incorrect function")}, "incorrect function")
}

func TestAHomeOwnedBySomeoneElseIsRefusedAndLeftAlone(t *testing.T) {
	f := &folder{foreign: true, keeps: true}
	refusal(t, f, "owned")
	if len(f.sets) != 0 {
		t.Errorf("set %v on someone else's folder", f.sets)
	}
}
