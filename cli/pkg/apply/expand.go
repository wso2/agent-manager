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
)

// Expand turns each Agent document's spec.settings, spec.modelConfigs,
// spec.mcpConfigs and spec.a2a, the spec.gatewayConfig of each LlmProvider,
// ModelEndpoint and Model document, and each McpServer document's spec.mcpProxy, into the internal documents the per-kind handlers
// serve, so an agent or provider stays one document for the user. Those keys
// are removed from the body, which is all the server's resource API sees.
// It runs after Resolve and before Validate, copies rather than mutates its
// input, and reports every problem together.
func Expand(docs []Doc) ([]Doc, error) { return expand(docs, false) }

// ExpandIdentity expands docs for delete, which reads only each document's
// kind, name and project. Spec problems that Expand refuses (a null or
// malformed config list, an unnamed config, a null gatewayConfig) are skipped
// instead, while every config the Agent names is still produced.
func ExpandIdentity(docs []Doc) ([]Doc, error) { return expand(docs, true) }

func expand(docs []Doc, identity bool) ([]Doc, error) {
	var out []Doc
	var errs []error
	for _, d := range docs {
		var expanded []Doc
		var err error
		switch d.Kind {
		case KindAgent:
			expanded, err = expandAgent(d, identity)
		case KindLlmProvider, KindModelEndpoint, KindModel:
			expanded, err = expandGatewayConfig(d, identity)
		case KindMcpServer:
			expanded, err = expandServer(d, identity)
		default:
			out = append(out, d)
			continue
		}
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

// gatewayKeys are the Agent spec keys apply handles itself; the server's
// agent API never sees them.
var gatewayKeys = map[string]bool{"settings": true, "modelConfigs": true, "mcpConfigs": true, "a2a": true, "a2aProxy": true}

func expandAgent(d Doc, identity bool) ([]Doc, error) {
	spec, _ := d.Body["spec"].(map[string]any)
	// The stripped Agent is a shallow copy with a copied spec, so the input
	// document's Body keeps its gateway keys.
	strippedSpec := make(map[string]any, len(spec))
	for k, v := range spec {
		if !gatewayKeys[k] {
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
	if v, ok := spec["settings"]; ok {
		out = append(out, child(KindAgentGatewaySettings, d.Name, map[string]any{"spec": deepCopy(v)}))
	}
	for _, list := range []struct{ key, kind, setKind string }{
		{"modelConfigs", KindAgentModelConfig, KindAgentModelConfigSet},
		{"mcpConfigs", KindAgentMcpConfig, KindAgentMcpConfigSet},
	} {
		raw, ok := spec[list.key]
		if !ok {
			continue
		}
		if _, isList := raw.([]any); identity && !isList {
			continue
		}
		if raw == nil {
			return nil, fmt.Errorf("%s: Agent %q: spec.%s is empty (null); write [] to remove every config, or leave the key out", d.File, d.Name, list.key)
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
			if name == "" && identity {
				continue
			}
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
	a2a, err := agentA2ASpec(d, spec)
	if err != nil && identity {
		// A delete reads only the agent's identity: it removes the proxy and card whatever the file's A2A spec says.
		a2a, err = map[string]any{}, nil
		if _, ok := spec["a2a"]; !ok {
			a2a = nil
		}
	}
	if err != nil {
		return nil, err
	}
	if a2a != nil {
		out = append(out, child(KindAgentA2A, d.Name, map[string]any{"spec": a2a}))
	}
	return out, nil
}

// agentA2ASpec joins spec.a2a (the card source) and spec.a2aProxy (the gateway proxy) into the one internal
// document that writes them, as the server orders the two: proxy under spec.proxy, as the A2aProxy spec.
// No spec.a2a leaves both alone; spec.a2a without spec.a2aProxy makes the agent direct.
func agentA2ASpec(d Doc, spec map[string]any) (map[string]any, error) {
	raw, hasA2A := spec["a2a"]
	rawProxy, hasProxy := spec["a2aProxy"]
	if !hasA2A {
		if hasProxy {
			return nil, fmt.Errorf("%s: Agent %q: spec.a2aProxy needs spec.a2a.cardUrl, the card the gateway proxies", d.File, d.Name)
		}
		return nil, nil
	}
	a2a, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: Agent %q: spec.a2a must be a mapping", d.File, d.Name)
	}
	if _, old := a2a["proxy"]; old {
		return nil, fmt.Errorf("%s: Agent %q: spec.a2a.proxy is now spec.a2aProxy, and its upstreamAuth is spec.a2aProxy.spec.upstream.auth",
			d.File, d.Name)
	}
	out, _ := deepCopy(a2a).(map[string]any)
	if !hasProxy {
		return out, nil
	}
	proxy, err := a2aProxySpec(d, rawProxy)
	if err != nil {
		return nil, err
	}
	out["proxy"] = proxy
	return out, nil
}

// a2aProxySpec is the spec of the file's spec.a2aProxy; empty for a bare key, which proxies without upstream auth.
// The proxy is named after its agent, so the file gives only its spec.
func a2aProxySpec(d Doc, raw any) (map[string]any, error) {
	if raw == nil {
		return map[string]any{}, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: Agent %q: spec.a2aProxy must be a mapping", d.File, d.Name)
	}
	for k := range m {
		if k != "spec" {
			return nil, fmt.Errorf("%s: Agent %q: spec.a2aProxy.%s is not allowed; the proxy takes its name and project from the agent",
				d.File, d.Name, k)
		}
	}
	if m["spec"] == nil {
		return map[string]any{}, nil
	}
	ps, ok := m["spec"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: Agent %q: spec.a2aProxy.spec must be a mapping", d.File, d.Name)
	}
	if agent, set := ps["agent"]; set && agent != d.Name {
		return nil, fmt.Errorf("%s: Agent %q: spec.a2aProxy.spec.agent must be the agent's own name", d.File, d.Name)
	}
	out, _ := deepCopy(ps).(map[string]any)
	return out, nil
}

// GatewayConfigKinds maps each kind whose AI Gateway settings sit in its
// spec.gatewayConfig to the internal kind Expand moves them into.
var GatewayConfigKinds = map[string]string{
	KindLlmProvider:   KindLlmProviderGatewayConfig,
	KindModelEndpoint: KindModelEndpointGatewayConfig,
	KindModel:         KindModelGatewayConfig,
}

// expandGatewayConfig moves spec.gatewayConfig out of an LlmProvider,
// ModelEndpoint or Model into its own internal document, because the server
// serves it from a separate route. Absent leaves the resource's gateway
// settings alone; null or a non-mapping is refused so a typo cannot silently
// skip or wipe them.
func expandGatewayConfig(d Doc, identity bool) ([]Doc, error) {
	gcKind := GatewayConfigKinds[d.Kind]
	spec, _ := d.Body["spec"].(map[string]any)
	raw, ok := spec["gatewayConfig"]
	if _, isMap := raw.(map[string]any); !ok || (identity && !isMap) {
		return []Doc{d}, nil
	}
	if raw == nil {
		return nil, fmt.Errorf("%s: %s %q: spec.gatewayConfig is empty (null); give its settings, or leave the key out", d.File, d.Kind, d.Name)
	}
	cfg, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: %s %q: spec.gatewayConfig must be a mapping", d.File, d.Kind, d.Name)
	}
	strippedSpec := make(map[string]any, len(spec))
	for k, v := range spec {
		if k != "gatewayConfig" {
			strippedSpec[k] = v
		}
	}
	stripped := d
	stripped.Body = make(map[string]any, len(d.Body))
	for k, v := range d.Body {
		stripped.Body[k] = v
	}
	stripped.Body["spec"] = strippedSpec
	gc := Doc{Kind: gcKind, Name: d.Name, Project: d.Project, File: d.File, Index: d.Index,
		Body: map[string]any{
			"apiVersion": APIVersion, "kind": gcKind,
			"metadata": map[string]any{"name": d.Name}, "spec": deepCopy(cfg),
		}}
	return []Doc{stripped, gc}, nil
}

// expandServer moves spec.mcpProxy out of an McpServer into the McpProxy
// document that fronts it. The proxy is named after its server and lives where
// the server does, so the file gives only its spec, and spec.mcpServer is
// filled in. The display name defaults to the server's. Absent writes no proxy.
// A delete writes none either: deleting the server deletes its proxy, which the
// server refuses to delete on its own.
func expandServer(d Doc, identity bool) ([]Doc, error) {
	spec, _ := d.Body["spec"].(map[string]any)
	raw, ok := spec["mcpProxy"]
	if !ok {
		return []Doc{d}, nil
	}
	strippedSpec := make(map[string]any, len(spec))
	for k, v := range spec {
		if k != "mcpProxy" {
			strippedSpec[k] = v
		}
	}
	stripped := d
	stripped.Body = make(map[string]any, len(d.Body))
	for k, v := range d.Body {
		stripped.Body[k] = v
	}
	stripped.Body["spec"] = strippedSpec
	if identity {
		return []Doc{stripped}, nil
	}
	ps, err := serverProxySpec(d, raw)
	if err != nil {
		return nil, err
	}
	ps["mcpServer"] = d.Name
	if _, set := ps["displayName"]; !set {
		if name, ok := spec["displayName"]; ok {
			ps["displayName"] = name
		}
	}
	meta := map[string]any{"name": d.Name}
	if d.Project != "" {
		meta["annotations"] = map[string]any{AnnotationProject: d.Project}
	}
	proxy := Doc{Kind: KindMcpProxy, Name: d.Name, Project: d.Project, Owner: d.Name, File: d.File, Index: d.Index,
		Body: map[string]any{"apiVersion": APIVersion, "kind": KindMcpProxy, "metadata": meta, "spec": ps}}
	return []Doc{stripped, proxy}, nil
}

// serverProxySpec is a copy of the spec of the file's spec.mcpProxy; empty for
// a bare key or a bare spec.
func serverProxySpec(d Doc, raw any) (map[string]any, error) {
	if raw == nil {
		return map[string]any{}, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: McpServer %q: spec.mcpProxy must be a mapping", d.File, d.Name)
	}
	for k := range m {
		if k != "spec" {
			return nil, fmt.Errorf("%s: McpServer %q: spec.mcpProxy.%s is not allowed; the proxy takes its name and project from the server",
				d.File, d.Name, k)
		}
	}
	if m["spec"] == nil {
		return map[string]any{}, nil
	}
	ps, ok := m["spec"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: McpServer %q: spec.mcpProxy.spec must be a mapping", d.File, d.Name)
	}
	if s, set := ps["mcpServer"]; set && s != d.Name {
		return nil, fmt.Errorf("%s: McpServer %q: spec.mcpProxy.spec.mcpServer must be the server's own name", d.File, d.Name)
	}
	if _, set := ps["upstream"]; set {
		return nil, fmt.Errorf("%s: McpServer %q: spec.mcpProxy.spec.upstream is not allowed; the proxy calls the server's upstream", d.File, d.Name)
	}
	out, _ := deepCopy(ps).(map[string]any)
	return out, nil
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
