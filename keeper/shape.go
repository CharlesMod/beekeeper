package keeper

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// Fits says why v does not fit the JSON schema shape, or "" when it does.
// It reads the part of JSON Schema that a shape for one answer needs: type
// (one or a list), enum, const, properties, required, additionalProperties
// (false, or a schema), items, minItems and maxItems, minLength and
// maxLength, minimum and maximum. Anything else in the schema is not read.
func Fits(shape json.RawMessage, v any) string {
	var s map[string]any
	if err := json.Unmarshal(shape, &s); err != nil {
		return "the shape is not a JSON schema: " + err.Error()
	}
	return fits(s, v, "the answer")
}

func fits(s map[string]any, v any, at string) string {
	if t, ok := s["type"]; ok {
		var types []string
		switch x := t.(type) {
		case string:
			types = []string{x}
		case []any:
			for _, y := range x {
				if ys, ok := y.(string); ok {
					types = append(types, ys)
				}
			}
		}
		okType := false
		for _, ty := range types {
			if isType(ty, v) {
				okType = true
			}
		}
		if !okType {
			return fmt.Sprintf("%s is %s, not %s", at, kindOf(v), strings.Join(types, " or "))
		}
	}
	if e, ok := s["enum"].([]any); ok {
		found := false
		for _, x := range e {
			if same(x, v) {
				found = true
			}
		}
		if !found {
			b, _ := json.Marshal(e)
			return fmt.Sprintf("%s is not one of %s", at, b)
		}
	}
	if c, ok := s["const"]; ok && !same(c, v) {
		return fmt.Sprintf("%s is not the one value allowed", at)
	}
	switch x := v.(type) {
	case string:
		n := utf8.RuneCountInString(x)
		if m, ok := num(s["maxLength"]); ok && float64(n) > m {
			return fmt.Sprintf("%s is %d characters, more than %v", at, n, m)
		}
		if m, ok := num(s["minLength"]); ok && float64(n) < m {
			return fmt.Sprintf("%s is %d characters, fewer than %v", at, n, m)
		}
	case float64:
		if m, ok := num(s["maximum"]); ok && x > m {
			return fmt.Sprintf("%s is %v, more than %v", at, x, m)
		}
		if m, ok := num(s["minimum"]); ok && x < m {
			return fmt.Sprintf("%s is %v, less than %v", at, x, m)
		}
	case []any:
		if m, ok := num(s["maxItems"]); ok && float64(len(x)) > m {
			return fmt.Sprintf("%s has %d items, more than %v", at, len(x), m)
		}
		if m, ok := num(s["minItems"]); ok && float64(len(x)) < m {
			return fmt.Sprintf("%s has %d items, fewer than %v", at, len(x), m)
		}
		if it, ok := s["items"].(map[string]any); ok {
			for i, y := range x {
				if why := fits(it, y, fmt.Sprintf("%s[%d]", at, i)); why != "" {
					return why
				}
			}
		}
	case map[string]any:
		props, _ := s["properties"].(map[string]any)
		if req, ok := s["required"].([]any); ok {
			for _, r := range req {
				if k, ok := r.(string); ok {
					if _, has := x[k]; !has {
						return fmt.Sprintf("%s has no %q", at, k)
					}
				}
			}
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if ps, ok := props[k].(map[string]any); ok {
				if why := fits(ps, x[k], at+"."+k); why != "" {
					return why
				}
				continue
			}
			switch ap := s["additionalProperties"].(type) {
			case bool:
				if !ap {
					return fmt.Sprintf("%s has %q, which the shape does not take", at, k)
				}
			case map[string]any:
				if why := fits(ap, x[k], at+"."+k); why != "" {
					return why
				}
			}
		}
	}
	return ""
}

func isType(t string, v any) bool {
	switch t {
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "number":
		_, ok := v.(float64)
		return ok
	case "integer":
		f, ok := v.(float64)
		return ok && f == float64(int64(f))
	case "null":
		return v == nil
	}
	return false
}

func kindOf(v any) string {
	switch v.(type) {
	case map[string]any:
		return "an object"
	case []any:
		return "a list"
	case string:
		return "text"
	case bool:
		return "true or false"
	case float64:
		return "a number"
	case nil:
		return "null"
	}
	return "something else"
}

func num(v any) (float64, bool) { f, ok := v.(float64); return f, ok }

func same(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
