package main

import (
	"errors"
	"slices"
	"testing"
)

func TestRemovingAStationRunsEveryCleanupAndStopsAtAFailure(t *testing.T) {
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
	clean := stationCleanup(step("prs"), step("ships"), step("inbox"))
	if err := clean("b"); err != nil || !slices.Equal(ran, []string{"prs b", "ships b", "inbox b"}) {
		t.Errorf("ran %q, err %v", ran, err)
	}
	ran, fail = nil, "prs"
	if err := clean("b"); err == nil || !slices.Equal(ran, []string{"prs b"}) {
		t.Errorf("with the first failing, ran %q, err %v, want it alone and an error", ran, err)
	}
}
