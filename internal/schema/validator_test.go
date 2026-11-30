package schema

import (
	"encoding/json"
	"testing"
)

func TestValidatorAcceptsValidAndRejectsInvalid(t *testing.T) {
	rawSchema := `{
	  "type": "object",
	  "additionalProperties": false,
	  "required": ["id", "status", "count"],
	  "properties": {
	    "id": { "type": "string", "pattern": "^DEC-[0-9]{3}$" },
	    "status": { "type": "string", "enum": ["active", "deferred"] },
	    "count": { "type": "integer", "minimum": 1 },
	    "note": { "type": ["string", "null"] }
	  }
	}`
	v, err := Parse([]byte(rawSchema))
	if err != nil {
		t.Fatalf("parse schema: %v", err)
	}

	var good any
	if err := json.Unmarshal([]byte(`{"id":"DEC-001","status":"active","count":2,"note":null}`), &good); err != nil {
		t.Fatal(err)
	}
	if errs := v.Validate(good); len(errs) != 0 {
		t.Fatalf("expected valid object, got errors: %v", errs)
	}

	var bad any
	if err := json.Unmarshal([]byte(`{"id":"BAD","status":"unknown","count":0,"extra":true}`), &bad); err != nil {
		t.Fatal(err)
	}
	errs := v.Validate(bad)
	if len(errs) != 4 {
		t.Fatalf("expected 4 errors, got %d: %v", len(errs), errs)
	}
}
