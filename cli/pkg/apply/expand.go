// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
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

package apply

import (
	"errors"
	"fmt"
	"sort"
)

// ExtensionKey is the key under an Agent's spec.extensions that holds its AI
// Gateway parts. The server never sees extensions; Expand removes them.
const ExtensionKey = "ai-gateway"

// Expand turns each Agent document's spec.extensions.ai-gateway into the
// internal documents the per-kind handlers serve, so an agent stays one
// document for the user. It runs after Resolve and before Validate, copies
// rather than mutates its input, and reports every problem together.
func Expand(docs []Doc) ([]Doc, error) {
	var out []Doc
	var errs []error
	for _, d := range docs {
		if d.Kind != KindAgent {
			out = append(out, d)
			continue
		}
		expanded, err := expandAgent(d)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, expanded...)
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return out, nil
}

func expandAgent(d Doc) ([]Doc, error) {
	spec, _ := d.Body["spec"].(map[string]any)
	rawExt, present := spec["extensions"]
	if !present {
		return []Doc{d}, nil
	}
	ext, ok := rawExt.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: Agent %q: spec.extensions must be a map", d.File, d.Name)
	}
	for _, k := range sortedKeys(ext) {
		if k != ExtensionKey {
			return nil, fmt.Errorf("%s: Agent %q: unknown extension %q under spec.extensions; only %q is supported", d.File, d.Name, k, ExtensionKey)
		}
	}
	gw, ok := ext[ExtensionKey].(map[string]any)
	if !ok && ext[ExtensionKey] != nil {
		return nil, fmt.Errorf("%s: Agent %q: spec.extensions.%s must be a map", d.File, d.Name, ExtensionKey)
	}
	for _, k := range sortedKeys(gw) {
		switch k {
		case "settings", "modelConfigs", "mcpConfigs", "a2a":
		default:
			return nil, fmt.Errorf("%s: Agent %q: unknown key %q under spec.extensions.%s; expected settings, modelConfigs, mcpConfigs or a2a", d.File, d.Name, k, ExtensionKey)
		}
	}

	// The stripped Agent is a shallow copy with a copied spec, so the input
	// document's Body keeps its extensions.
	strippedSpec := make(map[string]any, len(spec))
	for k, v := range spec {
		if k != "extensions" {
			strippedSpec[k] = v
		}
	}
	stripped := d
	stripped.Body = make(map[string]any, len(d.Body))
	for k, v := range d.Body {
		stripped.Body[k] = v
	}
	stripped.Body["spec"] = strippedSpec

	child := func(kind, name string, body map[string]any) Doc {
		return Doc{Kind: kind, Name: name, Project: d.Project, Owner: d.Name, Body: body, File: d.File, Index: d.Index}
	}
	out := []Doc{stripped}
	if v, ok := gw["settings"]; ok {
		out = append(out, child(KindAgentGatewaySettings, d.Name, map[string]any{"spec": deepCopy(v)}))
	}
	for _, list := range []struct{ key, kind, setKind string }{
		{"modelConfigs", KindAgentModelConfig, KindAgentModelConfigSet},
		{"mcpConfigs", KindAgentMcpConfig, KindAgentMcpConfigSet},
	} {
		raw, ok := gw[list.key]
		if !ok {
			continue
		}
		if raw == nil {
			return nil, fmt.Errorf("%s: Agent %q: spec.extensions.%s.%s is empty (null); write [] to remove every config, or leave the key out", d.File, d.Name, ExtensionKey, list.key)
		}
		items, ok := raw.([]any)
		if !ok {
			return nil, fmt.Errorf("%s: Agent %q: %s must be a list", d.File, d.Name, list.key)
		}
		names := []string{}
		for i, it := range items {
			m, _ := it.(map[string]any)
			meta, _ := m["metadata"].(map[string]any)
			name, _ := meta["name"].(string)
			if name == "" {
				return nil, fmt.Errorf("%s: Agent %q: %s[%d] has no metadata.name", d.File, d.Name, list.key, i)
			}
			names = append(names, name)
			out = append(out, child(list.kind, name, map[string]any{
				"apiVersion": APIVersion, "kind": list.kind,
				"metadata": deepCopy(meta), "spec": deepCopy(m["spec"]),
			}))
		}
		out = append(out, child(list.setKind, d.Name, map[string]any{"spec": map[string]any{"names": names}}))
	}
	if v, ok := gw["a2a"]; ok {
		out = append(out, child(KindAgentA2A, d.Name, map[string]any{"spec": deepCopy(v)}))
	}
	return out, nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// deepCopy copies nested maps and lists so expanded bodies never alias the
// input document.
func deepCopy(v any) any {
	switch t := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(t))
		for k, x := range t {
			m[k] = deepCopy(x)
		}
		return m
	case []any:
		s := make([]any, len(t))
		for i, x := range t {
			s[i] = deepCopy(x)
		}
		return s
	}
	return v
}
