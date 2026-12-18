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
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Read loads every amp-2.x document under paths (files or directories,
// walked recursively in lexical order). Documents with another apiVersion are
// skipped, and so is a file that does not parse unless it names our
// apiVersion or has already yielded an amp document. It fails on malformed amp YAML and on documents whose owner
// cannot be determined, so nothing is sent to the server on a bad input.
func Read(paths []string) ([]Doc, error) {
	var files []string
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", p, err)
		}
		if !info.IsDir() {
			files = append(files, p)
			continue
		}
		err = filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && isYAMLFile(path) {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("walking %s: %w", p, err)
		}
	}

	var docs []Doc
	for _, f := range files {
		fileDocs, err := readFile(f)
		if err != nil {
			return nil, err
		}
		docs = append(docs, fileDocs...)
	}
	if err := assignScopeOwners(docs); err != nil {
		return nil, err
	}
	return docs, nil
}

func isYAMLFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".yaml", ".yml":
		return true
	}
	return false
}

// readFile decodes every document in one file.
func readFile(path string) ([]Doc, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var docs []Doc
	for i := 0; ; i++ {
		// Decode into any so a file that holds a list or a scalar (a
		// values file, a CI config) is skipped like any non-amp document;
		// only malformed YAML is an error.
		var raw any
		if err := dec.Decode(&raw); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			// A file that does not parse and never names our apiVersion is
			// someone else's (a Helm template is not YAML until rendered),
			// so it is skipped rather than failing a walk of the repository.
			// Once it has yielded an amp document it is ours, however the
			// apiVersion was spelled, and skipping it would drop that document.
			if len(docs) == 0 && !bytes.Contains(data, []byte(APIVersion)) {
				return nil, nil
			}
			return nil, fmt.Errorf("%s: document %d: %w", path, i, err)
		}
		body, ok := raw.(map[string]any)
		if ok && body["apiVersion"] == retiredAPIVersion {
			return nil, fmt.Errorf("%s: document %d uses the retired apiVersion %s; change it to %s and the annotation keys to %s and %s",
				path, i, retiredAPIVersion, APIVersion, AnnotationProject, AnnotationAgent)
		}
		if !ok || body["apiVersion"] != APIVersion {
			continue
		}
		kind, _ := body["kind"].(string)
		meta, _ := body["metadata"].(map[string]any)
		name, _ := meta["name"].(string)
		ann, _ := meta["annotations"].(map[string]any)
		project, _ := ann[AnnotationProject].(string)
		owner, _ := ann[AnnotationAgent].(string)
		// An McpProxy's Owner is the McpServer whose spec.mcpProxy expanded it, never something a file declares.
		if kind == KindMcpProxy {
			owner = ""
		}
		docs = append(docs, Doc{
			Kind: kind, Name: name, Project: project, Owner: owner,
			Body: body, File: path, Index: i,
		})
	}
	if err := refuseAgentOwned(path, docs); err != nil {
		return docs, err
	}
	return docs, refuseProviderGatewayConfig(path, docs)
}

// refuseProviderGatewayConfig rejects a gateway config written as its own
// file: an LLM provider, model endpoint or Model is one document whose gateway
// config lives in its spec.
func refuseProviderGatewayConfig(path string, docs []Doc) error {
	for _, d := range docs {
		for parent, gc := range GatewayConfigKinds {
			if d.Kind == gc {
				return fmt.Errorf("%s: %s %q cannot be a separate document; put the gateway config under the %s's spec.gatewayConfig",
					path, d.Kind, d.Name, parent)
			}
		}
	}
	return nil
}

// extensionKeys maps each agent-owned kind to the Agent spec key that
// replaces it, so the refusal tells the user where the document belongs.
var extensionKeys = map[string]string{
	KindAgentModelConfig:     "modelConfigs",
	KindAgentMcpConfig:       "mcpConfigs",
	KindAgentA2A:             "a2a",
	KindAgentGatewaySettings: "settings",
	KindAgentModelConfigSet:  "modelConfigs",
	KindAgentMcpConfigSet:    "mcpConfigs",
}

var extensionNouns = map[string]string{
	"modelConfigs": "model configs",
	"mcpConfigs":   "MCP configs",
	"a2a":          "A2A settings",
	"settings":     "gateway settings",
}

// refuseAgentOwned rejects agent-owned kinds written as files: an agent is one
// Agent document whose AI Gateway parts live directly in its spec.
func refuseAgentOwned(path string, docs []Doc) error {
	for _, d := range docs {
		if !AgentOwned(d.Kind) {
			continue
		}
		key := extensionKeys[d.Kind]
		return fmt.Errorf("%s: %s %q cannot be a separate document; put %s under the Agent's spec.%s",
			path, d.Kind, d.Name, extensionNouns[key], key)
	}
	return nil
}

// DeclaresMcpProxy reports whether d writes an MCP proxy: an McpProxy, or an
// McpServer whose spec.mcpProxy declares the proxy fronting it, named after it.
func DeclaresMcpProxy(d Doc) bool {
	switch d.Kind {
	case KindMcpProxy:
		return true
	case KindMcpServer:
		spec, _ := d.Body["spec"].(map[string]any)
		_, ok := spec["mcpProxy"]
		return ok
	}
	return false
}

// assignScopeOwners sets each McpProxyScope's Owner to the MCP proxy written in
// the same directory (an McpProxy, or an McpServer's spec.mcpProxy), since
// scopes are written beside the proxy they belong to.
func assignScopeOwners(docs []Doc) error {
	proxies := map[string]string{}
	for _, d := range docs {
		if !DeclaresMcpProxy(d) {
			continue
		}
		dir := filepath.Dir(d.File)
		if prev, ok := proxies[dir]; ok && prev != d.Name {
			return fmt.Errorf("%s: more than one MCP proxy (%q and %q) in directory %s", d.File, prev, d.Name, dir)
		}
		proxies[dir] = d.Name
	}
	for i := range docs {
		d := &docs[i]
		if d.Kind != KindMcpProxyScope {
			continue
		}
		owner, ok := proxies[filepath.Dir(d.File)]
		if !ok {
			return fmt.Errorf("%s: McpProxyScope %q has no MCP proxy in the same directory (an McpProxy, or an McpServer with spec.mcpProxy)", d.File, d.Name)
		}
		d.Owner = owner
	}
	return nil
}
