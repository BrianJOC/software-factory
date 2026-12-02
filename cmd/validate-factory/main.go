package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/BrianJOC/software-factory/internal/factory"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("validate-factory", flag.ContinueOnError)
	root := fs.String("root", ".", "repository root path")
	strict := fs.Bool("strict", false, "treat warnings as errors")
	requireSkills := fs.String("require-skills", "", "comma-separated list of skill names that must exist")
	checkRecipes := fs.Bool("check-recipes", false, "validate .trellis/model-routing.yaml and .trellis/recipes/*.recipe.yaml")
	bundle := fs.Bool("bundle", false, "validate an installed release bundle (requires VERSION instead of AGENTS.md)")
	jsonOut := fs.Bool("json", false, "emit machine-readable JSON output")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	var req []string
	if strings.TrimSpace(*requireSkills) != "" {
		for _, part := range strings.Split(*requireSkills, ",") {
			if s := strings.TrimSpace(part); s != "" {
				req = append(req, s)
			}
		}
	}

	res := factory.Validate(factory.Options{
		Root:          *root,
		Strict:        *strict,
		RequireSkills: req,
		CheckRecipes:  *checkRecipes,
		Bundle:        *bundle,
	})

	if *jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
	} else {
		fmt.Printf("validate-factory: schemas=%d skills=%d recipes=%d errors=%d warnings=%d\n",
			len(res.SchemasChecked), len(res.SkillsChecked), len(res.RecipesChecked), len(res.Errors), len(res.Warnings))
		for _, e := range res.Errors {
			fmt.Fprintf(os.Stderr, "ERROR: %s\n", e)
		}
		for _, w := range res.Warnings {
			fmt.Fprintf(os.Stderr, "WARN: %s\n", w)
		}
	}

	if !res.OK(*strict) {
		return 1
	}
	return 0
}
