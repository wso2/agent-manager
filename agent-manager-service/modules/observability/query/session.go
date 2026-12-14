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

package query

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

const (
	// heartbeatInterval is how often a connected session heartbeats.
	heartbeatInterval = 10 * time.Second
	// minRetry and maxRetry bound the wait after a failed heartbeat.
	minRetry = 2 * time.Second
	maxRetry = time.Minute
	// maxResponseBytes caps a body read from the core.
	maxResponseBytes = 64 << 10
	// refusalsToTurnOff is how many heartbeats in a row the core refuses
	// with module_inactive or invalid_credential before the module counts
	// as off.
	refusalsToTurnOff = 2
)

// errStandBy is a call the core refused because the session has no live
// token, the module is disabled, or the token was refused.
var errStandBy = errors.New("standing by: the core refused the call")

// offCode reports whether code says the module is off or the credential
// unknown.
func offCode(code string) bool {
	return code == obsproto.ModuleInactive || code == obsproto.CredentialRefused
}

// Session keeps observability-query registered with the core: it heartbeats
// with its credential and keeps the short-lived token and the endpoint URLs
// it gets back. While the core refuses heartbeats (the module off, the
// credential revoked) it stands by with no token, and after two such
// refusals in a row the module counts as off until a heartbeat succeeds.
type Session struct {
	heartbeatURL string
	credential   string
	instance     string
	version      string
	client       *http.Client
	log          *slog.Logger

	mu        sync.Mutex
	token     string
	endpoints map[string]string
	connected bool
	refused   bool
	kick      chan struct{}
	// refusals counts heartbeats in a row refused with an off code.
	refusals int
	off      bool
	changed  chan struct{}
	// org is the organization the core's tokens name, "" for the shared
	// plane; orgKnown is false until a heartbeat or orgFile says.
	org      string
	orgKnown bool
	// orgFile keeps org across restarts; empty, nothing does.
	orgFile string
}

// NewSession heartbeats to heartbeatURL with credential through client.
func NewSession(heartbeatURL, credential, instance, version string, client *http.Client, log *slog.Logger) *Session {
	return &Session{
		heartbeatURL: heartbeatURL, credential: credential, instance: instance, version: version,
		client: client, log: log, kick: make(chan struct{}, 1), changed: make(chan struct{}, 1),
	}
}

// planeOrg is what the org file holds.
type planeOrg struct {
	OrgID string `json:"orgId"`
}

// KeepOrgIn keeps the organization the session serves in path, and starts
// with the one saved there, so reads are checked after a restart while the
// core is down. A file that can't be read is left for the next heartbeat.
func (s *Session) KeepOrgIn(path string) *Session {
	s.orgFile = path
	b, err := os.ReadFile(path) //nolint:gosec // the operator names the folder
	if errors.Is(err, fs.ErrNotExist) {
		return s
	}
	var saved planeOrg
	if err == nil {
		err = json.Unmarshal(b, &saved)
	}
	if err != nil {
		s.log.Warn("observability-query: the saved organization can't be read; waiting for a heartbeat", "file", path)
		return s
	}
	s.org, s.orgKnown = saved.OrgID, true
	return s
}

// Org is the organization this plane serves: "" for the shared plane, which
// serves every organization with no plane of its own. known is false until a
// heartbeat, or the org file, says.
func (s *Session) Org() (org string, known bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.org, s.orgKnown
}

// Serves reports whether this plane may act for orgID: an organization's own
// plane for that organization only, the shared plane for any, and neither
// before it knows which it is.
func (s *Session) Serves(orgID string) bool {
	org, known := s.Org()
	return known && orgID != "" && (org == "" || org == orgID)
}

// tokenOrg is the organization a token from the core names, read without
// checking its signature: it came from the core over the checked connection.
func tokenOrg(token string) (string, error) {
	var c struct {
		jwt.RegisteredClaims
		OrgID string `json:"org_id"`
	}
	if _, _, err := jwt.NewParser().ParseUnverified(token, &c); err != nil {
		return "", errors.New("the core's token is not a JWT")
	}
	return c.OrgID, nil
}

// setOrg keeps org as the organization this plane serves, and saves it
// when it changed. Call it holding mu.
func (s *Session) setOrg(org string) {
	if s.orgKnown && s.org == org {
		return
	}
	s.org, s.orgKnown = org, true
	if org == "" {
		s.log.Info("observability-query: this is the shared plane: it serves every organization with no plane of its own")
	} else {
		s.log.Info("observability-query: this is an organization's own plane: it serves that organization alone", "org", org)
	}
	if s.orgFile == "" {
		return
	}
	b, err := json.Marshal(planeOrg{OrgID: org})
	if err == nil {
		err = writePrivate(s.orgFile, b)
	}
	if err != nil {
		s.log.Warn("observability-query: saving the organization this plane serves failed", "error", err)
	}
}

// Off reports whether the core says the module is off or doesn't know the
// credential.
func (s *Session) Off() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.off
}

// Changed is signalled each time Off changes.
func (s *Session) Changed() <-chan struct{} { return s.changed }

// Run heartbeats until ctx ends.
func (s *Session) Run(ctx context.Context) {
	failures := 0
	for {
		wait := heartbeatInterval
		if err := s.beat(ctx); err != nil {
			failures++
			wait = s.retryWait(failures)
		} else {
			failures = 0
		}
		select {
		case <-ctx.Done():
			return
		case <-s.kick:
		case <-time.After(wait):
		}
	}
}

