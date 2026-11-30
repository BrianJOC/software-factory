package garden

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"github.com/BrianJOC/software-factory/internal/gitdiff"
)

// FactoryLock pins the canonical software-factory release materialized in a garden repo.
type FactoryLock struct {
	SchemaVersion    string   `json:"schema_version"`
	FactoryCommitSHA string   `json:"factory_commit_sha"`
	SkillsTreeSHA256 string   `json:"skills_tree_sha256"`
	InstallPath      string   `json:"install_path"`
	ReadOnly         bool     `json:"read_only"`
	Skills           []string `json:"skills"`
}

// SyncOptions controls vendoring canonical skills into a target garden repo.
type SyncOptions struct {
	ReadOnly   bool
	AllowDirty bool
}

// PromoteResult summarizes copying a candidate skill from a local inbox into software-factory.
type PromoteResult struct {
	SkillName   string `json:"skill_name"`
	SourcePath  string `json:"source_path"`
	TargetPath  string `json:"target_path"`
	FilesCopied int    `json:"files_copied"`
}

var kebabRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// SyncSkills vendors canonical skills from factoryDir/skills into targetDir/.agents/skills
// with optional OS read-only permissions and writes .trellis/factory-lock.json.
func SyncSkills(targetDir, factoryDir string, opts SyncOptions) (FactoryLock, error) {
	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return FactoryLock{}, err
	}
	absFactory, err := filepath.Abs(factoryDir)
	if err != nil {
		return FactoryLock{}, err
	}

	// Guard against Cursor / VS Code duplicate skill discovery
	claudeSkillsDir := filepath.Join(absTarget, ".claude", "skills")
	if info, err := os.Stat(claudeSkillsDir); err == nil && info.IsDir() {
		return FactoryLock{}, fmt.Errorf("duplicate-discovery collision: %s already exists; remove .claude/skills or pass --add-dir .agents/skills instead of mirroring both", claudeSkillsDir)
	}

	srcSkills := filepath.Join(absFactory, "skills")
	entries, err := os.ReadDir(srcSkills)
	if err != nil {
		return FactoryLock{}, fmt.Errorf("read factory skills %s: %w", srcSkills, err)
	}

	commitSHA := gitdiff.ResolveCommitSHA(absFactory, "HEAD")
	if len(commitSHA) != 40 {
		if !opts.AllowDirty {
			return FactoryLock{}, fmt.Errorf("factory repo %s has no committed 40-char HEAD SHA; commit first or pass --allow-dirty for local testing", absFactory)
		}
		commitSHA = "uncommitted"
	}

	destSkills := filepath.Join(absTarget, ".agents", "skills")
	if err := makeWritableTree(destSkills); err != nil {
		return FactoryLock{}, err
	}
	if err := os.RemoveAll(destSkills); err != nil {
		return FactoryLock{}, fmt.Errorf("clear %s: %w", destSkills, err)
	}
	if err := os.MkdirAll(destSkills, 0o755); err != nil {
		return FactoryLock{}, err
	}

	var skillNames []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		skillNames = append(skillNames, e.Name())
		if err := copyDir(filepath.Join(srcSkills, e.Name()), filepath.Join(destSkills, e.Name())); err != nil {
			return FactoryLock{}, fmt.Errorf("copy skill %s: %w", e.Name(), err)
		}
	}
	sort.Strings(skillNames)
	if len(skillNames) == 0 {
		return FactoryLock{}, fmt.Errorf("no skills found under %s", srcSkills)
	}

	treeHash, err := hashDirectory(destSkills)
	if err != nil {
		return FactoryLock{}, err
	}

	if opts.ReadOnly {
		if err := makeReadOnlyTree(destSkills); err != nil {
			return FactoryLock{}, err
		}
	}

	lock := FactoryLock{
		SchemaVersion:    "1.0.0",
		FactoryCommitSHA: commitSHA,
		SkillsTreeSHA256: treeHash,
		InstallPath:      ".agents/skills",
		ReadOnly:         opts.ReadOnly,
		Skills:           skillNames,
	}

	lockPath := filepath.Join(absTarget, ".trellis", "factory-lock.json")
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return FactoryLock{}, err
	}
	data, err := json.MarshalIndent(lock, "", "  ")
	if err != nil {
		return FactoryLock{}, err
	}
	if err := os.WriteFile(lockPath, append(data, '\n'), 0o644); err != nil {
		return FactoryLock{}, err
	}

	return lock, nil
}

// PromoteSkill stages a candidate skill from a local learning inbox into software-factory/skills/<name>.
func PromoteSkill(inboxSkillDir, factoryDir string, overwrite bool) (PromoteResult, error) {
	absSrc, err := filepath.Abs(inboxSkillDir)
	if err != nil {
		return PromoteResult{}, err
	}
	absFactory, err := filepath.Abs(factoryDir)
	if err != nil {
		return PromoteResult{}, err
	}
	skillName := filepath.Base(absSrc)
	if !kebabRE.MatchString(skillName) {
		return PromoteResult{}, fmt.Errorf("invalid skill folder name %q: must be lowercase kebab-case", skillName)
	}
	if _, err := os.Stat(filepath.Join(absSrc, "SKILL.md")); err != nil {
		return PromoteResult{}, fmt.Errorf("candidate skill %s missing SKILL.md", absSrc)
	}

	destDir := filepath.Join(absFactory, "skills", skillName)
	if _, err := os.Stat(destDir); err == nil && !overwrite {
		return PromoteResult{}, fmt.Errorf("target skill %s already exists; pass --overwrite on a feature branch to stage an update", destDir)
	}
	if err := os.RemoveAll(destDir); err != nil {
		return PromoteResult{}, err
	}
	count := 0
	err = filepath.WalkDir(absSrc, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(absSrc, p)
		if err != nil {
			return err
		}
		out := filepath.Join(destDir, rel)
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if err := os.WriteFile(out, raw, 0o644); err != nil {
			return err
		}
		count++
		return nil
	})
	if err != nil {
		return PromoteResult{}, err
	}
	return PromoteResult{
		SkillName:   skillName,
		SourcePath:  absSrc,
		TargetPath:  destDir,
		FilesCopied: count,
	}, nil
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		out := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(out, raw, 0o644)
	})
}

func hashDirectory(root string) (string, error) {
	var files []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() {
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(files)
	h := sha256.New()
	for _, rel := range files {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return "", err
		}
		h.Write([]byte(rel))
		h.Write([]byte{0})
		h.Write(raw)
		h.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

func makeReadOnlyTree(root string) error {
	var dirs []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			dirs = append(dirs, p)
			return nil
		}
		return os.Chmod(p, 0o444)
	})
	if err != nil {
		return err
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := os.Chmod(dirs[i], 0o555); err != nil {
			return err
		}
	}
	return nil
}

func makeWritableTree(root string) error {
	if _, err := os.Stat(root); os.IsNotExist(err) {
		return nil
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return os.Chmod(p, 0o755)
		}
		return os.Chmod(p, 0o644)
	})
}
