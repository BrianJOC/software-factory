package internal_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

const modulePrefix = "github.com/BrianJOC/software-factory/"

var allowedInternalImports = map[string]map[string]bool{
	"internal/yamlparse": {},
	"internal/schema":    {},
	"internal/gitdiff":   {},
	"internal/factory": {
		"internal/yamlparse": true,
		"internal/schema":    true,
	},
	"internal/gate": {
		"internal/yamlparse": true,
		"internal/schema":    true,
		"internal/gitdiff":   true,
	},
	"internal/garden": {
		"internal/yamlparse": true,
		"internal/schema":    true,
		"internal/gitdiff":   true,
	},
	"internal/runner": {
		"internal/yamlparse": true,
		"internal/schema":    true,
		"internal/gitdiff":   true,
	},
	"internal/retro": {
		"internal/yamlparse": true,
		"internal/schema":    true,
		"internal/gitdiff":   true,
	},
	"cmd/validate-factory": {
		"internal/factory": true,
	},
	"cmd/verify-gate": {
		"internal/gate": true,
	},
	"cmd/garden-init": {
		"internal/garden": true,
	},
	"cmd/trellis-run": {
		".":               true,
		"internal/runner": true,
	},
	"cmd/trellis-retro": {
		"internal/retro": true,
	},
}

func TestGoPackageLayerBoundaries(t *testing.T) {
	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}

	fset := token.NewFileSet()
	for _, rootDir := range []string{"internal", "cmd"} {
		absDir := filepath.Join(repoRoot, rootDir)
		err := filepath.WalkDir(absDir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") {
				return nil
			}
			relDir, err := filepath.Rel(repoRoot, filepath.Dir(path))
			if err != nil {
				return err
			}
			relDir = filepath.ToSlash(relDir)
			if relDir == "internal" && d.Name() == "arch_test.go" {
				return nil
			}
			allowed, known := allowedInternalImports[relDir]
			if !known {
				t.Errorf("unregistered Go package %q (%s); register its layer in internal/arch_test.go and constraints.md", relDir, path)
				return nil
			}

			fileAST, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				t.Errorf("parse %s: %v", path, err)
				return nil
			}
			for _, imp := range fileAST.Imports {
				impPath := strings.Trim(imp.Path.Value, `"`)
				rootModule := strings.TrimSuffix(modulePrefix, "/")
				if impPath == rootModule {
					if !allowed["."] {
						t.Errorf("layer violation: %s (%s) cannot import root module %q; see constraints.md#1-go-package-layering", relDir, filepath.Base(path), rootModule)
					}
					continue
				}
				if !strings.HasPrefix(impPath, modulePrefix) {
					if strings.Contains(impPath, ".") {
						t.Errorf("%s imports third-party package %q; zero external dependencies allowed (see constraints.md#1-go-package-layering)", path, impPath)
					}
					continue
				}
				target := strings.TrimPrefix(impPath, modulePrefix)
				if target == relDir {
					continue
				}
				if !allowed[target] {
					t.Errorf("layer violation: %s (%s) cannot import %q; see constraints.md#1-go-package-layering", relDir, filepath.Base(path), target)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", rootDir, err)
		}
	}
}
