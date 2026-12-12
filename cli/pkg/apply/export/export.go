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

// Package export reads resources from the Agent Manager API and composes the
// documents `amctl apply -f` reads, so a resource can be written to a file and
// applied back (to the same server or another) with no edits. A document keeps
// only what apply sends: server-assigned identity, timestamps and observed
// status are dropped, and every secret becomes a ${env:CHOREO_AM_*}
// placeholder because the server never returns one. The package sits beside
// pkg/apply, imports nothing from the command layer, and returns plain maps so
// callers choose how to render them.
package export

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/apply/internal/apiutil"
)

// Doc is one apply document in the generic form apply.Read produces.
type Doc = map[string]any

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// Placeholder returns the ${env:} reference that stands for a secret of the
// resource with the given handle. The variable name is derived, not chosen:
// CHOREO_AM_<HANDLE>_<PART>, uppercased with every non-alphanumeric as "_", so
// a user can predict it and `init` and `export` agree on it.
func Placeholder(handle, part string) string {
	name := handle
	if part != "" {
		name += "_" + part
	}
	return "${env:CHOREO_AM_" + strings.ToUpper(nonAlnum.ReplaceAllString(name, "_")) + "}"
}

// document converts a typed server response into a Doc and strips what apply
// never sends: the server-assigned uid and creationTimestamp, any generation,
// and status. The project annotation is kept only when project is set (the
// resource lives in a project); org-level resources never carry it. An
// annotations map left empty is removed.
func document(v any, project string) (Doc, error) {
	d, err := apiutil.ToMap(v)
	if err != nil {
		return nil, err
	}
	delete(d, "status")
	meta, _ := d["metadata"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
	}
	for _, k := range []string{"uid", "creationTimestamp", "generation"} {
		delete(meta, k)
	}
	ann, _ := meta["annotations"].(map[string]any)
	delete(ann, apply.AnnotationProject)
	if project != "" {
		if ann == nil {
			ann = map[string]any{}
		}
		ann[apply.AnnotationProject] = project
	}
	if len(ann) == 0 {
		delete(meta, "annotations")
	} else {
		meta["annotations"] = ann
	}
	d["metadata"] = meta
	return d, nil
}

// specOf returns d's spec, creating it when absent so callers can set keys.
func specOf(d Doc) map[string]any {
	s, ok := d["spec"].(map[string]any)
	if !ok {
		s = map[string]any{}
		d["spec"] = s
	}
	return s
}

// Result is what an exporter returns: the documents, the environment variables
// their placeholders refer to (so a command can list what the user must set),
// and warnings about parts that could not be exported.
type Result struct {
	// Docs are the documents, in the order they should be written.
	Docs []Doc
	// Placeholders are the variable names (without ${env:}) the documents
	// reference, sorted.
	Placeholders []string
	// Warnings describe parts left out, such as AI Gateway parts on a
	// deployment where that module is off.
	Warnings []string
}

// collector gathers placeholder names while a document is built.
type collector struct{ names map[string]bool }

func newCollector() *collector { return &collector{names: map[string]bool{}} }

// ref records a variable and returns its ${env:} reference.
func (c *collector) ref(handle, part string) string {
	p := Placeholder(handle, part)
	c.names[strings.TrimSuffix(strings.TrimPrefix(p, "${env:"), "}")] = true
	return p
}

