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

package ampinit

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"text/template"

	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/initfiles"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

//go:embed templates
var templates embed.FS

const (
	thunderTemplates = "templates/thunder"
	// BootstrapStamp is the file holding a hash of the bootstrap resources. ThunderID's setup runs again
	// whenever it differs from the hash recorded by the last successful setup.
	BootstrapStamp = "bootstrap.sha256"
	// ampResourceServerID is the id of the resource server whose tree defines every amp:* scope.
	ampResourceServerID = "amp-resource-server"
)

// resourceDirs hold the bootstrap resources. users/ is applied only for users ThunderID does not have yet.
var resourceDirs = []string{"bootstrap", "users"}

// resourceServerTrees are the documents that define resource servers, rendered before the rest so the
// others can derive scope lists from them.
var resourceServerTrees = []string{"60-amp-resource-server.yaml", "60-mcp-resource-servers.yaml"}

// WriteThunder writes ThunderID's deployment.yaml, its gate and console config.js, the AMP bootstrap
// resources under bootstrap/, one resource per additional user under users/, and BootstrapStamp into
// dir. Files of an earlier run that this one did not write are removed from bootstrap/ and users/.
func WriteThunder(cfg *ThunderConfig, dir string) error {
	o, err := parseOwner("THUNDER_FILE_OWNER")
	if err != nil {
		return err
	}
	files, err := RenderThunder(cfg)
	if err != nil {
		return err
	}
	for _, sub := range resourceDirs {
		if err := initfiles.ChownDir(filepath.Join(dir, sub), o); err != nil {
			return err
		}
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	stamp := sha256.New()
	for _, name := range names {
		// Bootstrap documents carry client secrets and user passwords.
		mode := os.FileMode(0o644)
		if path.Dir(name) != "." {
			mode = 0o600
			_, _ = fmt.Fprintf(stamp, "%s\n%s\n", name, files[name]) // a hash never fails to write
		}
		if err := initfiles.WriteFile(filepath.Join(dir, name), files[name], mode, o); err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
	}
	for _, sub := range resourceDirs {
		entries, err := os.ReadDir(filepath.Join(dir, sub))
		if err != nil {
			return err
		}
		for _, e := range entries {
			if _, ok := files[sub+"/"+e.Name()]; !ok {
				if err := os.Remove(filepath.Join(dir, sub, e.Name())); err != nil {
					return err
				}
			}
		}
	}
	return initfiles.WriteFile(filepath.Join(dir, BootstrapStamp), []byte(hex.EncodeToString(stamp.Sum(nil))+"\n"), 0o644, o)
}

// RenderThunder renders every ThunderID file, keyed by its path relative to the output directory.
func RenderThunder(cfg *ThunderConfig) (map[string][]byte, error) {
	r := &thunderRenderer{cfg: cfg, trees: map[string][]string{}}
	out := map[string][]byte{}
	for _, name := range resourceServerTrees {
		content, err := r.render(path.Join("bootstrap", name))
		if err != nil {
			return nil, err
		}
		if name == ampResourceServerFile {
			if content, err = r.appendModuleResources(content); err != nil {
				return nil, err
			}
		}
		if err := r.addTrees(content); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out["bootstrap/"+name] = content
	}
	if len(r.trees[ampResourceServerID]) == 0 {
		return nil, fmt.Errorf("resource server %q defines no scopes", ampResourceServerID)
	}
	err := fs.WalkDir(templates, thunderTemplates, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := strings.TrimPrefix(p, thunderTemplates+"/")
		if strings.HasPrefix(rel, "users/") {
			return nil
		}
		rel = strings.Replace(rel, "conf/", "", 1)
		if _, done := out[rel]; done {
			return nil
		}
		content, err := r.render(strings.TrimPrefix(p, thunderTemplates+"/"))
		if err != nil {
			return err
		}
		out[rel] = content
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, u := range cfg.Users {
		content, err := r.renderData("users/user.yaml", u)
		if err != nil {
			return nil, err
		}
		out["users/67-amp-user-"+u.Username+".yaml"] = content
	}
	for name, content := range out {
		if !strings.HasSuffix(name, ".yaml") {
			continue
		}
		dec := yaml.NewDecoder(bytes.NewReader(content))
		for {
			var doc any
			if err := dec.Decode(&doc); err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				return nil, fmt.Errorf("%s is not valid YAML: %w", name, err)
			}
		}
	}
	return out, nil
}

type thunderRenderer struct {
	cfg *ThunderConfig
	// trees maps a resource server id to the scopes its resource tree defines, in document order.
	trees map[string][]string
	// handles maps a resource server id to its resource handles; recorded only when not nil.
	handles map[string][]string
}

func (r *thunderRenderer) render(name string) ([]byte, error) {
	return r.renderData(name, r.cfg)
}

func (r *thunderRenderer) renderData(name string, data any) ([]byte, error) {
	src, err := templates.ReadFile(path.Join(thunderTemplates, name))
	if err != nil {
		return nil, err
	}
	tmpl, err := template.New(name).Option("missingkey=error").Funcs(template.FuncMap{
		"q":               initfiles.Quote,
		"json":            toJSON,
		"clientScopes":    r.clientScopes,
		"rolePermissions": r.rolePermissions,
	}).Parse(string(src))
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("render %s: %w", name, err)
	}
	return buf.Bytes(), nil
}

