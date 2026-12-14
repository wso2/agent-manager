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
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"sync"
	"time"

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
	// changed holds one channel per Changed caller.
	changed []chan struct{}
}

// NewSession heartbeats to heartbeatURL with credential through client.
func NewSession(heartbeatURL, credential, instance, version string, client *http.Client, log *slog.Logger) *Session {
	return &Session{
		heartbeatURL: heartbeatURL, credential: credential, instance: instance, version: version,
		client: client, log: log, kick: make(chan struct{}, 1),
	}
}

// Off reports whether the core says the module is off or doesn't know the
// credential.
func (s *Session) Off() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.off
}

// Changed returns a channel of the caller's own, signalled each time Off changes.
func (s *Session) Changed() <-chan struct{} {
	c := make(chan struct{}, 1)
	s.mu.Lock()
	s.changed = append(s.changed, c)
	s.mu.Unlock()
	return c
}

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
	for _, c := range s.changed {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

// Call posts in to the named endpoint with the session's token and decodes
// the answer into out. A call the core refuses with 401 (the module disabled,
// the token revoked) drops the token and asks for a heartbeat at once, so the
// loops go quiet. Any other failure, a 404 for a route this core lacks among
// them, keeps the token and is returned. The token is sent only to an https
// endpoint with no login in its URL.
func (s *Session) Call(ctx context.Context, endpoint string, in, out any) error {
	token, target, err := s.target(endpoint)
	if err != nil {
		return err
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	status, _, err := s.post(ctx, target, token, body, out)
	return s.answered(endpoint, status, err)
}

// Get reads the named endpoint with the session's token and returns its
// body, at most limit bytes. It stands by and sends the token as Call does.
func (s *Session) Get(ctx context.Context, endpoint string, limit int64) ([]byte, error) {
	token, target, err := s.target(endpoint)
	if err != nil {
		return nil, err
	}
	status, _, body, err := s.send(ctx, http.MethodGet, target, token, nil, limit)
	if err := s.answered(endpoint, status, err); err != nil {
		return nil, err
	}
	return body, nil
}

// target is the session's token and the named endpoint's URL; errStandBy
// without a token, and an error for a URL the token may not go to.
func (s *Session) target(endpoint string) (token, target string, err error) {
	s.mu.Lock()
	token, target = s.token, s.endpoints[endpoint]
	s.mu.Unlock()
	if token == "" || target == "" {
		return "", "", errStandBy
	}
	if u, err := url.Parse(target); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", "", fmt.Errorf("the core's %s endpoint is not an https URL with no login; the token was not sent", endpoint)
	}
	return token, target, nil
}

// answered turns a call's outcome into its error: a 401 stands the session by.
func (s *Session) answered(endpoint string, status int, err error) error {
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
	status, code, b, err := s.send(ctx, http.MethodPost, target, token, body, maxResponseBytes)
	if err != nil || status/100 != 2 {
		return status, code, err
	}
	if out != nil && len(b) > 0 {
		if err := json.Unmarshal(b, out); err != nil {
			return status, "", errors.New("the core's answer is not the expected JSON")
		}
	}
	return status, "", nil
}

// send sends a request, with a JSON body if any and token as a bearer if
// any, and returns a 2xx answer's body, at most limit bytes, or any other
// answer's error code. Errors name no token, credential or body.
func (s *Session) send(ctx context.Context, method, target, token string, body []byte, limit int64) (int, string, []byte, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return 0, "", nil, errors.New("invalid core URL")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, "", nil, fmt.Errorf("calling the core: %w", redact(err))
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return resp.StatusCode, "", nil, fmt.Errorf("reading the core's answer: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		var refusal struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(b, &refusal)
		return resp.StatusCode, refusal.Error, nil, nil
	}
	if int64(len(b)) > limit {
		return resp.StatusCode, "", nil, fmt.Errorf("the core's answer is over %d bytes", limit)
	}
	return resp.StatusCode, "", b, nil
}

// redact keeps a transport error's cause without the URL it was for.
func redact(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
