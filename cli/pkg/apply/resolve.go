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
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// envPrefix restricts ${env:} to variables meant for amctl so a shared
// document cannot exfiltrate unrelated secrets such as cloud credentials.
const envPrefix = "CHOREO_AM_"

// minSecretLen is the shortest substituted value scrubbed from error text.
// Short credentials exist (a five-character key is still a key), so the bar
// is low; but a one- to three-character value ("1", "on", "yes") occurs in
// ordinary words and numbers, and replacing it everywhere would garble
// unrelated output without protecting anything.
const minSecretLen = 4

var refPattern = regexp.MustCompile(`\$\{(env|file):([^}]*)\}`)

// ResolveOptions configures reference substitution and placement defaults.
type ResolveOptions struct {
	// Env looks up ${env:NAME} values; nil means no variables are set.
	Env Lookup
	// DefaultProject fills the project of agent documents that name none.
	DefaultProject string
	// ProjectFlag is --project as given on the command line, empty when the
	// default came from the linked project. An agent document whose
	// annotation names another project keeps it, and the row says the flag
	// was ignored.
	ProjectFlag string
	// Roots are the -f paths. A ${file:} reference must stay inside one of
	// them (a file root counts as its directory); with none, inside the
	// referencing document's own directory.
	Roots []string
	// NoSubstitute substitutes references in the identity only (the
	// document's name and project annotation, and the names of an Agent's
	// configs) and leaves the rest untouched, for callers
	// (delete) that read only kind, name and project, so a missing secret in
	// the spec never blocks them.
	NoSubstitute bool
}

// Resolve substitutes ${env:} and ${file:} references in every string of
// Body in place, copies the substituted name and annotations back to the
// document's identity, and fills each agent document's missing project from
// DefaultProject. Every reference problem is collected into one error so a
// user can fix them all in one pass, before any request is sent.
func Resolve(docs []Doc, o ResolveOptions) error {
	roots := make([]string, 0, len(o.Roots))
	for _, r := range o.Roots {
		if info, err := os.Stat(r); err == nil && !info.IsDir() {
			r = filepath.Dir(r)
		}
		roots = append(roots, canonical(r))
	}

	var errs []error
	// Directory -> substituted MCP proxy name. A scope belongs to the proxy in
	// its own directory (see assignScopeOwners), so two folders that write
	// the proxy name the same way keep their own owners.
	renamed := map[string]string{}
	for i := range docs {
		d := &docs[i]
		r := &resolver{doc: d, env: o.Env, roots: roots}
		if o.NoSubstitute {
			r.identity(d.Body)
		} else {
			for k, v := range d.Body {
				d.Body[k] = r.walk(v)
			}
		}
		d.Secrets = append(d.Secrets, r.secrets...)
		for _, e := range r.errs {
			errs = append(errs, fmt.Errorf("%s (%s %q): %w", d.File, d.Kind, d.Name, e))
		}
		before := d.Name
		identityFromBody(d)
		if DeclaresMcpProxy(*d) && d.Name != before {
			renamed[filepath.Dir(d.File)] = d.Name
		}
		if d.Kind == KindAgent || AgentOwned(d.Kind) {
			if d.Project == "" {
				d.Project = o.DefaultProject
			} else if o.ProjectFlag != "" && d.Project != o.ProjectFlag {
				d.Note = fmt.Sprintf("project %q from the annotation; --project %q ignored", d.Project, o.ProjectFlag)
			}
		}
	}
	// A scope's owner is the name of the proxy beside it, as written.
	for i := range docs {
		if n, ok := renamed[filepath.Dir(docs[i].File)]; ok && docs[i].Kind == KindMcpProxyScope {
			docs[i].Owner = n
		}
	}
	return errors.Join(errs...)
}

