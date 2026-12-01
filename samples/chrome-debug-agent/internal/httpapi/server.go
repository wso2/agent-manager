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

// Package httpapi serves the Agent Manager chat contract (POST /chat,
// GET /health on port 8000) and the session governance endpoints.
package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/harness"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/ledger"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/policy"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/session"
)

// Server holds the HTTP handlers.
type Server struct {
	Harness        *harness.Harness
	Sessions       *session.Manager
	Ledger         *ledger.Ledger
	Mode           policy.Mode
	Version        string
	RequireUser    bool
	IdentityHeader string
	Log            *slog.Logger
}

// Handler returns the router.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("POST /chat", s.chat)
	mux.HandleFunc("POST /sessions/{id}/kill", s.kill)
	mux.HandleFunc("GET /sessions/{id}/ledger", s.sessionLedger)
	return mux
}

type chatRequest struct {
	Message   string `json:"message"`
	SessionID string `json:"session_id,omitempty"`
	// Mode may lower the environment's permission mode for a new session.
	Mode string `json:"mode,omitempty"`
}

type chatResponse struct {
	Response     string `json:"response"`
	SessionID    string `json:"session_id"`
	Mode         string `json:"mode"`
	AgentVersion string `json:"agent_version"`
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": s.Version, "mode": string(s.Mode)})
}

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	user, ok := s.user(w, r)
	if !ok {
		return
	}
	var req chatRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "request body must be JSON: {\"message\": \"...\", \"session_id\": \"optional\"}")
		return
	}
	if strings.TrimSpace(req.Message) == "" {
		writeError(w, http.StatusBadRequest, "message is required")
		return
	}

	var sess *session.Session
	var err error
	if req.SessionID != "" {
		sess, err = s.Sessions.Get(req.SessionID, user)
		if errors.Is(err, session.ErrNotFound) {
			writeError(w, http.StatusNotFound, "session not found; omit session_id to start a new one")
			return
		}
	} else {
		mode := s.Mode
		if req.Mode != "" {
			m, perr := policy.ParseMode(req.Mode)
			if perr != nil {
				writeError(w, http.StatusBadRequest, perr.Error())
				return
			}
			mode = policy.Clamp(s.Mode, m)
		}
		sess, err = s.Sessions.Create(user, mode)
		if errors.Is(err, session.ErrFull) {
			writeError(w, http.StatusTooManyRequests, "the agent is busy with other sessions; try again shortly")
			return
		}
		if err == nil {
			_, _ = s.Ledger.Append(ledger.Record{SessionID: sess.ID, Phase: ledger.SessionEvent, User: user,
				Mode: string(mode), Result: "CREATED"})
		}
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if !sess.TryAcquire() {
		writeError(w, http.StatusConflict, "this session is already handling a message")
		return
	}
	defer sess.Release()

	reply, err := s.Harness.Turn(r.Context(), sess, req.Message)
	if err != nil {
		s.Log.Error("chat turn failed", "session", sess.ID, "err", err)
		writeError(w, http.StatusBadGateway, "the agent could not complete the request: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, chatResponse{Response: reply, SessionID: sess.ID, Mode: string(sess.Mode), AgentVersion: s.Version})
}

func (s *Server) kill(w http.ResponseWriter, r *http.Request) {
	user, ok := s.user(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if err := s.Sessions.Kill(id, user); err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"session_id": id, "status": "KILLED"})
}

func (s *Server) sessionLedger(w http.ResponseWriter, r *http.Request) {
	user, ok := s.user(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	recs, err := s.Ledger.Session(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the ledger")
		return
	}
	// Only the owner may read a session's ledger, including after it ended.
	owned := false
	for _, rec := range recs {
		if rec.User != "" {
			owned = rec.User == user
			break
		}
	}
	if !owned {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session_id": id, "records": recs})
}

// user returns the caller's identity: the "sub" claim of the JWT the API
// Platform Gateway validated and forwarded (OAuth policy with forwardToken).
// The token is not re-verified here, so the agent must only be reachable
// through the gateway.
func (s *Server) user(w http.ResponseWriter, r *http.Request) (string, bool) {
	sub := subject(r.Header.Get(s.IdentityHeader))
	if sub == "" {
		sub = subject(r.Header.Get("X-JWT-Assertion"))
	}
	if sub != "" {
		return sub, true
	}
	if s.RequireUser {
		writeError(w, http.StatusUnauthorized, "a user identity is required: call the agent through the gateway with an OAuth token")
		return "", false
	}
	return "anonymous", true
}

func subject(header string) string {
	tok := strings.TrimSpace(header)
	if len(tok) > 7 && strings.EqualFold(tok[:7], "bearer ") {
		tok = strings.TrimSpace(tok[7:])
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Sub string `json:"sub"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	return claims.Sub
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