// addTrees records the scopes and resource handles of every resource server
// document in content. A resource's scopes are the handles from the root
// resource down to it, then the action, joined with the delimiter, the way
// ThunderID computes them, so nested resources of any depth are covered.
func (r *thunderRenderer) addTrees(content []byte) error {
	dec := yaml.NewDecoder(bytes.NewReader(content))
	for {
		var doc struct {
			ID        string           `yaml:"id"`
			Delimiter string           `yaml:"delimiter"`
			Resources []resourceRecord `yaml:"resources"`
		}
		if err := dec.Decode(&doc); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		byHandle := make(map[string]resourceRecord, len(doc.Resources))
		for _, res := range doc.Resources {
			if _, dup := byHandle[res.Handle]; dup {
				// ThunderID's importer refuses a handle used twice in one resource server.
				return fmt.Errorf("resource server %q declares resource %q twice", doc.ID, res.Handle)
			}
			byHandle[res.Handle] = res
			if r.handles != nil {
				r.handles[doc.ID] = append(r.handles[doc.ID], res.Handle)
			}
		}
		for _, res := range doc.Resources {
			if len(res.Actions) == 0 {
				continue
			}
			path, err := resourcePath(byHandle, res.Handle)
			if err != nil {
				return fmt.Errorf("resource server %q: %w", doc.ID, err)
			}
			// Only resources under the amp root yield amp:* scopes.
			if path[0] != rbac.ResourceServer {
				continue
			}
			prefix := strings.Join(path, doc.Delimiter) + doc.Delimiter
			for _, a := range res.Actions {
				r.trees[doc.ID] = append(r.trees[doc.ID], prefix+a.Handle)
			}
		}
	}
}

// resourceRecord is a resource as a resource server document declares it.
type resourceRecord struct {
	Handle  string `yaml:"handle"`
	Parent  string `yaml:"parent"`
	Actions []struct {
		Handle string `yaml:"handle"`
	} `yaml:"actions"`
}

// resourcePath is the handles from the root resource down to handle.
func resourcePath(byHandle map[string]resourceRecord, handle string) ([]string, error) {
	var path []string
	for cur := handle; cur != ""; cur = byHandle[cur].Parent {
		if _, ok := byHandle[cur]; !ok {
			return nil, fmt.Errorf("resource %q has unknown parent %q", path[0], cur)
		}
		if len(path) > len(byHandle) {
			return nil, fmt.Errorf("resource %q is in a parent cycle", handle)
		}
		path = append([]string{cur}, path...)
	}
	return path, nil
}

var oidcScopes = []string{"openid", "profile", "email"}

// clientScopes is every amp scope a client may request, after the OIDC ones, then extra.
func (r *thunderRenderer) clientScopes(extra ...string) []string {
	return slices.Concat(oidcScopes, r.trees[ampResourceServerID], extra)
}

// rolePermissions is a predefined role's scopes, or with a resource server id, those of them that
// resource server defines.
func (r *thunderRenderer) rolePermissions(role string, resourceServer ...string) ([]string, error) {
	perms, ok := rbac.PredefinedRolePermissions[role]
	if !ok {
		return nil, fmt.Errorf("no predefined role %q", role)
	}
	var within []string
	if len(resourceServer) > 0 {
		var ok bool
		if within, ok = r.trees[resourceServer[0]]; !ok {
			return nil, fmt.Errorf("no resource server %q", resourceServer[0])
		}
	}
	out := make([]string, 0, len(perms))
	for _, p := range slices.Concat(perms, r.moduleGrants(role)) {
		if within == nil || slices.Contains(within, p.Scope()) {
			out = append(out, p.Scope())
		}
	}
	return out, nil
}

