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

package gwsvc

import (
	"encoding/json"
	"strings"
)

// importUpstream is a pushed upstream with its reference resolved: where it is, and how it is secured.
type importUpstream struct {
	URL     string
	TLS     json.RawMessage
	Timeout json.RawMessage
}

// resolveImportUpstream reads the upstream at upstreamPath in the pushed configuration, such as "spec", "upstream".
// A url is used as it is; a ref names an entry of spec.upstreamDefinitions, whose first upstream and base path give
// the url, and whose tls and timeout are returned.
func resolveImportUpstream(cfg json.RawMessage, upstreamPath ...string) (importUpstream, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(cfg, &root); err != nil {
		return importUpstream{}, newItemError("configuration is not a JSON object")
	}
	node, err := descend(root, upstreamPath)
	if err != nil {
		return importUpstream{}, err
	}
	var up struct {
		URL string `json:"url"`
		Ref string `json:"ref"`
	}
	if err := json.Unmarshal(node, &up); err != nil {
		return importUpstream{}, newItemError("upstream is not a JSON object")
	}
	if up.URL != "" {
		return importUpstream{URL: up.URL}, nil
	}
	if up.Ref == "" {
		return importUpstream{}, newItemError("upstream has no url or ref")
	}

	spec, err := descend(root, []string{"spec"})
	if err != nil {
		return importUpstream{}, err
	}
	var defs struct {
		Definitions []struct {
			Name      string `json:"name"`
			BasePath  string `json:"basePath"`
			Upstreams []struct {
				URL string `json:"url"`
			} `json:"upstreams"`
			TLS     json.RawMessage `json:"tls"`
			Timeout json.RawMessage `json:"timeout"`
		} `json:"upstreamDefinitions"`
	}
	if err := json.Unmarshal(spec, &defs); err != nil {
		return importUpstream{}, newItemError("upstreamDefinitions is malformed")
	}
	for _, d := range defs.Definitions {
		if d.Name != up.Ref {
			continue
		}
		if len(d.Upstreams) == 0 || d.Upstreams[0].URL == "" {
			return importUpstream{}, newItemError("upstream %q has no url", up.Ref)
		}
		return importUpstream{
			URL: joinBasePath(d.Upstreams[0].URL, d.BasePath), TLS: d.TLS, Timeout: d.Timeout,
		}, nil
	}
	return importUpstream{}, newItemError(msgUpstreamUndefined, up.Ref)
}

// descend follows path through nested JSON objects.
func descend(node map[string]json.RawMessage, path []string) (json.RawMessage, error) {
	cur := node
	var raw json.RawMessage
	for i, key := range path {
		v, ok := cur[key]
		if !ok {
			return nil, newItemError("configuration has no %s", strings.Join(path[:i+1], "."))
		}
		raw = v
		if i < len(path)-1 {
			cur = nil
			if err := json.Unmarshal(v, &cur); err != nil {
				return nil, newItemError("%s is not an object", strings.Join(path[:i+1], "."))
			}
		}
	}
	return raw, nil
}

// joinBasePath appends basePath to url with exactly one slash between them; an empty basePath leaves url as it is.
func joinBasePath(url, basePath string) string {
	if basePath == "" {
		return url
	}
	return strings.TrimRight(url, "/") + "/" + strings.TrimLeft(basePath, "/")
}