// identityFromBody copies metadata.name and the project and agent annotations
// from the (now substituted) body to the document, so lookups use the values
// and not the ${...} text Read saw. A missing annotation keeps what the
// document already has.
func identityFromBody(d *Doc) {
	meta, _ := d.Body["metadata"].(map[string]any)
	if name, ok := meta["name"].(string); ok {
		d.Name = name
	}
	ann, _ := meta["annotations"].(map[string]any)
	if p, _ := ann[AnnotationProject].(string); p != "" {
		d.Project = p
	}
	if o, _ := ann[AnnotationAgent].(string); o != "" && d.Kind != KindMcpProxyScope && d.Kind != KindMcpProxy {
		d.Owner = o
	}
}

type resolver struct {
	doc   *Doc
	env   Lookup
	roots []string
	errs  []error
	// secrets are the substituted values worth scrubbing from errors.
	secrets []string
}

// identity substitutes only what delete addresses resources by: the
// document's name and project annotation, and the name of each config an
// Agent lists. Every other annotation and spec value is left as written.
func (r *resolver) identity(body map[string]any) {
	r.name(body)
	meta, _ := body["metadata"].(map[string]any)
	if ann, ok := meta["annotations"].(map[string]any); ok {
		if p, ok := ann[AnnotationProject].(string); ok {
			ann[AnnotationProject] = r.expand(p)
		}
	}
	spec, _ := body["spec"].(map[string]any)
	for _, key := range []string{"modelConfigs", "mcpConfigs"} {
		items, _ := spec[key].([]any)
		for _, it := range items {
			if m, ok := it.(map[string]any); ok {
				r.name(m)
			}
		}
	}
}

func (r *resolver) name(body map[string]any) {
	meta, _ := body["metadata"].(map[string]any)
	if n, ok := meta["name"].(string); ok {
		meta["name"] = r.expand(n)
	}
}

func (r *resolver) walk(v any) any {
	switch t := v.(type) {
	case string:
		return r.expand(t)
	case map[string]any:
		for k, e := range t {
			t[k] = r.walk(e)
		}
		return t
	case []any:
		for i, e := range t {
			t[i] = r.walk(e)
		}
		return t
	}
	return v
}

func (r *resolver) expand(s string) string {
	return refPattern.ReplaceAllStringFunc(s, func(m string) string {
		sub := refPattern.FindStringSubmatch(m)
		var out string
		var err error
		if sub[1] == "env" {
			out, err = r.lookupEnv(sub[2])
		} else {
			out, err = r.readFile(sub[2])
		}
		if err != nil {
			r.errs = append(r.errs, err)
			return m
		}
		if len(out) >= minSecretLen {
			r.secrets = append(r.secrets, out)
		}
		return out
	})
}

func (r *resolver) lookupEnv(name string) (string, error) {
	if !strings.HasPrefix(name, envPrefix) {
		return "", fmt.Errorf("${env:%s}: only variables starting with %s may be referenced", name, envPrefix)
	}
	if r.env != nil {
		if v, ok := r.env(name); ok {
			return v, nil
		}
	}
	return "", fmt.Errorf("${env:%s}: variable is not set", name)
}

func (r *resolver) readFile(ref string) (string, error) {
	dir := filepath.Dir(r.doc.File)
	path := ref
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	roots := r.roots
	if len(roots) == 0 {
		roots = []string{canonical(dir)}
	}
	real := canonical(path)
	inside := false
	for _, root := range roots {
		if rel, err := filepath.Rel(root, real); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			inside = true
			break
		}
	}
	if !inside {
		return "", fmt.Errorf("${file:%s}: path is outside the -f root", ref)
	}
	b, err := os.ReadFile(real)
	if err != nil {
		return "", fmt.Errorf("${file:%s}: %w", ref, err)
	}
	// Editors and `echo` end a secret file with a newline that is not part
	// of the secret; keep everything else.
	out := string(b)
	if strings.HasSuffix(out, "\r\n") {
		return strings.TrimSuffix(out, "\r\n"), nil
	}
	return strings.TrimSuffix(out, "\n"), nil
}

// canonical resolves symlinks where possible so a link cannot be used to
// escape the root.
func canonical(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return filepath.Clean(p)
}
