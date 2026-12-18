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

package controller

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/golang-jwt/jwt/v5"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

const (
	// mcpPath is where MCP clients reach the trace tools.
	mcpPath = "/mcp"
	// metadataPath is where the tools' protected-resource metadata is (RFC 9728).
	metadataPath = "/.well-known/oauth-protected-resource" + mcpPath
	// maxMCPBody caps an MCP request's body.
	maxMCPBody = 1 << 20
	// permProjectRead and permAgentRead are the core permissions that read a project and an agent.
	permProjectRead = "project:read"
	permAgentRead   = "agent:read"
)

// projectRead and agentRead are those permissions' scopes.
var (
	projectRead = "amp:" + permProjectRead
	agentRead   = "amp:" + permAgentRead
)

// mcpSetup is what the MCP server needs beside the trace routes.
type mcpSetup struct {
	names *Names
	// metadata and metadataURL are unset without a sign-in server to name.
	metadata    *oauthex.ProtectedResourceMetadata
	metadataURL string
}

// callerKey carries an MCP request's caller.
type callerKey struct{}

// caller is an MCP request's organization, from its user token, and whether
// the token may also read projects and agents, which looking up names needs.
type caller struct {
	org        string
	readsNames bool
	// scopes are the token's scopes, so a tool can check a route's permission before it looks a name up.
	scopes []string
}

// may reports whether the caller's token holds every permission in perms; the first one missing is returned.
func (c caller) may(perms ...permission) (permission, bool) {
	for _, p := range perms {
		if !slices.Contains(c.scopes, p.scope) {
			return p, false
		}
	}
	return permission{}, true
}

// ServeMCP serves the trace tools to MCP clients at /mcp, finding a
// project's and an agent's IDs with names. With an authorizationServer, it
// serves the protected-resource metadata of publicURL/mcp, which names it,
// and a 401 from /mcp points there.
func (s *Server) ServeMCP(names *Names, publicURL, authorizationServer string) *Server {
	s.mcp = &mcpSetup{names: names}
	if authorizationServer != "" {
		base := strings.TrimRight(publicURL, "/")
		s.mcp.metadata = &oauthex.ProtectedResourceMetadata{
			Resource:               base + mcpPath,
			AuthorizationServers:   []string{authorizationServer},
			BearerMethodsSupported: []string{"header"},
			ScopesSupported: []string{
				obsproto.UserTracesScope, projectRead, agentRead, obsproto.UserScoresScope, obsproto.UserMonitorReadScope,
			},
		}
		s.mcp.metadataURL = base + metadataPath
	}
	return s
}

// mcpRoutes serves /mcp, stateless, to the trace routes' user tokens, with
// tools that read through reads, and the score and run tools when the server
// serves runs and scores; and the metadata, when there is a sign-in server to
// name.
func (s *Server) mcpRoutes(mux *http.ServeMux, reads http.Handler) {
	server := mcp.NewServer(&mcp.Implementation{Name: "observability-controller", Version: "1.0.0"},
		&mcp.ServerOptions{Instructions: untrustedNotice})
	t := tools{reads: reads, names: s.mcp.names, now: s.now}
	if s.runs != nil && s.scores != nil {
		t.monitors = s.runs
	}
	t.register(server)
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	mux.Handle(mcpPath, s.mcpSignIn(h))
	if s.mcp.metadata != nil {
		mux.Handle(metadataPath, auth.ProtectedResourceMetadataHandler(s.mcp.metadata))
	}
}

// mcpSignIn passes on a request with a user token that may read traces, as
// its caller, and refuses any other as the trace routes do; the challenge
// points at the metadata when there is one.
func (s *Server) mcpSignIn(next http.Handler) http.Handler {
	challenge := ""
	if s.mcp.metadataURL != "" {
		challenge = `, resource_metadata="` + s.mcp.metadataURL + `"`
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g, missing, err := s.signIn(r, []permission{readTraces})
		if err != nil {
			refuse(w, err, missing, challenge)
			return
		}
		orgID := g.OrgID
		if e, ok := r.Context().Value(logEntryKey{}).(*logEntry); ok {
			e.org = orgID
		}
		// signIn checked this token, so its scopes are read without checking it again.
		var claims userClaims
		_, _, _ = jwt.NewParser().ParseUnverified(bearer(r), &claims)
		scopes := strings.Fields(claims.Scope)
		c := caller{org: orgID, readsNames: slices.Contains(scopes, projectRead) && slices.Contains(scopes, agentRead), scopes: scopes}
		r.Body = http.MaxBytesReader(w, r.Body, maxMCPBody)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), callerKey{}, c)))
	})
}

// read runs the trace route at target with the caller's token and returns
// its JSON body, once, as text; a refusal is a tool error with the route's message.
func (t tools) read(ctx context.Context, req *mcp.CallToolRequest, target string) (*mcp.CallToolResult, any, error) {
	return result(t.get(ctx, req, target))
}

// get is the body the trace route at target, a path under apiPrefix, answers the caller.
func (t tools) get(ctx context.Context, req *mcp.CallToolRequest, target string) ([]byte, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, apiPrefix+target, nil)
	if err != nil {
		return nil, errors.New("invalid trace or span ID")
	}
	if req.Extra != nil {
		r.Header.Set("Authorization", req.Extra.Header.Get("Authorization"))
	}
	w := &response{header: http.Header{}, status: http.StatusOK}
	t.reads.ServeHTTP(w, r)
	if w.status != http.StatusOK {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(w.body.Bytes(), &e)
		return nil, errors.New(cmp.Or(e.Message, http.StatusText(w.status)))
	}
	return w.body.Bytes(), nil
}

// result is a tool's answer: body as text, with the untrusted-content notice.
func result(body []byte, err error) (*mcp.CallToolResult, any, error) {
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.TextContent{Text: string(bytes.TrimSpace(body))},
		&mcp.TextContent{Text: untrustedNotice},
	}}, nil, nil
}

// response keeps what a trace route writes, for a tool.
type response struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (w *response) Header() http.Header         { return w.header }
func (w *response) Write(b []byte) (int, error) { return w.body.Write(b) }
func (w *response) WriteHeader(status int)      { w.status = status }
