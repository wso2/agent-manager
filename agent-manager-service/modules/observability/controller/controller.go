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

// Package controller is observability-controller: it serves the trace routes,
// in the observer's shape, to user tokens. It checks each token itself and
// reads only the token's organization.
package controller

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

//go:embed api/openapi.yaml
var openAPI []byte

// OpenAPI describes the trace and run routes.
func OpenAPI() []byte { return openAPI }

// Server serves the trace routes and, with ServeRuns, the run routes.
type Server struct {
	traces  store.TraceStore
	users   UserTokens
	origins []string
	log     *slog.Logger
	now     func() time.Time
	module  moduleState
	signer  *Signer
	runs    *gorm.DB
	scores  store.ScoreStore
	mcp     *mcpSetup
	orgs    *Orgs
}

// NewServer serves traces to users' tokens, for browsers at origins.
func NewServer(traces store.TraceStore, users UserTokens, origins []string, log *slog.Logger) *Server {
	return &Server{traces: traces, users: users, origins: origins, log: log, now: time.Now}
}

// RefuseWhileOff makes the server refuse every read while module is off.
func (s *Server) RefuseWhileOff(module moduleState) *Server {
	s.module = module
	return s
}

// ServeOnly makes the server read traces only of the organizations the plane serves, and none until it knows them.
func (s *Server) ServeOnly(orgs *Orgs) *Server {
	s.orgs = orgs
	return s
}

// ServeKeys serves signer's public keys at the keys URL.
func (s *Server) ServeKeys(signer *Signer) *Server {
	s.signer = signer
	return s
}

// ServeRuns serves the runs of the monitors in db, the plane's own database, and their scores in scores.
func (s *Server) ServeRuns(db *gorm.DB, scores store.ScoreStore) *Server {
	s.runs, s.scores = db, scores
	return s
}

// Handler is the routes, with CORS and the access log.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.observabilityControllerRoutes(mux)
	if s.mcp != nil {
		s.mcpRoutes(mux, s.logged(mux))
	}
	return s.logged(s.cors(mux))
}

// apiPrefix is where the trace, score and run routes are served, as the
// OpenAPI document's server URL ends.
const apiPrefix = "/api/v1"

// observabilityControllerRoutes registers the trace, score and run routes under
// apiPrefix, each needing a user token, /healthz, which needs none and says
// only that the server answers, and the keys URL, which needs none either.
func (s *Server) observabilityControllerRoutes(mux *http.ServeMux) {
	h := handlers{traces: s.traces, db: s.runs, scores: s.scores, log: s.log}
	for pattern, route := range h.routes() {
		mux.HandleFunc("GET "+apiPrefix+pattern, s.authorized(route.needs, route.handler))
		mux.HandleFunc("OPTIONS "+apiPrefix+pattern, s.preflight(http.MethodGet))
	}
	if s.runs != nil {
		for _, route := range (runRoutes{db: s.runs, log: s.log}).routes() {
			mux.HandleFunc(route.method+" "+apiPrefix+route.pattern, s.authorized([]permission{route.needs}, route.handler))
			mux.HandleFunc("OPTIONS "+apiPrefix+route.pattern, s.preflight(route.method))
		}
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok\n"))
	})
	if s.signer != nil {
		mux.HandleFunc("GET "+obsproto.PathKeys, s.signer.serveKeys(s.log))
	}
}

// The permissions the trace and score routes, and the MCP server, ask of a user token.
var (
	readTraces = permission{obsproto.UserTracesScope, "read traces"}
	readScores = permission{obsproto.UserScoresScope, "read scores"}
)

// getRoute is a GET route with the permissions its token needs.
type getRoute struct {
	needs   []permission
	handler http.HandlerFunc
}

// routes are the trace and score routes by path, each a GET, as the OpenAPI
// document describes them. A score route needs the permission to read scores
// besides the one to read traces, and is served only with the plane's own
// database, which says which monitors exist, and the score store.
func (h handlers) routes() map[string]getRoute {
	traces, scores := []permission{readTraces}, []permission{readTraces, readScores}
	routes := map[string]getRoute{
		"/traces":                          {traces, h.listTraces},
		"/traces/export":                   {traces, h.exportTraces},
		"/traces/{traceId}/spans":          {traces, h.listSpans},
		"/traces/{traceId}/spans/{spanId}": {traces, h.getSpan},
	}
	if h.db != nil && h.scores != nil {
		routes["/traces/{traceId}/scores"] = getRoute{scores, h.traceScores}
		routes["/monitors/{monitorId}/runs/{runId}/scores"] = getRoute{scores, h.runScores}
		routes["/monitors/{monitorId}/scores"] = getRoute{scores, h.monitorSummary}
		routes["/monitors/{monitorId}/scores/timeseries"] = getRoute{scores, h.monitorSeries}
		routes["/monitors/{monitorId}/scores/breakdown"] = getRoute{scores, h.monitorBreakdown}
	}
	return routes
}

// permission is the scope a route asks of a user token, and what it lets the
// user do, for the 403.
type permission struct{ scope, allows string }

// scopeKey carries a request's scope.
type scopeKey struct{}

// grantKey carries what a request's verified token grants.
type grantKey struct{}

// mayReadScores reports whether the request's token may read scores.
func mayReadScores(ctx context.Context) bool {
	g, _ := ctx.Value(grantKey{}).(tokenGrant)
	return g.has(readScores.scope)
}

// scopeFrom is the request's scope, its organization from its verified token.
func scopeFrom(ctx context.Context) store.Scope {
	s, _ := ctx.Value(scopeKey{}).(store.Scope)
	return s
}

