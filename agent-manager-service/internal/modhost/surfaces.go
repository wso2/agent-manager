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

package modhost

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/growthanalytics"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/orgctx"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// Route is a route a module registered.
type Route struct {
	Module string
	Method string
	Path   string
	// Permission guards a public route; empty means any signed-in user.
	Permission rbac.Permission
	// Scope guards an internal route.
	Scope string
	// At is the fixed path of a route mounted with HandleInternalAt, below
	// /api/internal/v1; the route authenticates its callers itself.
	At string
	// Webhook marks a route mounted with HandleWebhook, at
	// /m/<module>/webhooks<path> on the internal server; the route
	// authenticates its callers itself.
	Webhook bool
	Handler http.HandlerFunc

	// AuditAction, when set, is the full name of the route's audit action;
	// otherwise the permission names it. AuditRead records a read route.
	AuditAction   string
	AuditRead     bool
	AuditCoalesce time.Duration
	// AuditFailClosed refuses the request when its intent record cannot be
	// written.
	AuditFailClosed bool
	// Event, of EventScope, is the webhook event the route emits after a 2xx
	// response.
	Event            string
	EventScope       string
	EventWithoutData bool

	// AlsoRequires are permissions needed besides Permission; AnyOf, on a
	// route without one, admits a caller holding any of them. PlatformAdmin
	// admits only the platform-admin organization.
	AlsoRequires  []rbac.Permission
	AnyOf         []rbac.Permission
	PlatformAdmin bool
	// AllowOrgOverride lets a trusted caller act on another organization.
	AllowOrgOverride bool
}

// Pattern is the route's net/http pattern: <path> on the API port, relative to
// /api/v1 like the core's routes, or /m/<module>/internal<path> on the
// internal server.
func (r Route) Pattern() string {
	if r.At != "" {
		return r.Method + " " + r.At
	}
	if r.Webhook {
		return r.Method + " /m/" + r.Module + webhooksPrefix + r.Path
	}
	if r.Scope != "" {
		return r.Method + " /m/" + r.Module + "/internal" + r.Path
	}
	return r.Method + " " + r.Path
}

type hookEntry struct {
	module   string
	resource string
	phase    modkit.Phase
	fn       modkit.HookFunc
	// deleteOnly hooks come from Module.DeleteHooks: they run for deletes,
	// whether the module is on or off.
	deleteOnly bool
}

type subEntry struct {
	module string
	event  string
	fn     modkit.EventHandler
}

// Tokens signs and verifies workload tokens with the core's signing keys.
type Tokens interface {
	IssueWorkload(w modkit.Workload, ttl time.Duration) (token string, expiresAt time.Time, err error)
	VerifyWorkload(token string) (modkit.Workload, error)
}

// Deps is what the host needs from the core to serve modules. The server
// attaches them before Boot; commands that only change module state run
// without them.
type Deps struct {
	// Mount registers a module's public route on mux behind the core's
	// route middleware (permission check, audit, org resolution). It may
	// panic on a route the middleware refuses.
	Mount func(mux *http.ServeMux, r Route)
	// MountInternal registers a module's HandleInternalAt or HandleWebhook
	// route on mux behind the core's internal route middleware (audit). It may panic on a
	// route the middleware refuses.
	MountInternal func(mux *http.ServeMux, r Route)
	Core          modkit.CoreAPI
	Tokens        Tokens
	// Secrets is the core's secret store.
	Secrets SecretStore
	// InternalURL is the origin workloads reach the internal server at,
	// for the endpoints a heartbeat returns; empty means the origin each
	// heartbeat arrived on.
	InternalURL string
	// Capabilities are the core's implementations of CoreCapabilities, by id.
	Capabilities map[string]any
}

// Attach supplies the core services modules use. Call it before Boot.
func (h *Host) Attach(d Deps) {
	checkCoreCapabilities(d.Capabilities)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.d = d
}

func (h *Host) deps() Deps {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.d
}

var _ coreext.Extensions = (*Host)(nil)

// ---- permissions ----

// permission resolves a permission a module names: one of its own, by its
// manifest name, or a core permission.
func (h *Host) permission(module, name string) (rbac.Permission, error) {
	mf := h.manifests[module]
	for _, p := range mf.Permissions {
		if p.Name == name {
			return permissionName(mf, name), nil
		}
	}
	p := rbac.Permission(name)
	if slices.Contains(rbac.CorePermissions, p) {
		return p, nil
	}
	return "", fmt.Errorf("permission %q is neither declared in the manifest nor a core permission", name)
}

