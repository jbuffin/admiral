// The repository's default merge method and the methods it allows, as GitHub answers them.
package github

import (
	"context"
	"slices"
	"testing"
)

func TestDefaultMergeMethodReadsTheDefaultAndAllowedMethodsInOrder(t *testing.T) {
	f := newFake(t)
	f.write(t, "token", "fake-token-work-2\n")
	f.write(t, "default_merge_method", "MERGE\n")
	f.write(t, "allowed_merge_methods", "rebase\nmerge\n")
	cl := NewClient("github.com", "", nil, f.env)

	def, allowed, err := cl.DefaultMergeMethod(context.Background(), "acme/widgets")
	if err != nil {
		t.Fatal(err)
	}
	if def != "merge" {
		t.Errorf("default = %q, want merge", def)
	}
	if want := []string{"merge", "rebase"}; !slices.Equal(allowed, want) {
		t.Errorf("allowed = %v, want %v in the fixed order merge, squash, rebase", allowed, want)
	}
}

func TestDefaultMergeMethodReadsAllThreeAllowedWhenTheRepoSaysNothingOfThem(t *testing.T) {
	f := newFake(t)
	f.write(t, "token", "fake-token-work-2\n")
	f.write(t, "default_merge_method", "SQUASH\n")
	cl := NewClient("github.com", "", nil, f.env)

	def, allowed, err := cl.DefaultMergeMethod(context.Background(), "acme/widgets")
	if err != nil {
		t.Fatal(err)
	}
	if def != "squash" {
		t.Errorf("default = %q, want squash", def)
	}
	if want := []string{"merge", "squash", "rebase"}; !slices.Equal(allowed, want) {
		t.Errorf("allowed = %v, want %v", allowed, want)
	}
}

func TestDefaultMergeMethodFailsWithGhsMessage(t *testing.T) {
	f := newFake(t)
	f.write(t, "token", "fake-token-work-2\n")
	f.write(t, "default_merge_method.fail", "gh: Could not resolve to a Repository\n")
	cl := NewClient("github.com", "", nil, f.env)

	if _, _, err := cl.DefaultMergeMethod(context.Background(), "acme/widgets"); err == nil {
		t.Fatal("DefaultMergeMethod = nil error, want gh's failure")
	}
}
