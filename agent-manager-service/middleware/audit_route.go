// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// WithAudit returns a middleware that records one audit event per request for
// the given route.
//
// It is installed as the outermost per-route wrapper, so it observes the 400
// from path-parameter validation and the 403 from the permission check as well
// as whatever the handler itself returns. It sits inside the JWT middleware,
// which is applied at the mux level, so token claims are already on the context.
//
// The event it writes describes the request envelope: who called what, and what
// came back. It does not describe the domain effect — that is the semantic
// tier's job, and when a semantic event was emitted for a successful request
// this middleware stands down so the trail carries one record, not two.
func WithAudit(recorder audit.Recorder, meta audit.RouteMeta) func(http.HandlerFunc) http.HandlerFunc {
	if !meta.Audited {
		return func(next http.HandlerFunc) http.HandlerFunc { return next }
	}

	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := newResponseRecorder(w)
			if captureWriteResponse(meta) {
				rec.captureLimit = envelopeCaptureLimit
			}
			params := pathParamValues(r, meta.Params)

			ctx := audit.WithRecorder(r.Context(), recorder)
			ctx = audit.WithSource(ctx, audit.Source{
				Surface:   meta.Surface,
				IP:        utils.ClientIP(r),
				UserAgent: r.UserAgent(),
				Method:    meta.Method,
				Pattern:   meta.Path,
				// Carried on the source so semantic emits inherit it: they know
				// what they changed but not which permission gated the route —
				// worth knowing on exactly the credential and privilege
				// operations this tier covers.
				RequiredPermission: audit.ScopesOf(meta.Perms),
			})
			ctx, scope := audit.NewRequestScope(ctx)

			defer func() {
				// RecovererOnPanic is the outermost middleware in the chain, so a
				// panic unwinds through here first. Record the 500 the recoverer
				// is about to write, then re-panic so its behaviour is unchanged.
				// Without this the request would be recorded as a success.
				panicked := recover()
				if panicked != nil {
					rec.setStatus(http.StatusInternalServerError)
				}

				emitEnvelope(ctx, recorder, meta, rec, scope, start, params)

				if panicked != nil {
					panic(panicked)
				}
			}()

			next(rec, r.WithContext(ctx))
		}
	}
}

// WithAuditRecorder installs an audit recorder and a surface description on
// every request passing through it.
//
// Used for surfaces that do not register through RouteRegistrar — the internal
// gateway server and MCP — so that emit sites there reach a real recorder
// instead of the "not installed" fallback. It records nothing by itself; the
// events come from the handlers.
func WithAuditRecorder(recorder audit.Recorder, surface audit.Surface) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := audit.WithRecorder(r.Context(), recorder)
			ctx = audit.WithSource(ctx, audit.Source{
				Surface:   surface,
				IP:        utils.ClientIP(r),
				UserAgent: r.UserAgent(),
				Method:    r.Method,
				// Surfaces without a registrar have no route pattern, so the
				// path is left to the handler to supply via a semantic emit.
			})
			ctx, _ = audit.NewRequestScope(ctx)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// emitEnvelope writes the envelope event unless a semantic event already
// described this request.
func emitEnvelope(
	ctx context.Context,
	recorder audit.Recorder,
	meta audit.RouteMeta,
	rec *responseRecorder,
	scope *audit.RequestScope,
	start time.Time,
	params []pathParam,
) {
	if scope.Suppressed() {
		return
	}
	// Routes a machine polls on a timer record once per caller per window.
	// Without this the gateway bulk-sync endpoints alone would produce millions
	// of near-identical records and bury everything else.
	// Keyed by status class too, so a failure is not hidden by a success of the
	// same caller earlier in the window (nor a success by a failure).
	if meta.Coalesce > 0 && !routeCoalescer.allow(
		meta.Pattern+"|"+sourceKeyOf(ctx, scope)+"|"+strconv.Itoa(rec.Status()/100), meta.Coalesce) {
		return
	}
	// A semantic emit already recorded what happened. Keep the envelope for
	// failures: a request rejected before it reached the service emits nothing
	// semantic, and that rejection is exactly what must not go unrecorded.
	if scope.SemanticEmitted() && rec.Status() < http.StatusBadRequest {
		return
	}

	opts := []audit.Option{
		audit.Status(rec.Status()),
		audit.RequiredPermissions(meta.Perms...),
		audit.Detail("envelope", true),
	}
	if len(params) > 0 {
		opts = append(opts, audit.Detail("pathParams", formatPathParams(params)))
	}
	e := audit.BuildEvent(ctx, meta.Action, opts...)
	// A handler's Annotate (applied by BuildEvent) knows the entity better than
	// the route does, so the derived resource only fills what is still empty.
	if e.ResourceType == "" && e.ResourceID == "" && e.ResourceName == "" {
		e.ResourceType, e.ResourceID, e.ResourceName = envelopeResource(meta, params, rec)
	}
	e.DurationMs = time.Since(start).Milliseconds()
	recorder.Record(ctx, e)
}

