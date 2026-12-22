package gate

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BrianJOC/software-factory/internal/schema"
)

// BundledContracts selects the canonical schemas without an extra local directory.
const BundledContracts = "embedded://schemas"

func validateContract(dir, kind, path string, value any) error {
	// Low-level callers may request only the path policy. CLI callers always
	// supply a contract source.
	if dir == "" {
		return nil
	}
	name := kind + ".schema.json"
	check := func(data []byte, err error) error {
		if err != nil {
			return err
		}
		v, err := schema.Parse(data)
		if err != nil {
			return err
		}
		if problems := v.Validate(value); len(problems) != 0 {
			return fmt.Errorf("%s %s schema errors: %s", kind, path, strings.Join(problems, "; "))
		}
		return nil
	}
	raw, ok := schema.CanonicalContract(name)
	if !ok {
		return fmt.Errorf("unknown input contract %s", name)
	}
	if err := check([]byte(raw), nil); err != nil {
		return err
	}
	if dir != BundledContracts {
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return err
		}
		return check(os.ReadFile(filepath.Join(resolved, name)))
	}
	return nil
}
