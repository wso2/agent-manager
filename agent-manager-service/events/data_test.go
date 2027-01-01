// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package events

import (
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestEveryCatalogTypeDefinesItsData(t *testing.T) {
	for _, typ := range types {
		assert.Contains(t, dataFields, typ.Name, "add the type's data fields to dataFields; nil if it carries none")
	}
	for name := range dataFields {
		_, ok := Lookup(name)
		assert.True(t, ok, "%s has data fields but is not in the catalog", name)
	}
}

// Each route event's fields are checked against the API: a full response of
// every route yields exactly the defined fields, so a misspelt one, or one the
// API no longer returns, fails here.
func TestRouteEventDataMatchesTheAPI(t *testing.T) {
	spec := loadAPISpec(t)
	got := map[string]map[string]bool{}
	for pattern, route := range routeEvents {
		if route.OmitData {
			continue
		}
		if got[route.Type] == nil {
			got[route.Type] = map[string]bool{}
		}
		for _, response := range spec.responses(t, pattern) {
			response["addedLater"] = "a field the definition does not name"
			for _, path := range leafPaths(SelectData(route.Type, response), "") {
				got[route.Type][path] = true
			}
		}
	}
	for name, paths := range got {
		assert.ElementsMatch(t, dataFields[name], slices.Collect(maps.Keys(paths)), name)
	}
}

func TestMonitorRunData(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	data := map[string]any{
		"monitor": map[string]any{"id": "m1", "name": "quality", "displayName": "Quality", "type": "future", "addedLater": "x"},
		"run": map[string]any{
			"id": "r1", "name": "run-1", "status": "success", "traceStart": at, "traceEnd": at,
			"startedAt": &at, "completedAt": &at, "error": "boom", "addedLater": "x",
		},
		"scores": []map[string]any{{
			"evaluator": "Tone", "identifier": "tone", "level": "trace", "count": 3, "skippedCount": 1,
			"aggregations": map[string]any{"mean": 0.5, "pass_rate": 1.0}, "config": map[string]any{"prompt": "x"},
		}},
		"addedLater": "x",
	}
	run := []string{
		"monitor.id", "monitor.name", "monitor.displayName", "monitor.type", "run.id", "run.name", "run.status",
		"run.traceStart", "run.traceEnd", "run.startedAt", "run.completedAt",
	}
	assert.ElementsMatch(t, append(slices.Clone(run), "run.error"), leafPaths(SelectData(TypeMonitorRunFailed, data), ""))
	assert.ElementsMatch(t, append(run, "scores.evaluator", "scores.identifier", "scores.level", "scores.count",
		"scores.skippedCount", "scores.aggregations.mean", "scores.aggregations.pass_rate"),
		leafPaths(SelectData(TypeMonitorRunSucceeded, data), ""))
}

func TestSelectData(t *testing.T) {
	assert.Nil(t, SelectData("project.deleted", map[string]any{"name": "p1"}), "a type without data")
	assert.Nil(t, SelectData("no.such_type", map[string]any{"name": "p1"}), "an undefined type")
	assert.Nil(t, SelectData("project.updated", map[string]any{"other": "x"}))
	assert.Equal(t, map[string]any{"tags": []any{"a"}},
		SelectData("evaluator.updated", map[string]any{"tags": []string{"a"}, "name": "x"}))
	assert.Equal(t, map[string]any{"name": "p1"},
		SelectData("project.updated", map[string]any{"name": "p1", "description": map[string]any{"text": "x"}}),
		"a field that became an object does not bring its contents along")
	assert.Equal(t, map[string]any{"scores": []any{map[string]any{"aggregations": map[string]any{"mean": 0.5, "median": nil}}}},
		SelectData(TypeMonitorRunSucceeded, map[string]any{"scores": []any{map[string]any{"aggregations": map[string]any{
			"mean": 0.5, "median": nil, "note": "text", "flag": true, "list": []any{"text"}, "nested": map[string]any{"a": 1},
		}}}}),
		"only numbers are kept under names that are not known")
}

// The subscriber documentation lists every type with its fields.
func TestEventDataIsDocumented(t *testing.T) {
	doc, err := os.ReadFile("../docs/events.md")
	require.NoError(t, err)
	rows := map[string]string{}
	for _, m := range regexp.MustCompile("(?m)^\\| ((?:`[a-z_.]+`(?:, )?)+) \\| (.*) \\|$").FindAllStringSubmatch(string(doc), -1) {
		for name := range strings.SplitSeq(m[1], ", ") {
			rows[strings.Trim(name, "`")] = m[2]
		}
	}
	for name, fields := range dataFields {
		var listed []string
		for _, m := range regexp.MustCompile("`([^`]+)`").FindAllStringSubmatch(rows[name], -1) {
			listed = append(listed, m[1])
		}
		assert.Contains(t, rows, name, "docs/events.md has no row for %s", name)
		assert.ElementsMatch(t, fields, listed, "docs/events.md fields of %s", name)
	}
}

func leafPaths(v any, prefix string) []string {
	seen := map[string]bool{}
	var walk func(v any, prefix string)
	walk = func(v any, prefix string) {
		switch v := v.(type) {
		case map[string]any:
			for k, value := range v {
				walk(value, strings.TrimPrefix(prefix+"."+k, "."))
			}
		case []any:
			for _, item := range v {
				walk(item, prefix)
			}
		default:
			seen[prefix] = true
		}
	}
	walk(v, prefix)
	return slices.Collect(maps.Keys(seen))
}

type apiSpec map[string]any

func loadAPISpec(t *testing.T) apiSpec {
	t.Helper()
	raw, err := os.ReadFile("../docs/api_v1_openapi.yaml")
	require.NoError(t, err)
	var spec map[string]any
	require.NoError(t, yaml.Unmarshal(raw, &spec))
	return spec
}

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// responses builds a value with every field of each 2xx JSON response of the
// route registered as pattern.
func (s apiSpec) responses(t *testing.T, pattern string) []map[string]any {
	t.Helper()
	method, path, _ := strings.Cut(pattern, " ")
	for specPath, item := range s["paths"].(map[string]any) {
		if pathParam.ReplaceAllString(specPath, "{}") != pathParam.ReplaceAllString(path, "{}") {
			continue
		}
		op, ok := item.(map[string]any)[strings.ToLower(method)].(map[string]any)
		if !ok {
			continue
		}
		var out []map[string]any
		for code, response := range op["responses"].(map[string]any) {
			if !strings.HasPrefix(code, "2") {
				continue
			}
			content, _ := s.resolve(response)["content"].(map[string]any)
			media, _ := content["application/json"].(map[string]any)
			if schema, ok := media["schema"]; ok {
				if value, ok := s.example(schema, 0).(map[string]any); ok {
					out = append(out, value)
				}
			}
		}
		return out
	}
	t.Fatalf("no operation in the API spec for %s", pattern)
	return nil
}

func (s apiSpec) resolve(v any) map[string]any {
	node, _ := v.(map[string]any)
	for {
		ref, ok := node["$ref"].(string)
		if !ok {
			return node
		}
		var at any = map[string]any(s)
		for part := range strings.SplitSeq(strings.TrimPrefix(ref, "#/"), "/") {
			at = at.(map[string]any)[part]
		}
		node = at.(map[string]any)
	}
}

func (s apiSpec) example(v any, depth int) any {
	schema := s.resolve(v)
	if depth > 6 {
		return nil
	}
	out := map[string]any{}
	parts, _ := schema["allOf"].([]any)
	for _, part := range parts {
		if fields, ok := s.example(part, depth).(map[string]any); ok {
			maps.Copy(out, fields)
		}
	}
	props, _ := schema["properties"].(map[string]any)
	for name, prop := range props {
		out[name] = s.example(prop, depth+1)
	}
	switch {
	case len(out) > 0 || schema["type"] == "object":
		return out
	case schema["type"] == "array":
		return []any{s.example(schema["items"], depth+1)}
	default:
		return "x"
	}
}
