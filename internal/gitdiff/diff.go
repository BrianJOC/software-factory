package gitdiff

import (
	"bytes"
	"fmt"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// ChangedLine records an added or deleted line within a diff hunk.
type ChangedLine struct {
	LineNo int
	Text   string
}

// FileDiff holds parsed additions and deletions for one file in a unified diff.
type FileDiff struct {
	Path          string
	IsNewFile     bool
	IsDeletedFile bool
	Added         []ChangedLine
	Deleted       []ChangedLine
}

// ParseUnifiedDiff parses a unified git diff into per-file added and deleted lines.
func ParseUnifiedDiff(diffText string) []FileDiff {
	norm := strings.ReplaceAll(diffText, "\r\n", "\n")
	lines := strings.Split(norm, "\n")

	var files []FileDiff
	var current *FileDiff
	oldLine := 0
	newLine := 0

	flush := func() {
		if current != nil {
			files = append(files, *current)
			current = nil
		}
	}

	for _, line := range lines {
		if strings.HasPrefix(line, "diff --git ") {
			flush()
			p := extractGitHeaderPath(line)
			current = &FileDiff{Path: p}
			continue
		}
		if current == nil {
			if strings.HasPrefix(line, "+++ b/") {
				current = &FileDiff{Path: strings.TrimPrefix(line, "+++ b/")}
			}
			continue
		}
		if strings.HasPrefix(line, "+++ b/") {
			current.Path = strings.TrimPrefix(line, "+++ b/")
			continue
		}
		if strings.HasPrefix(line, "+++ /dev/null") {
			current.IsDeletedFile = true
			continue
		}
		if strings.HasPrefix(line, "--- /dev/null") {
			current.IsNewFile = true
			continue
		}
		if strings.HasPrefix(line, "--- ") {
			continue
		}
		if strings.HasPrefix(line, "@@ ") {
			oldLine, newLine = parseHunkHeader(line)
			continue
		}
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			current.Added = append(current.Added, ChangedLine{LineNo: newLine, Text: line[1:]})
			newLine++
			continue
		}
		if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
			current.Deleted = append(current.Deleted, ChangedLine{LineNo: oldLine, Text: line[1:]})
			oldLine++
			continue
		}
		if strings.HasPrefix(line, " ") {
			oldLine++
			newLine++
		}
	}
	flush()
	return files
}

func extractGitHeaderPath(line string) string {
	parts := strings.Fields(line)
	if len(parts) >= 4 {
		b := parts[len(parts)-1]
		return strings.TrimPrefix(b, "b/")
	}
	return ""
}

func parseHunkHeader(line string) (int, int) {
	// Format: @@ -oldStart[,oldCount] +newStart[,newCount] @@
	oldStart, newStart := 1, 1
	fields := strings.Fields(line)
	for _, f := range fields {
		if strings.HasPrefix(f, "-") && len(f) > 1 {
			num := strings.SplitN(f[1:], ",", 2)[0]
			if v, err := strconv.Atoi(num); err == nil {
				oldStart = v
			}
		} else if strings.HasPrefix(f, "+") && len(f) > 1 {
			num := strings.SplitN(f[1:], ",", 2)[0]
			if v, err := strconv.Atoi(num); err == nil {
				newStart = v
			}
		}
	}
	return oldStart, newStart
}

// RunGitDiff executes `git diff --unified=0` between base and head in repoDir.
func RunGitDiff(repoDir, base, head string) (string, error) {
	args := []string{"diff", "--unified=0"}
	if base != "" && head != "" {
		args = append(args, base+"..."+head)
	} else if base != "" {
		args = append(args, base)
	}
	cmd := exec.Command("git", args...)
	if repoDir != "" {
		cmd.Dir = repoDir
	}
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out.String(), nil
}

// RunGitChangedFiles returns changed file paths between base and head.
func RunGitChangedFiles(repoDir, base, head string) ([]string, error) {
	args := []string{"diff", "--name-only"}
	if base != "" && head != "" {
		args = append(args, base+"..."+head)
	} else if base != "" {
		args = append(args, base)
	}
	cmd := exec.Command("git", args...)
	if repoDir != "" {
		cmd.Dir = repoDir
	}
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	var files []string
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if s := strings.TrimSpace(line); s != "" {
			files = append(files, filepath.ToSlash(s))
		}
	}
	return files, nil
}

// RunGitStagedDiff executes `git diff --cached --unified=0 --no-color` in repoDir.
func RunGitStagedDiff(repoDir string) (string, error) {
	cmd := exec.Command("git", "diff", "--cached", "--unified=0", "--no-color")
	if repoDir != "" {
		cmd.Dir = repoDir
	}
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git diff --cached: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	return out.String(), nil
}

// RunGitStagedFiles returns staged file paths in repoDir.
func RunGitStagedFiles(repoDir string) ([]string, error) {
	cmd := exec.Command("git", "diff", "--cached", "--name-only")
	if repoDir != "" {
		cmd.Dir = repoDir
	}
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git diff --cached --name-only: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	var files []string
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if s := strings.TrimSpace(line); s != "" {
			files = append(files, filepath.ToSlash(s))
		}
	}
	return files, nil
}

// ResolveCommitSHA resolves a git ref to its SHA (returns empty string if unavailable).
func ResolveCommitSHA(repoDir, ref string) string {
	if ref == "" {
		ref = "HEAD"
	}
	cmd := exec.Command("git", "rev-parse", ref)
	if repoDir != "" {
		cmd.Dir = repoDir
	}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// MatchGlob matches a slash-normalized path against a glob pattern supporting '**'.
func MatchGlob(pattern, target string) bool {
	p := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(pattern)), "./")
	t := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(target)), "./")
	pSegs := strings.Split(p, "/")
	tSegs := strings.Split(t, "/")
	return matchSegments(pSegs, tSegs)
}

func matchSegments(pSegs, tSegs []string) bool {
	if len(pSegs) == 0 {
		return len(tSegs) == 0
	}
	if pSegs[0] == "**" {
		if matchSegments(pSegs[1:], tSegs) {
			return true
		}
		if len(tSegs) > 0 {
			return matchSegments(pSegs, tSegs[1:])
		}
		return false
	}
	if len(tSegs) == 0 {
		return false
	}
	ok, err := path.Match(pSegs[0], tSegs[0])
	if err != nil || !ok {
		return false
	}
	return matchSegments(pSegs[1:], tSegs[1:])
}
