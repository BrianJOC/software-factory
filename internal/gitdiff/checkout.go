package gitdiff

import (
	"bytes"
	"fmt"
	"os/exec"
)

// CleanHead returns a committed revision only for a full, clean checkout.
// The coordinator can have untracked run records when its garden lacks ignore rules.
func CleanHead(repo string, allowRunRecords bool) (string, error) {
	head := ResolveCommitSHA(repo, "HEAD^{commit}")
	if head == "" {
		return "", fmt.Errorf("missing checkout head")
	}
	git := func(args ...string) ([]byte, error) {
		cmd := exec.Command("git", append([]string{"-C", repo, "--no-optional-locks", "-c", "core.fsmonitor=false"}, args...)...)
		return cmd.Output()
	}
	// Status alone can silently omit tracked changes. In ls-files -v, a normal
	// cached entry is H, skip-worktree is S and assume-unchanged lowers the tag.
	files, err := git("ls-files", "-v", "-z", "--full-name", "--", ":/")
	if err != nil {
		return "", fmt.Errorf("cannot inspect checkout index: %w", err)
	}
	for len(files) > 0 {
		entry, rest, ok := bytes.Cut(files, []byte{0})
		if !ok || !bytes.HasPrefix(entry, []byte("H ")) {
			return "", fmt.Errorf("checkout needs a full index without hidden entries")
		}
		files = rest
	}
	status, err := git("status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return "", fmt.Errorf("cannot inspect checkout status: %w", err)
	}
	for len(status) > 0 {
		entry, rest, ok := bytes.Cut(status, []byte{0})
		if !ok || !allowRunRecords || !bytes.HasPrefix(entry, []byte("?? .trellis/runs/")) {
			return "", fmt.Errorf("checkout must remain clean")
		}
		status = rest
	}
	if ResolveCommitSHA(repo, "HEAD^{commit}") != head {
		return "", fmt.Errorf("checkout head changed during verification")
	}
	return head, nil
}
