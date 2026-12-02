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
// observer's shape, to read tokens the core mints. It checks each token
// against the keys file only and reads only the scope the token names.
package query

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

//go:embed api/openapi.yaml
var openAPI []byte

// OpenAPI describes the trace routes.
func OpenAPI() []byte { return openAPI }

// Server serves the trace routes.
type Server struct {
	traces  store.TraceStore
	keys    *Keys
	origins []string
	log     *slog.Logger
	now     func() time.Time
}

// NewServer serves traces to tokens keys verifies, for browsers at origins.
func NewServer(traces store.TraceStore, keys *Keys, origins []string, log *slog.Logger) *Server {
	return &Server{traces: traces, keys: keys, origins: origins, log: log, now: time.Now}
}

// Handler is the routes, with CORS and the access log.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.observabilityQueryRoutes(mux)
	return s.logged(s.cors(mux))
}

// observabilityQueryRoutes registers the trace routes, each needing a read
// token, and /healthz, which needs none and says only that the server answers.
func (s *Server) observabilityQueryRoutes(mux *http.ServeMux) {
	h := handlers{traces: s.traces, log: s.log}
	for pattern, route := range h.routes() {
		mux.HandleFunc("GET "+pattern, s.authorized(route))
		mux.HandleFunc("OPTIONS "+pattern, s.preflight)
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok\n"))
	})
}

// routes are the trace routes by path, each a GET, as the OpenAPI document
// describes them.
func (h handlers) routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"/traces":                          h.listTraces,
		"/traces/export":                   h.exportTraces,
		"/traces/{traceId}/spans":          h.listSpans,
		"/traces/{traceId}/spans/{spanId}": h.getSpan,
	}
}

// scopeKey carries a request's token scope.
type scopeKey struct{}

// scopeFrom is the scope of the request's verified token.
func scopeFrom(ctx context.Context) store.Scope {
	s, _ := ctx.Value(scopeKey{}).(store.Scope)
	return s
}

// authorized runs h with the scope of the request's read token: 401 without
// a valid one, 403 when the request names another scope than the token's.
func (s *Server) authorized(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw, ok := bearer(r)
		var sc store.Scope
		var user string
		var err error
		if ok {
			sc, user, err = s.keys.verify(raw, s.now())
		}
		if !ok || err != nil {
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			writeError(w, http.StatusUnauthorized, "a valid read token is required")
			return
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid query")
			return
		}
		if e, ok := r.Context().Value(logEntryKey{}).(*logEntry); ok {
			e.org, e.agent = sc.OrgID, sc.AgentID
			if len(user) == 36 && uuid.Validate(user) == nil {
				e.user = user
			}
		}
		if p := mismatch(query, sc); p != "" {
			writeError(w, http.StatusForbidden, fmt.Sprintf("%s is not the read token's", p))
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), scopeKey{}, sc)))
	}
}

// bearer is the request's bearer token; the token is never taken from the
// query or a cookie.
func bearer(r *http.Request) (string, bool) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	return strings.TrimSpace(token), true
}

// mismatch names the first scope parameter the request sends that differs
// from the token's, or "".
func mismatch(query url.Values, s store.Scope) string {
	for _, p := range []struct{ name, want string }{
		{"organization", s.Names.Org},
		{"project", s.Names.Project},
		{"agent", s.Names.Agent},
		{"environment", s.Names.Environment},
	} {
		if query.Has(p.name) && query.Get(p.name) != p.want {
			return p.name
		}
	}
	return ""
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

// logEntry is what the access log learns from a request's token.
type logEntry struct{ org, agent, user string }

// logged writes one access log line per request but /healthz: the method,
// the route pattern, the status, the duration, the token's organization and
// agent, and its user when that is a UUID. Never the query string or a header.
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
		attrs := []any{
			"method", r.Method, "route", r.Pattern, "status", rec.status,
			"ms", time.Since(start).Milliseconds(), "org", e.org, "agent", e.agent,
		}
		if e.user != "" {
			attrs = append(attrs, "user", e.user)
		}
		s.log.Info("observability-query: request", attrs...)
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