// permissionName is the full name of a module permission (see
// modkit.Manifest.PermissionName).
func permissionName(mf modkit.Manifest, name string) rbac.Permission {
	return rbac.Permission(mf.PermissionName(name))
}

// A permission is <action> or <resource>:<action>, in snake_case. The identity
// provider builds the scope from its resource tree, amp → <namespace> →
// <resource> → <action>, joined with colons.
var permissionNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(:[a-z][a-z0-9_]*)?$`)

// checkPermissionName refuses a module permission name the identity provider
// or the permission lookup could not tell apart from a core one.
func checkPermissionName(name string) error {
	if !permissionNamePattern.MatchString(name) {
		return fmt.Errorf("permission name %q must be <action> or <resource>:<action>, each lowercase letters, digits and underscores, starting with a letter", name)
	}
	// permission() resolves a module's own names before core ones, so a
	// module name equal to a core permission would hide it.
	if slices.Contains(rbac.CorePermissions, rbac.Permission(name)) {
		return fmt.Errorf("permission name %q is a core permission; name the module's own differently", name)
	}
	// Resource handles are unique across the resource server: a module
	// resource named after a core one would be refused by the identity
	// provider.
	if resource, _, ok := strings.Cut(name, ":"); ok && slices.Contains(rbac.ReservedResources(), resource) {
		return fmt.Errorf("permission name %q uses the core resource %q", name, resource)
	}
	return nil
}

// resourceHandles are the resource handles a module adds to the identity
// provider's amp resource server: its namespace, and the resource part of each
// permission that has one. A module without permissions adds none.
func resourceHandles(mf modkit.Manifest) []string {
	if len(mf.Permissions) == 0 {
		return nil
	}
	out := []string{mf.PermissionNamespace()}
	for _, p := range mf.Permissions {
		if resource, _, ok := strings.Cut(p.Name, ":"); ok && !slices.Contains(out, resource) {
			out = append(out, resource)
		}
	}
	return out
}

// checkResourceClash refuses a module whose resource handles repeat its own
// namespace, the core's, or those of a module compiled in before it. The
// identity provider refuses a handle used twice in one resource server, and
// its bootstrap carries every compiled-in module, on or off. The set of compiled-in
// modules is fixed, so the host checks this once when it is built, and a
// binary with a clash fails at startup rather than when amp init thunder
// renders the bootstrap.
func checkResourceClash(mf modkit.Manifest, earlier map[string]modkit.Manifest) error {
	// The namespace is itself a resource, the parent of the module's others,
	// so a resource named after it is a repeat within the module.
	ns := mf.PermissionNamespace()
	for _, p := range mf.Permissions {
		if resource, _, ok := strings.Cut(p.Name, ":"); ok && resource == ns {
			return fmt.Errorf("module %s declares the resource %q, which is its own namespace; resource handles must be unique in the identity provider", mf.Name, resource)
		}
	}
	mine := resourceHandles(mf)
	for _, handle := range mine {
		if slices.Contains(rbac.ReservedResources(), handle) {
			return fmt.Errorf("module %s declares the resource %q, which the core declares; resource handles must be unique in the identity provider", mf.Name, handle)
		}
	}
	for _, other := range slices.Sorted(maps.Keys(earlier)) {
		theirs := resourceHandles(earlier[other])
		for _, handle := range mine {
			if slices.Contains(theirs, handle) {
				return fmt.Errorf("module %s declares the resource %q, which module %s also declares; resource handles must be unique in the identity provider", mf.Name, handle, other)
			}
		}
	}
	return nil
}

// declare adds a module's permissions and role grants to the registry being
// built for a snapshot.
func declare(reg *rbac.Registry, mf modkit.Manifest) error {
	perms := make([]rbac.Permission, 0, len(mf.Permissions))
	for _, p := range mf.Permissions {
		if err := checkPermissionName(p.Name); err != nil {
			return err
		}
		perms = append(perms, permissionName(mf, p.Name))
	}
	grants := make(map[string][]rbac.Permission, len(mf.RoleGrants))
	for role, names := range mf.RoleGrants {
		for _, n := range names {
			grants[role] = append(grants[role], permissionName(mf, n))
		}
	}
	return reg.Add(mf.Name, perms, grants)
}

// ---- routes ----

func writeNotFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(`{"message":"Not found"}`))
}

// moduleOf returns the module named by a path of the form /m/<module>/...
func moduleOf(path string) string {
	rest, ok := strings.CutPrefix(path, "/m/")
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(rest, "/")
	return name
}

// APIRoutes maps the pattern of each route a started module registered with
// Handle to that module's mux, for the core to mount on its /api/v1 router
// beside its own routes.
func (h *Host) APIRoutes() map[string]http.Handler {
	v := h.current()
	out := map[string]http.Handler{}
	for _, name := range v.active {
		for _, r := range v.routes[name] {
			if mux := v.public[name]; mux != nil {
				out[r.Pattern()] = mux
			}
		}
	}
	return out
}

// ServeInternalAt serves the routes modules mount at fixed paths with
// HandleInternalAt, below /api/internal/v1 on the internal server. Like the
// other module routes, they are looked up in the current snapshot on every
// request, so they are gone as soon as their module is disabled.
func (h *Host) ServeInternalAt() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux := h.current().internalAt
		if mux == nil {
			writeNotFound(w)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// mountInternalAt builds the mux of every HandleInternalAt route in a
// snapshot. Two modules claiming one pattern refuse the second.
func mountInternalAt(mount func(*http.ServeMux, Route), routes []Route) (mux *http.ServeMux, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("route refused: %v", p)
		}
	}()
	mux = http.NewServeMux()
	for _, rt := range routes {
		if mount != nil {
			mount(mux, rt)
		} else {
			mux.HandleFunc(rt.Pattern(), rt.Handler)
		}
	}
	return mux, nil
}

// ServeInternal serves module workload routes and webhooks, mounted at /m/ on
// the internal server: /m/<module>/internal/... and /m/<module>/webhooks/...
// A compiled-in module that is not active
// answers 401 module_inactive, which tells its workloads to stand by.
func (h *Host) ServeInternal() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := moduleOf(r.URL.Path)
		v := h.current()
		mux := v.internal[name]
		if mux == nil {
			if _, compiled := h.mods[name]; compiled && !slices.Contains(v.active, name) {
				writeWorkloadError(w, http.StatusUnauthorized, WorkloadError{
					Error:   ErrModuleInactive,
					Message: name + " is not active; stand by and retry",
				})
				return
			}
			writeNotFound(w)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// withOrg puts the caller and their organization on a public module request.
func withOrg(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if c := jwtassertion.GetTokenClaims(r.Context()); c != nil {
			ctx := modkit.WithPrincipal(r.Context(), principalOf(c))
			// The organization the core resolved: the token's, or the one an
			// allowed org override switched to.
			if org, ok := orgctx.GetResolvedOrg(ctx); ok && org.OUID != "" {
				ctx = modkit.WithOrgID(ctx, org.OUID)
			} else if c.OuId != "" {
				ctx = modkit.WithOrgID(ctx, c.OuId)
				// The handle names the organization to the core (Core().GetOrg).
				ctx = orgctx.WithResolvedOrg(ctx, orgctx.ResolvedOrg{OUID: c.OuId, OuHandle: c.OuHandle})
			}
			r = r.WithContext(ctx)
		}
		next(w, r)
	}
}

// principalOf is the caller a verified token names.
func principalOf(c *jwtassertion.TokenClaims) modkit.Principal {
	return modkit.Principal{User: c.Sub, ClientID: c.ClientID}
}

// mountPublic builds a module's public mux. The core middleware panics on a
// route it cannot serve; that fails the module.s start.
func mountPublic(mount func(*http.ServeMux, Route), routes []Route) (mux *http.ServeMux, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("route refused: %v", p)
		}
	}()
	mux = http.NewServeMux()
	for _, rt := range routes {
		rt.Handler = withOrg(growthanalytics.Trackable(rt.Handler))
		mount(mux, rt)
	}
	return mux, nil
}

// mountInternal builds a module's mux on the internal server. Every workload
// route requires a workload token issued for this module that carries the
// route's scope; its webhooks authenticate their senders themselves and sit
// behind the internal route middleware (audit) only.
func (h *Host) mountInternal(module string, routes, webhooks []Route, mount func(*http.ServeMux, Route)) (mux *http.ServeMux, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("route refused: %v", p)
		}
	}()
	mux = http.NewServeMux()
	for _, rt := range routes {
		mux.HandleFunc(rt.Pattern(), h.requireWorkload(module, rt.Scope, rt.Handler))
	}
	for _, rt := range webhooks {
		if mount != nil {
			mount(mux, rt)
		} else {
			mux.HandleFunc(rt.Pattern(), rt.Handler)
		}
	}
	return mux, nil
}

func (h *Host) requireWorkload(module, scope string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tokens := h.deps().Tokens
		raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if tokens == nil || !ok || raw == "" {
			writeWorkloadError(w, http.StatusUnauthorized, WorkloadError{Error: ErrInvalidToken, Message: "a workload token is required"})
			return
		}
		wl, err := tokens.VerifyWorkload(strings.TrimSpace(raw))
		if err != nil {
			h.log.Debug("modhost:rejected workload token", "module", module, "error", err)
			writeWorkloadError(w, http.StatusUnauthorized, WorkloadError{Error: ErrInvalidToken, Message: "invalid workload token"})
			return
		}
		if wl.Module != module || !slices.Contains(wl.Scopes, scope) {
			writeWorkloadError(w, http.StatusForbidden, WorkloadError{
				Error:   ErrInsufficientScope,
				Message: "the workload token does not grant this route",
			})
			return
		}
		ctx := modkit.WithWorkload(r.Context(), wl)
		if wl.OrgID != "" {
			ctx = modkit.WithOrgID(ctx, wl.OrgID)
		}
		next(w, r.WithContext(ctx))
	}
}

// ---- workload tokens ----

const (
	// DefaultWorkloadTokenTTL is the lifetime of a workload token when the
	// request names none.
	DefaultWorkloadTokenTTL = 15 * time.Minute
	// MaxWorkloadTokenTTL caps the lifetime of a workload token.
	MaxWorkloadTokenTTL = time.Hour
)

func tokenTTL(ttl time.Duration) time.Duration {
	if ttl <= 0 {
		return DefaultWorkloadTokenTTL
	}
	return min(ttl, MaxWorkloadTokenTTL)
}

func checkScopes(scopes []string) error {
	if len(scopes) == 0 {
		return errors.New("modkit: a workload token needs at least one scope")
	}
	for _, s := range scopes {
		if s == "" || strings.ContainsAny(s, " \t") {
			return fmt.Errorf("modkit: scope %q is not valid", s)
		}
	}
	return nil
}

func (h *Host) issueToken(ctx context.Context, module string, req modkit.TokenRequest) (string, error) {
	tokens := h.deps().Tokens
	if tokens == nil {
		return "", modkit.ErrNotImplemented
	}
	if req.Subject == "" {
		return "", errors.New("modkit: a workload token needs a subject")
	}
	if err := checkScopes(req.Scopes); err != nil {
		return "", err
	}
	org := req.OrgID
	if org == "" {
		org = modkit.OrgID(ctx)
	}
	tok, _, err := tokens.IssueWorkload(modkit.Workload{
		Module: module, Subject: req.Subject, OrgID: org, Scopes: req.Scopes, Claims: req.Claims,
	}, tokenTTL(req.TTL))
	return tok, err
}

// ---- console UI ----

// ModuleUI is an active module's console UI, with the permissions it names
// resolved to full names.
type ModuleUI struct {
	Name    string
	Version string
	Pages   []UIEntry
	Nav     []UIEntry
	Slots   []UIEntry
}

// UIEntry is one page, nav item or slot contribution. Permission is empty when
// any signed-in user may see it.
type UIEntry struct {
	// ID is the page id, the nav item's page, or the slot.
	ID         string
	Label      string
	Component  string
	Permission rbac.Permission
}

// UI lists the console UI of the active modules, in start order. An
// entry naming a permission the module cannot use is left out and logged.
func (h *Host) UI() []ModuleUI {
	v := h.current()
	out := make([]ModuleUI, 0, len(v.active))
	for _, name := range v.active {
		mf := h.manifests[name]
		if mf.UI == nil {
			continue
		}
		m := ModuleUI{Name: name, Version: mf.Version}
		add := func(list *[]UIEntry, e UIEntry, perm string) {
			if perm != "" {
				p, err := h.permission(name, perm)
				if err != nil {
					h.log.Warn("module UI entry left out", "module", name, "entry", e.ID, "error", err)
					return
				}
				e.Permission = p
			}
			*list = append(*list, e)
		}
		for _, p := range mf.UI.Pages {
			add(&m.Pages, UIEntry{ID: p.ID}, p.Permission)
		}
		for _, n := range mf.UI.Nav {
			add(&m.Nav, UIEntry{ID: n.Page, Label: n.Label}, n.Permission)
		}
		for _, s := range mf.UI.Slots {
			add(&m.Slots, UIEntry{ID: s.Slot, Component: s.Component}, s.Permission)
		}
		out = append(out, m)
	}
	return out
}