// envelopeCaptureLimit bounds how much of a write's response body is kept for
// envelopeResource. Created objects are small; a larger body is not parsed.
const envelopeCaptureLimit = 64 << 10

// captureWriteResponse reports whether a route's response body is kept for the
// envelope: only a create's, which is the only response envelopeResource reads,
// and never a credential action's (a minted key or secret carries no id worth
// the copy). The audited reads, which return credential material, never are.
func captureWriteResponse(meta audit.RouteMeta) bool {
	_, verb, _ := strings.Cut(string(meta.Action), ":")
	return meta.Method == http.MethodPost && verb == "create" && meta.Action.Class() != audit.ClassCredential
}

// pathParam is one path parameter of the request, by its pattern name.
type pathParam struct {
	name, value string
}

// pathParamValues returns the request's path parameters in pattern order,
// without the organization, which every record already carries.
func pathParamValues(r *http.Request, names []string) []pathParam {
	out := make([]pathParam, 0, len(names))
	for _, n := range names {
		if n == "orgName" {
			continue
		}
		if v := r.PathValue(n); v != "" {
			out = append(out, pathParam{name: n, value: v})
		}
	}
	return out
}

func formatPathParams(params []pathParam) []string {
	out := make([]string, len(params))
	for i, p := range params {
		out[i] = p.name + "=" + p.value
	}
	return out
}

// envelopeResource names what a request acted on, for an envelope record that
// no handler annotated. The type is the action's resource ("llm-provider" of
// "llm-provider:create"), the vocabulary the semantic records use, and the id
// must name an object of that type, or the record names none:
//   - the last path parameter that identifies the action's resource
//     (pathParamNamesResource; a bare {id} by the collection before it, see
//     bareIDNoun), which for a route on a child of it, such as
//     gateway:assign-environment on .../gateways/{gatewayID}/environments/{envID},
//     is the gateway and not the environment;
//   - for a create that succeeded, the object the response returned, when no
//     path parameter identified it (the created object is the action's own):
//     its uuid or id, or, when it has neither, its name or handle, as an
//     object keyed by its name (a project, an agent, a deployment pipeline)
//     returns. A response id is masked like a path id.
//
// Anything else names no resource; pathParams gives the context. Only the
// identifier fields are read from a response, and only a create's.
func envelopeResource(meta audit.RouteMeta, params []pathParam, rec *responseRecorder) (kind, id, name string) {
	kind, verb, _ := strings.Cut(string(meta.Action), ":")
	for i := len(params) - 1; i >= 0; i-- {
		if pathParamNamesResource(bareIDNoun(meta.Path, params[i].name), kind) {
			id = audit.MaskSecretShaped(params[i].value)
			break
		}
	}
	if verb == "create" && rec.Status() >= http.StatusOK && rec.Status() < http.StatusMultipleChoices {
		rid, rname := responseIdentity(rec.body())
		switch {
		case id != "":
			if id == rid && rname != "" && rname != rid {
				name = rname
			}
		case rid != "":
			// Masked as a path id is, so the object's later records match.
			id = audit.MaskSecretShaped(rid)
			if rname != "" && rname != rid {
				name = rname
			}
		case rname != "":
			// An object keyed by its name (a project, an agent, a deployment
			// pipeline) returns no id.
			id = audit.MaskSecretShaped(rname)
		}
	}
	if id == "" {
		return "", "", ""
	}
	return kind, id, name
}