// moduleResource is an entry in the amp resource server for a module: the
// module's namespace resource, under the amp root, and one resource under it
// per resource its permissions name, holding their actions. ThunderID then
// computes the same "amp:<namespace>:<resource>:<action>" scopes the core
// checks.
type moduleResource struct {
	Name        string         `yaml:"name"`
	Handle      string         `yaml:"handle"`
	Parent      string         `yaml:"parent"`
	Description string         `yaml:"description"`
	Actions     []moduleAction `yaml:"actions,omitempty"`
}

type moduleAction struct {
	Name        string `yaml:"name"`
	Handle      string `yaml:"handle"`
	Description string `yaml:"description"`
}

// ampResourceServerFile is the bootstrap file of the amp resource server, whose
// resources list is the file's last key, so module resources can follow it.
const ampResourceServerFile = "60-amp-resource-server.yaml"

// appendModuleResources adds the compiled-in modules' resources to the amp
// resource server document.
func (r *thunderRenderer) appendModuleResources(content []byte) ([]byte, error) {
	mods := r.moduleResources()
	if len(mods) == 0 {
		return content, nil
	}
	declared := &thunderRenderer{trees: map[string][]string{}, handles: map[string][]string{}}
	if err := declared.addTrees(content); err != nil {
		return nil, err
	}
	// ThunderID's importer needs every handle in a resource server to be
	// unique, so a module's resource cannot share a handle with a core one
	// or another module's.
	taken := map[string]string{}
	for _, h := range slices.Concat(rbac.ReservedResources(), declared.handles[ampResourceServerID]) {
		taken[h] = "the core"
	}
	for _, m := range mods {
		if owner, ok := taken[m.Handle]; ok {
			return nil, fmt.Errorf("resource %q of module resource %q is already declared by %s; resource handles must be unique in the amp resource server",
				m.Handle, m.Parent, owner)
		}
		taken[m.Handle] = "module resource " + m.Parent
	}
	var b bytes.Buffer
	b.Write(bytes.TrimRight(content, "\n"))
	b.WriteString("\n")
	for _, m := range mods {
		item, err := yaml.Marshal([]moduleResource{m})
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(strings.TrimRight(string(item), "\n"), "\n") {
			b.WriteString("  " + line + "\n")
		}
	}
	return b.Bytes(), nil
}

// moduleResources lists the resources of the modules compiled into this
// binary: each module's namespace resource, followed by its permissions'
// resources in the order the manifest first names them. A permission with no
// resource part is an action on the namespace resource itself.
func (r *thunderRenderer) moduleResources() []moduleResource {
	var out []moduleResource
	for _, mf := range r.cfg.Modules {
		perms := mf.Permissions
		if len(perms) == 0 {
			continue
		}
		name := mf.DisplayName
		if name == "" {
			name = mf.Name
		}
		ns := mf.PermissionNamespace()
		root := moduleResource{Name: name, Handle: ns, Parent: rbac.ResourceServer, Description: "Permissions of the " + name + " module"}
		var children []moduleResource
		index := map[string]int{}
		for _, p := range perms {
			desc := p.Description
			if desc == "" {
				desc = p.Name
			}
			resource, verb, nested := strings.Cut(p.Name, ":")
			if !nested {
				resource, verb = "", p.Name
			}
			action := p.DisplayName
			if action == "" {
				action = verb
			}
			a := moduleAction{Name: action, Handle: verb, Description: desc}
			if resource == "" {
				root.Actions = append(root.Actions, a)
				continue
			}
			i, ok := index[resource]
			if !ok {
				i = len(children)
				index[resource] = i
				label := strings.ReplaceAll(resource, "_", " ")
				children = append(children, moduleResource{
					Name: label, Handle: resource, Parent: ns,
					Description: "Permissions on " + label + " resources of the " + name + " module",
				})
			}
			children[i].Actions = append(children[i].Actions, a)
		}
		out = append(out, root)
		out = append(out, children...)
	}
	return out
}

// moduleGrants is what the compiled-in modules grant a predefined role. They
// are granted whether or not a module is installed: an inactive module's
// routes are not served, so the grant opens nothing until it is.
func (r *thunderRenderer) moduleGrants(role string) []rbac.Permission {
	var out []rbac.Permission
	for _, mf := range r.cfg.Modules {
		for _, name := range mf.RoleGrants[role] {
			out = append(out, rbac.Permission(mf.PermissionName(name)))
		}
	}
	return out
}

func toJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}