// sorted returns the recorded names.
func (c *collector) sorted() []string {
	out := make([]string, 0, len(c.names))
	for n := range c.names {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// redactAuth replaces the secret of the auth block inside endpoint with a
// placeholder. The server returns the value only as ***REDACTED***, so it
// cannot be recovered whatever it was; a plain value (a server that leaked
// one) is replaced the same way so a secret is never printed. A block whose
// type is neither empty nor "none" gets the placeholder even when the server
// omitted the value, because apply needs one to set the credential.
func redactAuth(endpoint any, c *collector, handle, part string) bool {
	ep, _ := endpoint.(map[string]any)
	auth, _ := ep["auth"].(map[string]any)
	if auth == nil {
		return false
	}
	typ, _ := auth["type"].(string)
	v, _ := auth["value"].(string)
	if v == "" && (typ == "" || typ == "none") {
		return false
	}
	auth["value"] = c.ref(handle, part)
	return true
}

// secretWords mark a policy parameter name as holding a credential. "auth"
// covers authorization and "bearer" a bearer token.
var secretWords = []string{"secret", "key", "token", "password", "credential", "auth", "bearer"}

// notSecretSuffixes and notSecretWords exclude names that merely point at a
// credential or a field: "apiKeyHeader" names the header the key travels in,
// "jsonPath" where to find a value, "keywords" is a word list. Judgement call:
// a false negative leaks a secret, a false positive only adds a variable, so
// the exclusions are kept narrow.
var (
	notSecretSuffixes = []string{"header", "headers", "name", "jsonpath", "path", "field", "prefix"}
	notSecretWords    = []string{"keyword"}
)

func secretParam(name string) bool {
	l := strings.ToLower(name)
	for _, w := range notSecretWords {
		if strings.Contains(l, w) {
			return false
		}
	}
	for _, sfx := range notSecretSuffixes {
		if strings.HasSuffix(l, sfx) {
			return false
		}
	}
	for _, w := range secretWords {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

// secretValue reports whether a string is a credential by its form, whatever
// key holds it: an HTTP authorization value with the Bearer or Basic scheme.
func secretValue(v string) bool {
	l := strings.ToLower(v)
	return strings.HasPrefix(l, "bearer ") || strings.HasPrefix(l, "basic ")
}

// scrubPolicies replaces the credentials in the params of every policy in
// list (the value of a "policies" key) with placeholders. Policies carry
// their params under paths[].params (LLM providers and agent configs) or
// directly under params (MCP proxy endpoints); both are scrubbed. The server
// does not redact policy params, so a guardrail's API key would otherwise be
// printed. Variables are CHOREO_AM_<owner>_<policy>_<param>.
func scrubPolicies(list any, owner string, c *collector) {
	policies, _ := list.([]any)
	for _, pol := range policies {
		pm, _ := pol.(map[string]any)
		pname, _ := pm["name"].(string)
		if params, ok := pm["params"].(map[string]any); ok {
			scrubParams(params, owner+"_"+pname, c)
		}
		paths, _ := pm["paths"].([]any)
		for _, path := range paths {
			pathm, _ := path.(map[string]any)
			if params, ok := pathm["params"].(map[string]any); ok {
				scrubParams(params, owner+"_"+pname, c)
			}
		}
	}
}

// scrubParams replaces every credential in m with a placeholder. The policy
// param schema is free-form, so the rule is conservative (a false positive
// only adds a variable; a false negative prints a secret). A string is a
// credential when its key is a secret name (secretParam), or when its value
// has the Bearer or Basic scheme whatever its key. A header-shaped object,
// {name: <header>, value: <v>}, has its value scrubbed when the header's name
// is a secret name (Authorization, X-Api-Key); the header name is kept.
func scrubParams(m map[string]any, prefix string, c *collector) {
	if hdr, ok := m["name"].(string); ok && secretParam(hdr) {
		if v, ok := m["value"].(string); ok && v != "" {
			m["value"] = c.unique(prefix, hdr)
		}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch t := m[k].(type) {
		case string:
			if t != "" && !isPlaceholder(t) && (secretParam(k) || secretValue(t)) {
				m[k] = c.unique(prefix, k)
			}
		case []any:
			for i, e := range t {
				switch et := e.(type) {
				case string:
					if et != "" && !isPlaceholder(et) && (secretParam(k) || secretValue(et)) {
						t[i] = c.unique(prefix, k)
					}
				case map[string]any:
					scrubParams(et, prefix, c)
				}
			}
		case map[string]any:
			scrubParams(t, prefix, c)
		}
	}
}

// isPlaceholder reports whether v is a reference this package wrote.
func isPlaceholder(v string) bool {
	return strings.HasPrefix(v, "${env:CHOREO_AM_") && strings.HasSuffix(v, "}")
}

// unique returns a reference for prefix+param, numbered when any placeholder
// of the document already uses the name (the upstream credentials included),
// so two credentials never share one variable. scrubParams walks keys in
// sorted order so the numbering is stable.
func (c *collector) unique(prefix, param string) string {
	base := prefix + "_" + param
	name := base
	for n := 2; c.names[varName(name)]; n++ {
		name = fmt.Sprintf("%s_%d", base, n)
	}
	return c.ref(name, "")
}

// varName is the variable name (without ${env:}) Placeholder derives.
func varName(handle string) string {
	return strings.TrimSuffix(strings.TrimPrefix(Placeholder(handle, ""), "${env:"), "}")
}

// disabledWarning is the warning for module-owned parts a 501 made unreadable.
func disabledWarning(parts []string) string {
	return "AI Gateway is disabled; " + strings.Join(parts, ", ") + " were not exported"
}