// authorized runs h with the scope of the request: the organization of its
// user token, and the project and agent it names. It refuses a request
// signIn refuses, as refuse says, and answers 400 when the project or agent
// is missing.
func (s *Server) authorized(needs []permission, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		g, missing, err := s.signIn(r, needs)
		if err != nil {
			refuse(w, err, missing, "")
			return
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid query")
			return
		}
		sc := store.Scope{OrgID: g.OrgID, ProjectID: query.Get("projectId"), AgentID: query.Get("agentId")}
		if !idPattern.MatchString(sc.ProjectID) || !idPattern.MatchString(sc.AgentID) {
			writeError(w, http.StatusBadRequest, "projectId and agentId are required, as IDs")
			return
		}
		if e, ok := r.Context().Value(logEntryKey{}).(*logEntry); ok {
			e.org, e.agent = sc.OrgID, sc.AgentID
		}
		ctx := context.WithValue(r.Context(), scopeKey{}, sc)
		h(w, r.WithContext(context.WithValue(ctx, grantKey{}, g)))
	}
}

// errOff is any request while the module is off.
var errOff = errors.New("the observability module is off")

// signIn is what the request's user token grants, when it grants every
// permission of needs. It fails with errOff while the module is off, as grant
// fails, and with errPermission when a permission is missing; missing is the
// one its refusal names.
func (s *Server) signIn(r *http.Request, needs []permission) (g tokenGrant, missing permission, err error) {
	if s.module != nil && s.module.Off() {
		return tokenGrant{}, needs[0], errOff
	}
	if g, err = s.users.grant(bearer(r), s.now()); err != nil {
		return tokenGrant{}, needs[0], err
	}
	if i := slices.IndexFunc(needs, func(p permission) bool { return !g.has(p.scope) }); i >= 0 {
		return tokenGrant{}, needs[i], errPermission
	}
	switch {
	case s.orgs != nil && !s.orgs.Known():
		return tokenGrant{}, needs[0], errOrgsUnknown
	case s.orgs != nil && !s.orgs.Serves(g.OrgID):
		return tokenGrant{}, needs[0], errNotServed
	}
	return g, permission{}, nil
}

// errOrgsUnknown and errNotServed refuse a token while the plane doesn't know which organizations it serves, and one
// of an organization it doesn't serve.
var (
	errOrgsUnknown = errors.New("the plane doesn't know its organizations yet")
	errNotServed   = errors.New("the plane doesn't serve the organization")
)

// refuse answers a request signIn refused with err: 503 while the module is
// off or there are no keys to check a token with, 401 without a valid token,
// and 403 to one without the permission needs. challenge is added to the
// WWW-Authenticate header.
func refuse(w http.ResponseWriter, err error, needs permission, challenge string) {
	switch {
	case errors.Is(err, errOff):
		writeError(w, http.StatusServiceUnavailable, "the observability module is off")
	case errors.Is(err, errPermission):
		w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope"`+challenge)
		writeError(w, http.StatusForbidden, "the permission to "+needs.allows+" is required")
	case errors.Is(err, errNoKeys):
		writeError(w, http.StatusServiceUnavailable, "the public keys that check sign-in tokens could not be downloaded yet")
	case errors.Is(err, errOrgsUnknown):
		writeError(w, http.StatusServiceUnavailable, "this plane doesn't know yet which organizations it serves: it learns that when it connects to amp-api")
	case errors.Is(err, errNotServed):
		writeError(w, http.StatusForbidden, "this observability plane doesn't serve your organization")
	default:
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`+challenge)
		writeError(w, http.StatusUnauthorized, "a valid user token is required")
	}
}

// idPattern is a project's or agent's ID.
var idPattern = regexp.MustCompile(`^[0-9A-Za-z-]{1,64}$`)

// bearer is the request's bearer token, or ""; the token is never taken from
// the query or a cookie.
func bearer(r *http.Request) string {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

// cors lets the configured console origins, and only them, call the routes
// from a browser. Tokens travel in the Authorization header, so no
// credentials are allowed.
func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Origin")
		if o := r.Header.Get("Origin"); o != "" && slices.Contains(s.origins, o) {
			w.Header().Set("Access-Control-Allow-Origin", o)
		}
		next.ServeHTTP(w, r)
	})
}

// preflight answers a browser's preflight for a route served with method
// from an allowed origin, and refuses any other.
func (s *Server) preflight(method string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if w.Header().Get("Access-Control-Allow-Origin") == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Access-Control-Allow-Methods", method)
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		w.Header().Set("Access-Control-Max-Age", "600")
		w.WriteHeader(http.StatusNoContent)
	}
}

// logEntryKey carries a request's logEntry.
type logEntryKey struct{}

// logEntry is what the access log learns of a request's scope.
type logEntry struct{ org, agent string }

// logged writes one access log line per request but /healthz and the keys
// URL, which the collector reads at will: the method,
// the route pattern, the status, the duration, and the request's organization
// and agent. Never the query string or a header.
func (s *Server) logged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || r.URL.Path == obsproto.PathKeys {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		e := &logEntry{}
		r = r.WithContext(context.WithValue(r.Context(), logEntryKey{}, e))
		next.ServeHTTP(rec, r)
		s.log.Info("observability-controller: request", "method", r.Method, "route", r.Pattern,
			"status", rec.status, "ms", time.Since(start).Milliseconds(), "org", e.org, "agent", e.agent)
	})
}

// statusRecorder keeps the status a handler wrote.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// CheckOrigins refuses an allowed origin that is not scheme://host[:port],
// such as "*" or one with a path.
func CheckOrigins(origins []string) error {
	var errs []error
	for _, o := range origins {
		u, err := url.Parse(o)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
			u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.String() != o {
			errs = append(errs, fmt.Errorf("allowed origin %q must be scheme://host[:port]", o))
		}
	}
	return errors.Join(errs...)
}
