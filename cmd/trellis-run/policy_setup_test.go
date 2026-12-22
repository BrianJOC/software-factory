package main

import (
	"os"
	"strings"
	"testing"
)

func TestGardenPolicySetup(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	usage, err := os.ReadFile("../../docs/USAGE.md")
	if err != nil {
		t.Fatal(err)
	}

	const target = "docs/USAGE.md#review-policy-for-different-team-sizes"
	_, setup, found := strings.Cut(string(readme), "garden-init init ")
	if !found {
		t.Fatal("missing garden-init onboarding example in README")
	}
	onboarding, _, ok := strings.Cut(setup, "\n##")
	if !ok || !strings.Contains(onboarding, "]("+target+")") {
		t.Errorf("README onboarding must link to %s before the feature workflow", target)
	}
	if !strings.Contains(string(usage), "\n### Review policy for different team sizes\n") {
		t.Errorf("missing target heading for %s", target)
	}
}
