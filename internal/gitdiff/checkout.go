package gitdiff

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// CleanHead returns a committed revision only for a clean checkout. A nil
// allowUntracked requires every non-ignored file to be tracked. Paths passed
// to the callback are slash-separated and relative to the repository root.
func CleanHead(repo string, allowUntracked func(string) bool) (string, error) {
	head := ResolveCommitSHA(repo, "HEAD^{commit}")
	if head == "" {
		return "", fmt.Errorf("missing checkout head")
	}
	git := func(args ...string) ([]byte, error) {
		cmd := exec.Command("git", append([]string{"--no-optional-locks", "-c", "core.fsmonitor=false"}, args...)...)
		cmd.Dir = repo
		return cmd.Output()
	}
	// Check each index separately. Recursive ls-files would omit the flags
	// on the gitlinks themselves when it expands a submodule.
	files, err := git("ls-files", "--stage", "-v", "-z", "--full-name", "--", ":/")
	if err != nil {
		return "", fmt.Errorf("cannot inspect checkout index: %w", err)
	}
	for len(files) > 0 {
		entry, rest, ok := bytes.Cut(files, []byte{0})
		// H means a normal cached entry. S means skip-worktree, and
		// assume-unchanged lowers the tag.
		if !ok || !bytes.HasPrefix(entry, []byte("H ")) {
			return "", fmt.Errorf("checkout needs a full index without hidden entries")
		}
		if link, found := bytes.CutPrefix(entry, []byte("H 160000 ")); found {
			hash, path, valid := bytes.Cut(link, []byte(" 0\t"))
			if !valid || !filepath.IsLocal(string(path)) {
				return "", fmt.Errorf("invalid checkout gitlink")
			}
			if err := checkSubmodule(repo, string(path), string(hash)); err != nil {
				return "", err
			}
		}
		files = rest
	}
	status, err := git("status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return "", fmt.Errorf("cannot inspect checkout status: %w", err)
	}
	for len(status) > 0 {
		entry, rest, ok := bytes.Cut(status, []byte{0})
		path, untracked := bytes.CutPrefix(entry, []byte("?? "))
		if !ok || !untracked || allowUntracked == nil || !allowUntracked(string(path)) {
			return "", fmt.Errorf("checkout must remain clean")
		}
		status = rest
	}
	if ResolveCommitSHA(repo, "HEAD^{commit}") != head {
		return "", fmt.Errorf("checkout head changed during verification")
	}
	return head, nil
}

// A submodule with no checkout has no local inputs to verify. Never let Git
// fall back to the parent repository when inspecting an empty directory.
func checkSubmodule(repo, path, expected string) error {
	// A replaced directory must not redirect a recursive check back into its
	// parent or outside the checkout.
	root, err := filepath.EvalSymlinks(repo)
	if err != nil {
		return err
	}
	dir := filepath.Join(root, path)
	resolved, err := filepath.EvalSymlinks(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || resolved != dir {
		return fmt.Errorf("invalid submodule directory %s", dir)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git")); os.IsNotExist(err) {
		entries, err := os.ReadDir(dir)
		if os.IsNotExist(err) || (err == nil && len(entries) == 0) {
			return nil
		}
		return fmt.Errorf("unverified files in submodule %s", dir)
	} else if err != nil {
		return fmt.Errorf("cannot inspect submodule %s: %w", dir, err)
	}
	head, err := CleanHead(dir, nil)
	if err != nil {
		return fmt.Errorf("submodule %s: %w", dir, err)
	}
	if head != expected {
		return fmt.Errorf("submodule %s differs from its recorded commit", dir)
	}
	return nil
}
