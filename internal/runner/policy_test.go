package runner

import "testing"

func TestSingleReviewerStablePeer(t *testing.T) {
	rule := reviewPolicy{mode: "single_reviewer"}
	approved := map[string]bool{"zoe": true, "bob": true, "alice2": true, "alice": true}
	for i := range 128 {
		got, err := rule.evaluate(&PhaseState{}, githubPullRequest{}, approved)
		if err != nil || got != "peer=alice" {
			t.Fatalf("evaluation %d: want peer=alice, got %q, %v", i, got, err)
		}
	}
}
