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

// Package query is observability-query: it serves the trace routes, in the
// observer's shape, to user tokens. It checks each token itself and reads only
// the token's organization.
package query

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

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

//go:embed api/openapi.yaml
var openAPI []byte

// OpenAPI describes the trace and score routes.
func OpenAPI() []byte { return openAPI }

// Server serves the trace and score routes.
type Server struct {
	traces store.TraceStore
	// scores is nil when the trace store keeps no scores.
	scores  store.ScoreStore
	users   UserTokens
	origins []string
	log     *slog.Logger
	now     func() time.Time
	module  moduleState
}

// NewServer serves traces, and their scores if the store keeps them, to users' tokens, for browsers at origins.
func NewServer(traces store.TraceStore, users UserTokens, origins []string, log *slog.Logger) *Server {
	scores, _ := traces.(store.ScoreStore)
	return &Server{traces: traces, scores: scores, users: users, origins: origins, log: log, now: time.Now}
}

// RefuseWhileOff makes the server refuse every read while module is off.
func (s *Server) RefuseWhileOff(module moduleState) *Server {
	s.module = module
	return s
}

// Handler is the routes, with CORS and the access log.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.observabilityQueryRoutes(mux)
	return s.logged(s.cors(mux))
}

// observabilityQueryRoutes registers the trace and score routes, each needing
// a user token, and /healthz, which needs none and says only that the server answers.
func (s *Server) observabilityQueryRoutes(mux *http.ServeMux) {
	h := handlers{traces: s.traces, scores: s.scores, log: s.log}
	for pattern, rt := range h.routes() {
		mux.HandleFunc("GET "+pattern, s.authorized(rt.h, rt.scores))
		mux.HandleFunc("OPTIONS "+pattern, s.preflight)
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok\n"))
	})
}

// route is a GET route's handler, and whether it reads scores, which needs the permission to read them too.
type route struct {
	h      http.HandlerFunc
	scores bool
}

// routes are the trace and score routes by path, each a GET, as the OpenAPI
// document describes them.
func (h handlers) routes() map[string]route {
	return map[string]route{
		"/traces":                                   {h: h.listTraces},
		"/traces/export":                            {h: h.exportTraces},
		"/traces/{traceId}/spans":                   {h: h.listSpans},
		"/traces/{traceId}/spans/{spanId}":          {h: h.getSpan},
		"/traces/{traceId}/scores":                  {h: h.traceScores, scores: true},
		"/monitors/{monitorId}/runs/{runId}/scores": {h: h.runScores, scores: true},
		"/monitors/{monitorId}/scores":              {h: h.monitorSummary, scores: true},
		"/monitors/{monitorId}/scores/timeseries":   {h: h.monitorSeries, scores: true},
		"/monitors/{monitorId}/scores/breakdown":    {h: h.monitorBreakdown, scores: true},
	}
}

// scopeKey carries a request's scope; grantKey carries its token's grant.
type (
	scopeKey struct{}
	grantKey struct{}
)

// scopeFrom is the request's scope, its organization from its verified token.
func scopeFrom(ctx context.Context) store.Scope {
	s, _ := ctx.Value(scopeKey{}).(store.Scope)
	return s
}

// mayReadScores reports whether the request's token may read scores.
func mayReadScores(ctx context.Context) bool {
	g, _ := ctx.Value(grantKey{}).(tokenGrant)
	return g.Scores
}

// authorized runs h with the scope of the request: the organization of its
// user token, and the project and agent it names. It answers 503 while the
// module is off or it has no keys to check a token with, 401 without a valid
// token, 403 to one that may not read traces, or scores when scores is set,
// and 400 when the project or agent is missing.
func (s *Server) authorized(h http.HandlerFunc, scores bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.module != nil && s.module.Off() {
			writeError(w, http.StatusServiceUnavailable, "the observability module is off")
			return
		}
		g, err := s.users.grant(bearer(r), s.now())
		switch {
		case errors.Is(err, errPermission):
			forbidden(w, "the permission to read traces is required")
			return
		case errors.Is(err, errNoKeys):
			writeError(w, http.StatusServiceUnavailable, "the identity provider's public keys could not be downloaded yet")
			return
		case err != nil:
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			writeError(w, http.StatusUnauthorized, "a valid user token is required")
			return
		case scores && !g.Scores:
			forbidden(w, errNoScorePermission)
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
		ctx := context.WithValue(context.WithValue(r.Context(), scopeKey{}, sc), grantKey{}, g)
		h(w, r.WithContext(ctx))
	}
}

// errNoScorePermission is the 403 to a token that may read traces but not scores.
const errNoScorePermission = "the permission to read scores is required"

// forbidden answers 403 with a bearer challenge for a missing scope.
func forbidden(w http.ResponseWriter, msg string) {
	w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope"`)
	writeError(w, http.StatusForbidden, msg)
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

// preflight answers a browser's preflight from an allowed origin, and
// refuses any other.
func (s *Server) preflight(w http.ResponseWriter, r *http.Request) {
	if w.Header().Get("Access-Control-Allow-Origin") == "" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	w.Header().Set("Access-Control-Allow-Methods", "GET")
	w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
	w.Header().Set("Access-Control-Max-Age", "600")
	w.WriteHeader(http.StatusNoContent)
}

// logEntryKey carries a request's logEntry.
type logEntryKey struct{}

// logEntry is what the access log learns of a request's scope.
type logEntry struct{ org, agent string }

// logged writes one access log line per request but /healthz: the method,
// the route pattern, the status, the duration, and the request's organization
// and agent. Never the query string or a header.
func (s *Server) logged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		e := &logEntry{}
		r = r.WithContext(context.WithValue(r.Context(), logEntryKey{}, e))
		next.ServeHTTP(rec, r)
		s.log.Info("observability-query: request", "method", r.Method, "route", r.Pattern,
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
