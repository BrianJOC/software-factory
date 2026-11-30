package schema

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
)

// Validator validates JSON-compatible Go values against a Draft 2020-12 JSON Schema subset.
type Validator struct {
	root map[string]any
}

// LoadFile parses a JSON Schema file from disk.
func LoadFile(path string) (*Validator, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read schema %s: %w", path, err)
	}
	return Parse(data)
}

// Parse compiles a JSON Schema document from JSON bytes.
func Parse(data []byte) (*Validator, error) {
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("invalid schema JSON: %w", err)
	}
	root, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("schema root must be a JSON object")
	}
	if err := checkSchemaStructure(root, "$"); err != nil {
		return nil, err
	}
	return &Validator{root: root}, nil
}

func checkSchemaStructure(node map[string]any, path string) error {
	if pat, ok := node["pattern"]; ok {
		s, ok := pat.(string)
		if !ok {
			return fmt.Errorf("%s.pattern must be a string", path)
		}
		if _, err := regexp.Compile(s); err != nil {
			return fmt.Errorf("%s.pattern invalid regex %q: %w", path, s, err)
		}
	}
	if props, ok := node["properties"]; ok {
		pm, ok := props.(map[string]any)
		if !ok {
			return fmt.Errorf("%s.properties must be an object", path)
		}
		for k, v := range pm {
			sub, ok := v.(map[string]any)
			if !ok {
				return fmt.Errorf("%s.properties.%s must be an object", path, k)
			}
			if err := checkSchemaStructure(sub, path+".properties."+k); err != nil {
				return err
			}
		}
	}
	if items, ok := node["items"]; ok {
		if sub, ok := items.(map[string]any); ok {
			if err := checkSchemaStructure(sub, path+".items"); err != nil {
				return err
			}
		}
	}
	if ap, ok := node["additionalProperties"]; ok {
		if sub, ok := ap.(map[string]any); ok {
			if err := checkSchemaStructure(sub, path+".additionalProperties"); err != nil {
				return err
			}
		}
	}
	for _, comb := range []string{"oneOf", "anyOf"} {
		if arr, ok := node[comb]; ok {
			list, ok := arr.([]any)
			if !ok {
				return fmt.Errorf("%s.%s must be an array", path, comb)
			}
			for i, item := range list {
				sub, ok := item.(map[string]any)
				if !ok {
					return fmt.Errorf("%s.%s[%d] must be an object", path, comb, i)
				}
				if err := checkSchemaStructure(sub, fmt.Sprintf("%s.%s[%d]", path, comb, i)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Validate checks value against the compiled schema and returns all validation errors.
func (v *Validator) Validate(value any) []string {
	var errs []string
	validateNode(v.root, value, "$", &errs)
	return errs
}

func validateNode(s map[string]any, val any, path string, errs *[]string) {
	if tSpec, ok := s["type"]; ok {
		if !matchesType(tSpec, val) {
			*errs = append(*errs, fmt.Sprintf("%s: expected type %v, got %s", path, tSpec, valueTypeName(val)))
			return
		}
	}

	if cVal, ok := s["const"]; ok {
		if !jsonEqual(cVal, val) {
			*errs = append(*errs, fmt.Sprintf("%s: must equal constant %v, got %v", path, cVal, val))
		}
	}

	if enumRaw, ok := s["enum"]; ok {
		if list, ok := enumRaw.([]any); ok {
			matched := false
			for _, candidate := range list {
				if jsonEqual(candidate, val) {
					matched = true
					break
				}
			}
			if !matched {
				*errs = append(*errs, fmt.Sprintf("%s: value %v is not in allowed enum %v", path, val, list))
			}
		}
	}

	if oneOfRaw, ok := s["oneOf"]; ok {
		if list, ok := oneOfRaw.([]any); ok {
			matches := 0
			for _, item := range list {
				if sub, ok := item.(map[string]any); ok {
					var subErrs []string
					validateNode(sub, val, path, &subErrs)
					if len(subErrs) == 0 {
						matches++
					}
				}
			}
			if matches != 1 {
				*errs = append(*errs, fmt.Sprintf("%s: expected exactly 1 oneOf schema match, got %d", path, matches))
			}
		}
	}

	if anyOfRaw, ok := s["anyOf"]; ok {
		if list, ok := anyOfRaw.([]any); ok {
			matched := false
			for _, item := range list {
				if sub, ok := item.(map[string]any); ok {
					var subErrs []string
					validateNode(sub, val, path, &subErrs)
					if len(subErrs) == 0 {
						matched = true
						break
					}
				}
			}
			if !matched {
				*errs = append(*errs, fmt.Sprintf("%s: value did not satisfy any anyOf schema", path))
			}
		}
	}

	switch typed := val.(type) {
	case string:
		if ml, ok := asFloat(s["minLength"]); ok && len([]rune(typed)) < int(ml) {
			*errs = append(*errs, fmt.Sprintf("%s: length %d is less than minLength %d", path, len([]rune(typed)), int(ml)))
		}
		if ml, ok := asFloat(s["maxLength"]); ok && len([]rune(typed)) > int(ml) {
			*errs = append(*errs, fmt.Sprintf("%s: length %d exceeds maxLength %d", path, len([]rune(typed)), int(ml)))
		}
		if pat, ok := s["pattern"].(string); ok {
			re := regexp.MustCompile(pat)
			if !re.MatchString(typed) {
				*errs = append(*errs, fmt.Sprintf("%s: %q does not match pattern %q", path, typed, pat))
			}
		}
	case float64:
		if mn, ok := asFloat(s["minimum"]); ok && typed < mn {
			*errs = append(*errs, fmt.Sprintf("%s: value %v is less than minimum %v", path, typed, mn))
		}
		if mx, ok := asFloat(s["maximum"]); ok && typed > mx {
			*errs = append(*errs, fmt.Sprintf("%s: value %v exceeds maximum %v", path, typed, mx))
		}
	case []any:
		if mi, ok := asFloat(s["minItems"]); ok && len(typed) < int(mi) {
			*errs = append(*errs, fmt.Sprintf("%s: array has %d items, minimum is %d", path, len(typed), int(mi)))
		}
		if itemSchema, ok := s["items"].(map[string]any); ok {
			for i, elem := range typed {
				validateNode(itemSchema, elem, fmt.Sprintf("%s[%d]", path, i), errs)
			}
		}
	case map[string]any:
		if reqRaw, ok := s["required"].([]any); ok {
			for _, r := range reqRaw {
				if key, ok := r.(string); ok {
					if _, exists := typed[key]; !exists {
						*errs = append(*errs, fmt.Sprintf("%s: missing required field %q", path, key))
					}
				}
			}
		}
		props, _ := s["properties"].(map[string]any)
		keys := make([]string, 0, len(typed))
		for k := range typed {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := typed[k]
			childPath := path + "." + k
			if props != nil {
				if ps, ok := props[k].(map[string]any); ok {
					validateNode(ps, v, childPath, errs)
					continue
				}
			}
			if ap, exists := s["additionalProperties"]; exists {
				switch apTyped := ap.(type) {
				case bool:
					if !apTyped {
						*errs = append(*errs, fmt.Sprintf("%s: unexpected additional property %q", path, k))
					}
				case map[string]any:
					validateNode(apTyped, v, childPath, errs)
				}
			}
		}
	}
}

func matchesType(tSpec any, val any) bool {
	switch t := tSpec.(type) {
	case string:
		return matchesSingleType(t, val)
	case []any:
		for _, item := range t {
			if name, ok := item.(string); ok && matchesSingleType(name, val) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func matchesSingleType(t string, val any) bool {
	switch t {
	case "null":
		return val == nil
	case "boolean":
		_, ok := val.(bool)
		return ok
	case "string":
		_, ok := val.(string)
		return ok
	case "number":
		_, ok := val.(float64)
		return ok
	case "integer":
		f, ok := val.(float64)
		return ok && !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f
	case "array":
		_, ok := val.([]any)
		return ok
	case "object":
		_, ok := val.(map[string]any)
		return ok
	default:
		return false
	}
}

func valueTypeName(val any) string {
	if val == nil {
		return "null"
	}
	switch v := val.(type) {
	case bool:
		return "boolean"
	case string:
		return "string"
	case float64:
		if math.Trunc(v) == v {
			return "integer"
		}
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return strings.ToLower(reflect.TypeOf(val).String())
	}
}

func asFloat(v any) (float64, bool) {
	f, ok := v.(float64)
	return f, ok
}

func jsonEqual(a, b any) bool {
	return reflect.DeepEqual(a, b)
}
