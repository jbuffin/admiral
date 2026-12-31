package main

import (
	"errors"
	"slices"
	"testing"
)

func TestStationGroupRemovalKeepsPullRequestsBeforeTheDropAndRunsEveryCleanupAfter(t *testing.T) {
	var ran []string
	fail := ""
	step := func(name string) func(string) error {
		return func(id string) error {
			ran = append(ran, name+" "+id)
			if name == fail {
				return errors.New("cannot write")
			}
			return nil
		}
	}
	before, after := stationCleanup(step("prs"), step("ships"), step("inbox"))
	if err := before("b"); err != nil || !slices.Equal(ran, []string{"prs b"}) {
		t.Errorf("before the drop ran %q, err %v, want the pull requests alone", ran, err)
	}
	ran, fail = nil, "ships"
	if err := after("b"); err == nil || !slices.Equal(ran, []string{"ships b", "inbox b"}) {
		t.Errorf("after the drop with the ships failing, ran %q, err %v, want both and an error", ran, err)
	}
}
