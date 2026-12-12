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

package export

import (
	"bytes"
	"sort"

	"gopkg.in/yaml.v3"
)

// topKeys are written first, in this order, so a document reads like the
// ones people write; yaml.v3 would otherwise sort every key alphabetically.
var topKeys = []string{"apiVersion", "kind", "metadata", "spec"}

// Marshal renders docs as one YAML stream with "---" between documents. Each
// document's top-level keys come in the order apiVersion, kind, metadata,
// spec; every nested map keeps sorted keys, so the output is stable.
func Marshal(docs []Doc) ([]byte, error) {
	var buf bytes.Buffer
	for i, d := range docs {
		if i > 0 {
			buf.WriteString("---\n")
		}
		var n yaml.Node
		if err := n.Encode(d); err != nil {
			return nil, err
		}
		orderTop(&n)
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(&n); err != nil {
			return nil, err
		}
		if err := enc.Close(); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}

// orderTop moves the well-known keys of a mapping node to the front.
func orderTop(n *yaml.Node) {
	if n.Kind != yaml.MappingNode {
		return
	}
	type pair struct{ k, v *yaml.Node }
	pairs := make([]pair, 0, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		pairs = append(pairs, pair{n.Content[i], n.Content[i+1]})
	}
	rank := func(k string) int {
		for i, t := range topKeys {
			if t == k {
				return i
			}
		}
		return len(topKeys)
	}
	sort.SliceStable(pairs, func(a, b int) bool { return rank(pairs[a].k.Value) < rank(pairs[b].k.Value) })
	n.Content = n.Content[:0]
	for _, p := range pairs {
		n.Content = append(n.Content, p.k, p.v)
	}
}