// retryWait is the wait after failures failed heartbeats in a row: the
// backoff, but at most heartbeatInterval after a refusal with an off code or
// while the module is off, so turning it off or on is seen soon.
func (s *Session) retryWait(failures int) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	wait := backoff(failures)
	if s.off || s.refusals > 0 {
		wait = min(wait, heartbeatInterval)
	}
	return wait
}

// backoff is the wait after n failed heartbeats in a row: doubling from
// minRetry up to maxRetry, with jitter, so instances don't retry together.
func backoff(n int) time.Duration {
	d := minRetry << min(n-1, 5)
	d = min(d, maxRetry)
	return d/2 + rand.N(d/2+1) //nolint:gosec // jitter, not a secret
}

// beat sends one heartbeat and keeps its token and endpoints.
func (s *Session) beat(ctx context.Context) error {
	body, err := json.Marshal(map[string]string{
		"credential": s.credential, "instance": s.instance, "protocol": obsproto.Protocol, "version": s.version,
	})
	if err != nil {
		return err
	}
	var resp struct {
		Token     string            `json:"token"`
		Endpoints map[string]string `json:"endpoints"`
	}
	status, code, err := s.post(ctx, s.heartbeatURL, "", body, &resp)
	if err == nil && (status != http.StatusOK || resp.Token == "") {
		err = fmt.Errorf("the core answered the heartbeat with %d", status)
	}
	var org string
	if err == nil {
		org, err = tokenOrg(resp.Token)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		switch refused := status == http.StatusUnauthorized && code == obsproto.CredentialRefused; {
		case refused && !s.refused:
			s.log.Warn("observability-query: amp-api doesn't accept observability-query's credential; rerun observability-credential")
			s.refused = true
		case !refused && s.connected:
			s.log.Warn("observability-query: heartbeat refused, standing by", "error", err)
		}
		s.token, s.endpoints, s.connected = "", nil, false
		s.tally(status == http.StatusUnauthorized && offCode(code))
		return err
	}
	if !s.connected {
		s.log.Info("observability-query: connected to the core", "instance", s.instance)
	}
	s.token, s.endpoints, s.connected, s.refused = resp.Token, resp.Endpoints, true, false
	s.refusals = 0
	s.setOrg(org)
	if s.off {
		s.log.Info("observability-query: amp-api accepts observability-query again; accepting agent keys and reads")
		s.setOff(false)
	}
	return nil
}

// tally counts a failed heartbeat: an off refusal adds one, anything else
// starts over. The second in a row turns the module off. Call it holding mu.
func (s *Session) tally(off bool) {
	if !off {
		s.refusals = 0
		return
	}
	s.refusals++
	if s.refusals >= refusalsToTurnOff && !s.off {
		s.log.Warn("observability-query: amp-api says the observability module is off or doesn't know observability-query's credential; refusing agent keys and reads until it accepts a heartbeat")
		s.setOff(true)
	}
}

// setOff sets off and signals Changed. Call it holding mu.
func (s *Session) setOff(off bool) {
	s.off = off
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

// Call posts in to the named endpoint with the session's token and decodes
// the answer into out. A call the core refuses with 401 (the module disabled,
// the token revoked) drops the token and asks for a heartbeat at once, so the
// loops go quiet. Any other failure, a 404 for a route this core lacks among
// them, keeps the token and is returned. The token is sent only to an https
// endpoint with no login in its URL.
func (s *Session) Call(ctx context.Context, endpoint string, in, out any) error {
	s.mu.Lock()
	token, target := s.token, s.endpoints[endpoint]
	s.mu.Unlock()
	if token == "" || target == "" {
		return errStandBy
	}
	if u, err := url.Parse(target); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return fmt.Errorf("the core's %s endpoint is not an https URL with no login; the token was not sent", endpoint)
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	status, _, err := s.post(ctx, target, token, body, out)
	switch {
	case err != nil:
		return err
	case status == http.StatusUnauthorized:
		s.standBy()
		return errStandBy
	case status/100 != 2:
		return fmt.Errorf("the core answered %s with %d", endpoint, status)
	}
	return nil
}

// ready reports whether the session holds a token.
func (s *Session) ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token != ""
}

// standBy drops the token and asks for a heartbeat.
func (s *Session) standBy() {
	s.mu.Lock()
	s.token = ""
	s.mu.Unlock()
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// post sends a JSON body, with token as a bearer if any, decodes a 2xx JSON
// answer into out, and returns the error code of any other answer. Errors
// name no token, credential or body.
func (s *Session) post(ctx context.Context, target, token string, body []byte, out any) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return 0, "", errors.New("invalid core URL")
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("calling the core: %w", redact(err))
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return resp.StatusCode, "", fmt.Errorf("reading the core's answer: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		var refusal struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(b, &refusal)
		return resp.StatusCode, refusal.Error, nil
	}
	if out != nil && len(b) > 0 {
		if err := json.Unmarshal(b, out); err != nil {
			return resp.StatusCode, "", errors.New("the core's answer is not the expected JSON")
		}
	}
	return resp.StatusCode, "", nil
}

// redact keeps a transport error's cause without the URL it was for.
func redact(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
