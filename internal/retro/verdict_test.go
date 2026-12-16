package retro_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/BrianJOC/software-factory/internal/schema"
)

func TestDigestVerdictFixture(t *testing.T) {
	validator, err := schema.LoadFile("../../schemas/verdict.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("testdata/current-pass.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if errs := validator.Validate(doc); len(errs) != 0 {
		t.Fatal(errs)
	}
}
