// Command opsgen extracts the operations of api/openapi.yaml into a compact
// JSON file (operation, method, path, parameters and the request body
// schema with every $ref resolved). The assistant derives the input schemas
// of its API tools from it and a test checks that every operation is
// covered by a tool or deliberately excluded.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

type param struct {
	Name     string         `json:"name"`
	In       string         `json:"in"`
	Required bool           `json:"required,omitempty"`
	Schema   map[string]any `json:"schema,omitempty"`
	Desc     string         `json:"description,omitempty"`
}

type operation struct {
	ID           string         `json:"id"`
	Method       string         `json:"method"`
	Path         string         `json:"path"`
	Summary      string         `json:"summary,omitempty"`
	Tags         []string       `json:"tags,omitempty"`
	Params       []param        `json:"params,omitempty"`
	Body         map[string]any `json:"body,omitempty"`
	BodyRequired bool           `json:"bodyRequired,omitempty"`
}

var spec map[string]any

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: opsgen <openapi.yaml> <out.json>")
		os.Exit(2)
	}
	b, err := os.ReadFile(os.Args[1]) //nolint:gosec // build tool, path given by go:generate
	check(err)
	check(yaml.Unmarshal(b, &spec))
	paths, _ := spec["paths"].(map[string]any)
	var ops []operation
	for p, raw := range paths {
		item, _ := raw.(map[string]any)
		shared := params(item["parameters"])
		for _, m := range []string{"get", "post", "put", "patch", "delete"} {
			o, ok := item[m].(map[string]any)
			if !ok {
				continue
			}
			op := operation{ID: str(o["operationId"]), Method: strings.ToUpper(m), Path: p, Summary: str(o["summary"])}
			for _, t := range list(o["tags"]) {
				op.Tags = append(op.Tags, str(t))
			}
			op.Params = append(append([]param{}, shared...), params(o["parameters"])...)
			if rb, ok := deref(o["requestBody"]).(map[string]any); ok {
				op.BodyRequired, _ = rb["required"].(bool)
				if c, ok := rb["content"].(map[string]any); ok {
					if j, ok := c["application/json"].(map[string]any); ok {
						op.Body = schema(j["schema"], 0)
					}
				}
			}
			ops = append(ops, op)
		}
	}
	sort.Slice(ops, func(i, j int) bool { return ops[i].ID < ops[j].ID })
	out, err := json.MarshalIndent(ops, "", " ")
	check(err)
	check(os.WriteFile(os.Args[2], append(out, '\n'), 0o644)) //nolint:gosec // generated source file, checked in
}

func params(v any) []param {
	var out []param
	for _, raw := range list(v) {
		m, ok := deref(raw).(map[string]any)
		if !ok {
			continue
		}
		req, _ := m["required"].(bool)
		out = append(out, param{Name: str(m["name"]), In: str(m["in"]), Required: req, Schema: schema(m["schema"], 0),
			Desc: str(m["description"])})
	}
	return out
}

// deref resolves a local $ref.
func deref(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	ref, ok := m["$ref"].(string)
	if !ok {
		return v
	}
	var cur any = spec
	for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
		cm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = cm[part]
	}
	return deref(cur)
}

var keep = map[string]bool{"type": true, "description": true, "enum": true, "required": true, "format": true, "minimum": true,
	"maximum": true, "minLength": true, "maxLength": true, "minItems": true, "maxItems": true, "default": true, "readOnly": true,
	"writeOnly": true, "pattern": true}

// schema resolves references and keeps the keywords a tool schema needs.
func schema(v any, depth int) map[string]any {
	m, ok := deref(v).(map[string]any)
	if !ok {
		return nil
	}
	if depth > 8 {
		return map[string]any{"type": "object"}
	}
	out := map[string]any{}
	for k, val := range m {
		if keep[k] {
			out[k] = val
		}
	}
	if all, ok := m["allOf"].([]any); ok {
		for _, part := range all {
			for k, val := range schema(part, depth+1) {
				if k == "properties" {
					props, _ := out["properties"].(map[string]any)
					if props == nil {
						props = map[string]any{}
					}
					for pk, pv := range val.(map[string]any) {
						props[pk] = pv
					}
					out["properties"] = props
					continue
				}
				if _, set := out[k]; !set {
					out[k] = val
				}
			}
		}
	}
	if props, ok := m["properties"].(map[string]any); ok {
		res := map[string]any{}
		for k, p := range props {
			res[k] = schema(p, depth+1)
		}
		out["properties"] = res
	}
	if it, ok := m["items"]; ok {
		out["items"] = schema(it, depth+1)
	}
	if ap, ok := m["additionalProperties"]; ok {
		if b, isBool := ap.(bool); isBool {
			out["additionalProperties"] = b
		} else {
			out["additionalProperties"] = schema(ap, depth+1)
		}
	}
	return out
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
