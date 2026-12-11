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
// skipped. It fails on malformed YAML and on documents whose owner cannot be
// determined, so nothing is sent to the server on a bad input.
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

// readFile decodes every document in one file and resolves agent ownership.
func readFile(path string) ([]Doc, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var docs []Doc
	for i := 0; ; i++ {
		var body map[string]any
		if err := dec.Decode(&body); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("%s: document %d: %w", path, i, err)
		}
		if body == nil || body["apiVersion"] != APIVersion {
			continue
		}
		kind, _ := body["kind"].(string)
		meta, _ := body["metadata"].(map[string]any)
		name, _ := meta["name"].(string)
		ann, _ := meta["annotations"].(map[string]any)
		project, _ := ann[AnnotationProject].(string)
		owner, _ := ann[AnnotationAgent].(string)
		docs = append(docs, Doc{
			Kind: kind, Name: name, Project: project, Owner: owner,
			Body: body, File: path, Index: i,
		})
	}
	return docs, resolveAgentOwned(path, docs)
}

// resolveAgentOwned fills Owner and Project of agent-owned documents from the
// single Agent in the same file, and rejects annotations that contradict it.
func resolveAgentOwned(path string, docs []Doc) error {
	var agent *Doc
	owned := false
	for i := range docs {
		if AgentOwned(docs[i].Kind) {
			owned = true
		}
		if docs[i].Kind != KindAgent {
			continue
		}
		if agent != nil && owned {
			return fmt.Errorf("%s: more than one Agent (%q and %q) in a file with agent-owned documents; split them into separate files", path, agent.Name, docs[i].Name)
		}
		if agent == nil {
			agent = &docs[i]
		}
	}
	for i := range docs {
		d := &docs[i]
		if !AgentOwned(d.Kind) {
			continue
		}
		if agent == nil {
			if d.Owner == "" {
				return fmt.Errorf("%s: %s %q has no %s annotation and the file has no Agent to inherit from", path, d.Kind, d.Name, AnnotationAgent)
			}
			continue
		}
		if d.Owner != "" && d.Owner != agent.Name {
			return fmt.Errorf("%s: %s %q is annotated for agent %q but the Agent in this file is %q", path, d.Kind, d.Name, d.Owner, agent.Name)
		}
		if d.Project != "" && agent.Project != "" && d.Project != agent.Project {
			return fmt.Errorf("%s: %s %q is annotated for project %q but the Agent in this file is in project %q", path, d.Kind, d.Name, d.Project, agent.Project)
		}
		d.Owner = agent.Name
		if d.Project == "" {
			d.Project = agent.Project
		}
	}
	return nil
}

// assignScopeOwners sets each McpProxyScope's Owner to the McpProxy in the
// same directory, since scopes are written beside the proxy they belong to.
func assignScopeOwners(docs []Doc) error {
	proxies := map[string]string{}
	for _, d := range docs {
		if d.Kind != KindMcpProxy {
			continue
		}
		dir := filepath.Dir(d.File)
		if prev, ok := proxies[dir]; ok && prev != d.Name {
			return fmt.Errorf("%s: more than one McpProxy (%q and %q) in directory %s", d.File, prev, d.Name, dir)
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
			return fmt.Errorf("%s: McpProxyScope %q has no McpProxy in the same directory", d.File, d.Name)
		}
		d.Owner = owner
	}
	return nil
}
