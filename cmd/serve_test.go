package cmd

import (
	"slices"
	"testing"
)

// TestWithoutDetach checks that a detached server runs without --detach, however it's spelled.
func TestWithoutDetach(t *testing.T) {
	args := []string{"serve", "s3", "--detach", "--bucket", "b", "--detach=true", "--log", "l"}
	want := []string{"serve", "s3", "--bucket", "b", "--log", "l"}

	if got := withoutDetach(args); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}
