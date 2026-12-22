package gitdiff

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// Checkout identifies the verified revision and the physical worktree that
// supplied it. The digest keeps machine-specific paths out of the receipt.
type Checkout struct {
	Head     string
	Identity string
}

// CleanCheckout returns a committed revision only for a clean checkout. A nil
// allowUntracked requires every non-ignored file to be tracked. Paths passed
// to the callback are slash-separated and relative to the repository root.
func CleanCheckout(repo string, allowUntracked func(string) bool) (Checkout, error) {
	// The checkout must select its own repository and index. These variables
	// can redirect Git even when the working directory is explicit.
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_NAMESPACE"} {
		if _, set := os.LookupEnv(name); set {
			return Checkout{}, fmt.Errorf("cannot verify checkout with %s set", name)
		}
	}
	git := func(args ...string) ([]byte, error) {
		cmd := exec.Command("git", append([]string{"--no-optional-locks", "-c", "core.fsmonitor=false"}, args...)...)
		cmd.Dir = repo
		return cmd.Output()
	}
	// Git searches parent directories if a checkout loses its .git marker.
	// An empty prefix means this directory is the physical worktree root.
	revision := func() (Checkout, error) {
		out, err := git("rev-parse", "--show-prefix", "--show-toplevel", "--absolute-git-dir", "--verify", "HEAD^{commit}")
		parts := bytes.Split(bytes.TrimSuffix(out, []byte{'\n'}), []byte{'\n'})
		// Paths can themselves contain newlines. Read ambiguous fields separately.
		if err == nil && len(parts) > 4 {
			parts = nil
			for _, arg := range []string{"--show-prefix", "--show-toplevel", "--absolute-git-dir", "HEAD^{commit}"} {
				line, e := git("rev-parse", arg)
				if e != nil {
					return Checkout{}, e
				}
				parts = append(parts, bytes.TrimSuffix(line, []byte{'\n'}))
			}
		}
		if err != nil || len(parts) != 4 || len(parts[0]) != 0 || len(parts[1]) == 0 || len(parts[2]) == 0 || len(parts[3]) == 0 {
			return Checkout{}, fmt.Errorf("expected a committed checkout at the assigned root")
		}
		id, err := checkoutIdentity(string(parts[1]), string(parts[2]))
		if err != nil {
			return Checkout{}, err
		}
		return Checkout{Head: string(parts[3]), Identity: id}, nil
	}
	checked, err := revision()
	if err != nil {
		return Checkout{}, err
	}
	// Check each index separately. Recursive ls-files would omit the flags
	// on the gitlinks themselves when it expands a submodule.
	files, err := git("ls-files", "--stage", "-v", "-z", "--full-name")
	if err != nil {
		return Checkout{}, fmt.Errorf("cannot inspect checkout index: %w", err)
	}
	tree := sha256.New()
	fmt.Fprintln(tree, checked.Identity)
	for len(files) > 0 {
		entry, rest, ok := bytes.Cut(files, []byte{0})
		// H means a normal cached entry. S means skip-worktree, and
		// assume-unchanged lowers the tag.
		if !ok || !bytes.HasPrefix(entry, []byte("H ")) {
			return Checkout{}, fmt.Errorf("checkout needs a full index without hidden entries")
		}
		if link, found := bytes.CutPrefix(entry, []byte("H 160000 ")); found {
			hash, path, valid := bytes.Cut(link, []byte(" 0\t"))
			if !valid || !filepath.IsLocal(string(path)) {
				return Checkout{}, fmt.Errorf("invalid checkout gitlink")
			}
			sub, err := checkSubmodule(repo, string(path), string(hash))
			if err != nil {
				return Checkout{}, err
			}
			fmt.Fprintln(tree, sub)
		}
		files = rest
	}
	status, err := git("status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return Checkout{}, fmt.Errorf("cannot inspect checkout status: %w", err)
	}
	for len(status) > 0 {
		entry, rest, ok := bytes.Cut(status, []byte{0})
		path, untracked := bytes.CutPrefix(entry, []byte("?? "))
		if !ok || !untracked || allowUntracked == nil || !allowUntracked(string(path)) {
			return Checkout{}, fmt.Errorf("checkout must remain clean")
		}
		status = rest
	}
	if current, err := revision(); err != nil || current != checked {
		return Checkout{}, fmt.Errorf("checkout head changed during verification")
	}
	checked.Identity = fmt.Sprintf("sha256:%x", tree.Sum(nil))
	return checked, nil
}

// Paths alone can be reused by a replacement worktree. Include filesystem
// identities and the HEAD generation in case a deleted inode is recycled.
func checkoutIdentity(root, gitDir string) (string, error) {
	h := sha256.New()
	for _, path := range []string{root, gitDir, filepath.Join(gitDir, "HEAD")} {
		info, err := os.Stat(path)
		if err != nil {
			return "", fmt.Errorf("cannot identify checkout: %w", err)
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return "", fmt.Errorf("checkout identity unavailable")
		}
		fmt.Fprintf(h, "%s\x00%d:%d\n", path, stat.Dev, stat.Ino)
		if !info.IsDir() {
			fmt.Fprintln(h, info.ModTime().UnixNano())
		}
	}
	return fmt.Sprintf("sha256:%x", h.Sum(nil)), nil
}

// A gitlink alone cannot distinguish a verified checkout from one whose
// files disappeared when the submodule was deinitialized.
func checkSubmodule(repo, path, expected string) (string, error) {
	// A replaced directory must not redirect a recursive check back into its
	// parent or outside the checkout.
	root, err := filepath.EvalSymlinks(repo)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, path)
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || resolved != dir {
		return "", fmt.Errorf("invalid submodule directory %s", dir)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err != nil {
		return "", fmt.Errorf("checkout requires an initialized submodule %s: %w", dir, err)
	}
	checked, err := CleanCheckout(dir, nil)
	if err != nil {
		return "", fmt.Errorf("submodule %s: %w", dir, err)
	}
	if checked.Head != expected {
		return "", fmt.Errorf("submodule %s differs from its recorded commit", dir)
	}
	return checked.Identity, nil
}