// bareIDNoun returns what a parameter named just "id" stands for: the head noun
// of the collection segment before it ("proxy" of ".../llm-proxies/{id}"). A
// bare id has no noun of its own to match the action's resource against. Any
// other parameter is returned as it is.
func bareIDNoun(path, param string) string {
	if param != "id" {
		return param
	}
	i := strings.Index(path, "/{id}")
	if i <= 0 {
		return param
	}
	seg := path[strings.LastIndex(path[:i], "/")+1 : i]
	if b, ok := strings.CutSuffix(seg, "ies"); ok {
		seg = b + "y"
	} else {
		seg = strings.TrimSuffix(seg, "s")
	}
	if j := strings.LastIndex(seg, "-"); j >= 0 {
		seg = seg[j+1:]
	}
	if seg == "" || strings.HasPrefix(seg, "{") {
		return param
	}
	return seg
}

// pathParamAliases maps a parameter's base name to the resource segment it
// stands for where the two are spelled differently in this API.
var pathParamAliases = map[string]string{
	"proj":  "project",
	"env":   "environment",
	"proxy": "server", // MCP proxies are the mcp-server resource; LLM proxies match "proxy" itself
}

// pathParamNamesResource reports whether a path parameter identifies an object
// of the resource type: its name without the identifier suffix ("agentName",
// "gatewayID", "providerId" give "agent", "gateway", "provider") is the type's
// head noun, its last segment ("provider" of "llm-provider"). Only the head
// noun: the earlier segments name a parent ("agent" of "agent-kind" or
// "agent-token"), whose id is not the action's object.
func pathParamNamesResource(param, resourceType string) bool {
	base := param
	for _, suffix := range []string{"Name", "Id", "ID", "Handle", "Tag", "Action", "UUID", "Uuid"} {
		if b, ok := strings.CutSuffix(base, suffix); ok && b != "" {
			base = b
			break
		}
	}
	head := resourceType
	if i := strings.LastIndex(resourceType, "-"); i >= 0 {
		head = resourceType[i+1:]
	}
	return head == base || head == pathParamAliases[base]
}

// responseIdentity reads the identifier and name of a JSON object response:
// uuid, else id; name, else handle, else the id when the uuid was the identifier
// (an LLM provider answers with both, and its id is the handle people know).
func responseIdentity(body []byte) (id, name string) {
	if len(body) == 0 {
		return "", ""
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(body, &obj) != nil {
		return "", ""
	}
	str := func(key string) string {
		var s string
		if raw, ok := obj[key]; ok && json.Unmarshal(raw, &s) == nil {
			return strings.TrimSpace(s)
		}
		return ""
	}
	uuidVal, idVal := str("uuid"), str("id")
	id = uuidVal
	if id == "" {
		id = idVal
	}
	for _, k := range []string{"name", "handle"} {
		if name = str(k); name != "" {
			break
		}
	}
	if name == "" && uuidVal != "" && idVal != "" {
		name = idVal
	}
	return id, name
}

// routeCoalescer bounds how often a polled route is recorded per caller.
var routeCoalescer = newCoalescer()

// sourceKeyOf identifies the caller for coalescing.
//
// The scope actor comes first, because it is the only one of the three that is
// available on the surface where coalescing actually runs. The polled routes
// are on the internal gateway server, which carries no token: Source is built
// before the handler, so its ActorID is empty there, and the handler is what
// authenticates the gateway. Without the scope this fell through to the source
// IP, and two gateways behind one egress address suppressed each other.
//
// The IP still stands in when nothing identified the caller — a request that
// never authenticated has nothing better, and suppressing a flood of those by
// address is the right behaviour anyway.
func sourceKeyOf(ctx context.Context, scope *audit.RequestScope) string {
	if _, actor, _ := scope.Actor(); actor != "" {
		return actor
	}
	src, _ := audit.SourceFromContext(ctx)
	if src.ActorID != "" {
		return src.ActorID
	}
	return src.IP
}

// coalescer suppresses repeats of the same key within a window.
type coalescer struct {
	mu        sync.Mutex
	seen      map[string]time.Time
	lastSweep time.Time
}

func newCoalescer() *coalescer {
	return &coalescer{seen: map[string]time.Time{}, lastSweep: time.Now()}
}

// allow reports whether this key should be recorded now, and starts a new
// window when it is.
func (c *coalescer) allow(key string, window time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	// Bound map growth: sweep expired entries at most once per window.
	if now.Sub(c.lastSweep) >= window {
		c.lastSweep = now
		for k, at := range c.seen {
			if now.Sub(at) >= window {
				delete(c.seen, k)
			}
		}
	}

	if at, ok := c.seen[key]; ok && now.Sub(at) < window {
		return false
	}
	c.seen[key] = now
	return true
}
