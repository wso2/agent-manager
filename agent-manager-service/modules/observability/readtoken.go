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

package observability

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// auditReadToken is the audit action of a read token's issue.
const auditReadToken = "read-tokens.issue"

// auditActions classify the module's audit actions. A read token is a
// credential; like the console's test API keys it is short-lived and issued
// often, so its record is written as other route records are, not before.
var auditActions = []modkit.AuditAction{
	{
		Name: auditReadToken, Class: "credential", Severity: "notice",
		Description: "Issue a read token for an agent's traces",
		Details:     map[string]string{"project": "name", "environment": "name", "expiresAt": "name"},
	},
}

// maxReadTokenBody caps a read-token request.
const maxReadTokenBody = 4 << 10

// readTokenRequest names the agent, and optionally the environment, whose
// traces a read token reads.
type readTokenRequest struct {
	Project     string `json:"project"`
	Agent       string `json:"agent"`
	Environment string `json:"environment,omitempty"`
}

// ReadToken is a read token for observability-query, and where to use it.
type ReadToken struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
	QueryURL  string    `json:"queryUrl"`
}

// readTokens mints read tokens.
type readTokens struct {
	rt       modkit.Runtime
	queryURL string
}

// mint serves POST /read-token: a read token for one agent of the caller's
// organization, the project, agent and environment named in the body. An
// unknown name answers 404, as the trace routes did.
func (h readTokens) mint(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	orgID, principal := modkit.OrgID(ctx), modkit.PrincipalFrom(ctx).User
	if orgID == "" || principal == "" {
		writeError(w, http.StatusUnauthorized, "the sign-in names no organization or user")
		return
	}
	var req readTokenRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxReadTokenBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.Project == "" || req.Agent == "" {
		writeError(w, http.StatusBadRequest, "a JSON body with project and agent names is required")
		return
	}
	core := h.rt.Core()
	org, err := core.GetOrg(ctx, orgID)
	if err != nil {
		h.lookupFailed(w, r, "organization", err)
		return
	}
	project, err := core.GetProjectByName(ctx, orgID, req.Project)
	if err != nil {
		h.lookupFailed(w, r, "project", err)
		return
	}
	agent, err := core.GetAgentByName(ctx, orgID, project.Name, req.Agent)
	if err != nil {
		h.lookupFailed(w, r, "agent", err)
		return
	}
	claims := map[string]string{
		obsproto.ClaimProjectID: project.ID, obsproto.ClaimAgentID: agent.ID,
		obsproto.ClaimOrg: org.Handle, obsproto.ClaimProject: project.Name, obsproto.ClaimAgent: agent.Name,
	}
	if req.Environment != "" {
		env, err := core.GetEnvironmentByName(ctx, orgID, req.Environment)
		if err != nil {
			h.lookupFailed(w, r, "environment", err)
			return
		}
		claims[obsproto.ClaimEnvironmentID], claims[obsproto.ClaimEnvironment] = env.ID, env.Name
		modkit.AuditDetail(ctx, "environment", env.Name)
	}
	modkit.AuditResource(ctx, "agent", agent.ID, agent.Name)
	modkit.AuditDetail(ctx, "project", project.Name)
	token, err := h.rt.IssueToken(ctx, modkit.TokenRequest{
		Subject: obsproto.UserSubject(principal), OrgID: orgID,
		Scopes: []string{obsproto.ScopeTracesRead}, Claims: claims,
	})
	if err != nil {
		h.rt.Logger().ErrorContext(ctx, "observability: minting a read token failed", "org", orgID, "agent", agent.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "failed to mint a read token")
		return
	}
	exp, err := expiry(token)
	if err != nil {
		h.rt.Logger().ErrorContext(ctx, "observability: a minted read token has no expiry", "org", orgID, "agent", agent.ID)
		writeError(w, http.StatusInternalServerError, "failed to mint a read token")
		return
	}
	modkit.AuditDetail(ctx, "expiresAt", exp.Format(time.RFC3339))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, ReadToken{Token: token, ExpiresAt: exp, QueryURL: h.queryURL})
}

// lookupFailed answers a failed lookup of what: 404 when it doesn't exist in
// the organization, else 500.
func (h readTokens) lookupFailed(w http.ResponseWriter, r *http.Request, what string, err error) {
	if errors.Is(err, modkit.ErrNotFound) {
		writeError(w, http.StatusNotFound, what+" not found")
		return
	}
	h.rt.Logger().ErrorContext(r.Context(), "observability: looking up a read token's scope failed", "what", what, "error", err)
	writeError(w, http.StatusInternalServerError, "failed to mint a read token")
}

// expiry reads the exp claim of a token this module just minted; the token
// is not verified, as it never left the server.
func expiry(token string) (time.Time, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}, errors.New("not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}, err
	}
	var c struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(payload, &c); err != nil || c.Exp == 0 {
		return time.Time{}, errors.New("no exp claim")
	}
	return time.Unix(c.Exp, 0).UTC(), nil
}

// writeError writes an error body with status.
func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": http.StatusText(status), "message": msg})
}
