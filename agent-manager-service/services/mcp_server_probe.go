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

package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

const (
	mcpJSONRPCVersion       = "2.0"
	mcpSpecVersionJune2025  = "2025-06-18"
	mcpSpecVersionJuly2026  = "2026-07-28"
	mcpMethodServerDiscover = "server/discover"
	mcpMethodInitialize     = "initialize"
	mcpMethodInitialized    = "notifications/initialized"
	mcpMethodToolsList      = "tools/list"
	mcpMethodPromptsList    = "prompts/list"
	mcpMethodResourcesList  = "resources/list"
	mcpClientName           = "agent-manager-mcp-client"
	mcpClientVersion        = "1.0.0"
	mcpSessionHeader        = "Mcp-Session-Id"
	mcpRequestTimeout       = 10 * time.Second
	// mcpServerInfoDeadline bounds a whole fetch-server-info probe, which makes
	// several upstream calls of up to mcpRequestTimeout each.
	mcpServerInfoDeadline = 20 * time.Second
	maxMCPResponseBody    = 10 << 20
	// JSON-RPC error codes that MCP 2026-07-28 defines. Only servers on 2026-07-28 or later send
	// them; earlier servers use -32000 to -32019 for their own errors.
	mcpErrorHeaderMismatch                  = -32020
	mcpErrorMissingRequiredClientCapability = -32021
	mcpErrorUnsupportedProtocolVersion      = -32022

	// mcpServerInfoMaxInFlight caps fetch-server-info probes running at once across
	// the service; each one can hold a goroutine and an upstream connection for up
	// to mcpServerInfoDeadline.
	mcpServerInfoMaxInFlight = 32
	// mcpServerInfoMaxInFlightPerUser keeps one user from taking every slot.
	mcpServerInfoMaxInFlightPerUser = 4
)

// MCPServerProbe asks MCP servers what they offer, with the credential the caller sends. It calls only publicly
// reachable URLs, and caps the probes running at once, per caller and in all.
type MCPServerProbe struct {
	client      *http.Client
	validateURL func(ctx context.Context, rawURL string) error
	limiter     *concurrencyLimiter
	logger      *slog.Logger
}

// mcpServerInfoLimiter is shared by every probe NewMCPServerProbe returns, so the limit holds per pod.
var mcpServerInfoLimiter = newConcurrencyLimiter(mcpServerInfoMaxInFlight, mcpServerInfoMaxInFlightPerUser)

// NewMCPServerProbe returns the probe the server uses: its client connects only to public addresses, and it
// refuses a URL that is not publicly reachable before calling it.
func NewMCPServerProbe() *MCPServerProbe {
	return &MCPServerProbe{
		client: ssrf.NewClient(mcpRequestTimeout), validateURL: ssrf.ValidateURL, limiter: mcpServerInfoLimiter,
		logger: slog.Default(),
	}
}

// NewMCPServerProbeWith returns a probe that calls servers through client and checks each URL with validateURL,
// for a test whose MCP server listens on a loopback address. It has a limiter of its own.
func NewMCPServerProbeWith(client *http.Client, validateURL func(ctx context.Context, rawURL string) error) *MCPServerProbe {
	return &MCPServerProbe{
		client: client, validateURL: validateURL,
		limiter: newConcurrencyLimiter(mcpServerInfoMaxInFlight, mcpServerInfoMaxInFlightPerUser),
		logger:  slog.Default(),
	}
}

// Fetch asks the MCP server at endpointURL for its tools, prompts and resources, its info and the MCP versions it
// supports, sending headerValue in headerName when headerName is not empty. caller names who asks, for the
// per-caller limit. A URL that is not publicly reachable is ssrf.ErrInvalidURL; a probe over the limit is
// utils.ErrTooManyMCPServerProbes.
func (p *MCPServerProbe) Fetch(ctx context.Context, caller, endpointURL, headerName, headerValue string) (*models.MCPServerInfo, error) {
	release, ok := p.limiter.tryAcquire(caller)
	if !ok {
		return nil, utils.ErrTooManyMCPServerProbes
	}
	defer release()

	ctx, cancel := context.WithTimeout(ctx, mcpServerInfoDeadline)
	defer cancel()

	// Validated inside the deadline: the check resolves DNS for the host.
	if err := p.validateURL(ctx, endpointURL); err != nil {
		return nil, fmt.Errorf("%w: %w", ssrf.ErrInvalidURL, err)
	}
	return p.fetchMCPServerInfo(ctx, endpointURL, headerName, headerValue)
}

// concurrencyLimiter bounds in-flight work both overall and per key. It never
// blocks: a caller over either limit is refused at once, so a refused request
// holds nothing while it waits.
type concurrencyLimiter struct {
	mu        sync.Mutex
	maxTotal  int
	maxPerKey int
	total     int
	perKey    map[string]int
}

// newConcurrencyLimiter returns a limiter allowing maxTotal slots overall and maxPerKey per key.
func newConcurrencyLimiter(maxTotal, maxPerKey int) *concurrencyLimiter {
	return &concurrencyLimiter{maxTotal: maxTotal, maxPerKey: maxPerKey, perKey: map[string]int{}}
}

// tryAcquire takes a slot for key and returns its release func, or false when a
// limit is reached. The release func is safe to call more than once.
func (l *concurrencyLimiter) tryAcquire(key string) (func(), bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.total >= l.maxTotal || l.perKey[key] >= l.maxPerKey {
		return nil, false
	}
	l.total++
	l.perKey[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.total--
			if l.perKey[key]--; l.perKey[key] <= 0 {
				delete(l.perKey, key)
			}
		})
	}, true
}

func (p *MCPServerProbe) fetchMCPServerInfo(ctx context.Context, endpointURL string, headerName string, headerValue string) (*models.MCPServerInfo, error) {
	// discover MCP server with server/discover (MCP 2026-07-28 onwards).
	// If server answers: pick the highest MCP version both sides support. 2026-07-28 or later
	// needs no initialize. An earlier version, or none in common, still connects with initialize.
	// Server refuses: before MCP 2026-07-28. Connect with initialize.
	discoverResult, serverAnsweredDiscover, err := p.discoverMCPServer(ctx, endpointURL, headerName, headerValue)
	if err != nil {
		return nil, fmt.Errorf("failed to discover MCP server: %w", err)
	}
	if serverAnsweredDiscover {
		protocolVersion := chooseMCPVersion(discoverResult.Result.SupportedVersions)
		if !mcpVersionNeedsInitialize(protocolVersion) {
			return p.fetchToolsPromptsAndResources(ctx, endpointURL, "", headerName, headerValue, protocolVersion,
				discoverResult.Result.Meta.ServerInfo, discoverResult.Result.SupportedVersions)
		}
		// if the shared version is before 2026-07-28, or there is none, still needs initialize.
	}

	sessionID, agreedVersion, serverInfo, err := p.initializeMCPServer(ctx, endpointURL, headerName, headerValue)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize MCP server: %w", err)
	}

	notifyReq := mcpJSONRPCRequest{
		JSONRPC: mcpJSONRPCVersion,
		Method:  mcpMethodInitialized,
	}
	if _, err := p.postJSONRPCWithSession(ctx, endpointURL, notifyReq, sessionID, headerName, headerValue); err != nil {
		return nil, fmt.Errorf("failed to send notification: %w", err)
	}

	// The versions the server supports: the list from server/discover if the server answered it
	// with one (wider than the one version initialize agrees on), otherwise the version initialize
	// agreed on.
	serverVersions := []string{agreedVersion}
	if serverAnsweredDiscover && len(discoverResult.Result.SupportedVersions) > 0 {
		serverVersions = discoverResult.Result.SupportedVersions
	}

	// Server before MCP 2026-07-28: list at the version initialize asked for. Each request
	// carries the session ID that initialize gave us. mcpSpecVersionJune2025 here only selects
	// that session path; agreedVersion would be wrong, because a server agreeing on 2026-07-28 or
	// later would switch the requests to the path without a session.
	return p.fetchToolsPromptsAndResources(ctx, endpointURL, sessionID, headerName, headerValue, mcpSpecVersionJune2025,
		serverInfo, serverVersions)
}

// isMCPVersionDate reports whether a version is a real date, YYYY-MM-DD, which is how MCP numbers
// its versions. The gateway parses versions the same way and rejects the deploy otherwise, so a
// shape-only check would let "2025-13-45" through to a failed deploy.
func isMCPVersionDate(version string) bool {
	parsed, err := time.Parse(time.DateOnly, version)
	return err == nil && parsed.Format(time.DateOnly) == version
}

// obtainValidMCPVersionsFromServer cleans the MCP versions an upstream MCP server reported (in
// server/discover or initialize): it keeps only values shaped like an MCP version (a date,
// YYYY-MM-DD) and quietly drops the rest. Returns nil, which leaves the supportedVersions field out of the response, when none
// are left.
// Versions a caller stores on an MCP server are checked by the MCP server service instead.
func obtainValidMCPVersionsFromServer(versions []string) []string {
	kept := make([]string, 0, len(versions))
	for _, version := range versions {
		if isMCPVersionDate(version) {
			kept = append(kept, version)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

// fetchToolsPromptsAndResources asks the server for its tools, prompts and resources, and builds
// the response with them, the server's info and the MCP versions it supports.
// protocolVersion decides how to send each request (see postJSONRPCForVersion). A failed list is
// left out of the response, but running out of time fails the whole fetch, so a cut-off probe
// is not reported as complete.
func (p *MCPServerProbe) fetchToolsPromptsAndResources(ctx context.Context, endpointURL string, sessionID string, headerName string, headerValue string, protocolVersion string, serverInfo map[string]interface{}, serverVersions []string) (*models.MCPServerInfo, error) {
	resp := &models.MCPServerInfo{}
	resp.ServerInfo = serverInfo
	resp.SupportedVersions = obtainValidMCPVersionsFromServer(serverVersions)

	tools, toolsListed := p.fetchTools(ctx, endpointURL, sessionID, headerName, headerValue, protocolVersion)
	prompts, promptsListed := p.fetchPrompts(ctx, endpointURL, sessionID, headerName, headerValue, protocolVersion)
	resources, resourcesListed := p.fetchResources(ctx, endpointURL, sessionID, headerName, headerValue, protocolVersion)
	resp.Listed = models.MCPServerListed{Tools: toolsListed, Prompts: promptsListed, Resources: resourcesListed}
	if len(tools) > 0 {
		resp.Tools = tools
	}
	if len(prompts) > 0 {
		resp.Prompts = prompts
	}
	if len(resources) > 0 {
		resp.Resources = resources
	}

	if err := ctx.Err(); err != nil {
		// Only the deadline says the server was too slow; a cancel means the caller left.
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("%w: MCP server did not answer in time: %w", utils.ErrMCPServerUnreachable, err)
		}
		return nil, err
	}

	return resp, nil
}

// postJSONRPCForVersion sends requests based on the MCP server's expected protocol version.
//   - Before MCP 2026-07-28: the request carries the session ID taken from initialize, in the
//     Mcp-Session-Id header.
//   - MCP 2026-07-28 and later: no session. Instead the request carries the version and
//     client info in params._meta, and the version and method in HTTP headers.
func (p *MCPServerProbe) postJSONRPCForVersion(ctx context.Context, endpointURL string, req mcpJSONRPCRequest, sessionID string, headerName string, headerValue string, protocolVersion string) ([]byte, error) {
	if mcpVersionNeedsInitialize(protocolVersion) {
		return p.postJSONRPCWithSession(ctx, endpointURL, req, sessionID, headerName, headerValue)
	}

	req.Params = map[string]interface{}{"_meta": buildRequestMeta(protocolVersion)}
	body, _, err := p.postJSONRPC(ctx, endpointURL, req, "", headerName, headerValue, buildRequestHeaders(protocolVersion, req.Method))
	return body, err
}

// mcpClientSupportedSpecVersions are the MCP spec versions Agent Manager's MCP client
// supports when communicating with an MCP server.
var mcpClientSupportedSpecVersions = []string{mcpSpecVersionJune2025, "2025-11-25", mcpSpecVersionJuly2026}

// chooseMCPVersion picks the MCP version to communicate with a server in the highest version
// that both the server and Agent Manager support. It returns "" when there is none, e.g. the
// server's list is empty or has only versions Agent Manager doesn't support. Same rule as the
// Go MCP SDK's client.
func chooseMCPVersion(serverVersions []string) string {
	chosen := ""
	for _, version := range serverVersions {
		// MCP versions are dates (YYYY-MM-DD), so the larger string is the later version.
		if slices.Contains(mcpClientSupportedSpecVersions, version) && version > chosen {
			chosen = version
		}
	}
	return chosen
}

// mcpVersionNeedsInitialize reports whether an MCP version still uses the initialize handshake and
// a session: every version before 2026-07-28.
func mcpVersionNeedsInitialize(protocolVersion string) bool {
	return protocolVersion < mcpSpecVersionJuly2026
}

// buildRequestMeta builds the params._meta that MCP 2026-07-28 requires on every request.
func buildRequestMeta(protocolVersion string) map[string]interface{} {
	return map[string]interface{}{
		"io.modelcontextprotocol/protocolVersion":    protocolVersion,
		"io.modelcontextprotocol/clientInfo":         map[string]string{"name": mcpClientName, "version": mcpClientVersion},
		"io.modelcontextprotocol/clientCapabilities": map[string]interface{}{},
	}
}

// buildRequestHeaders builds the HTTP headers MCP 2026-07-28 requires on every request: the version
// and the method.
func buildRequestHeaders(protocolVersion string, method string) map[string]string {
	return map[string]string{
		"MCP-Protocol-Version": protocolVersion,
		"Mcp-Method":           method,
	}
}

// discoverMCPServer sends server/discover, the first request in MCP 2026-07-28. There are three
// outcomes:
//   - The server answers with the MCP versions it supports: returns true.
//   - The server refuses the method (see isServerDiscoverRefusal), so it is prior to
//     MCP 2026-07-28: returns false and no error.
//   - Any other error, e.g. 401, 403, 429, 5xx, unreachable, a 2xx body that isn't JSON-RPC, or a
//     2026-07-28 error (see isMCPJuly2026Error) with any status: returns the error.
func (p *MCPServerProbe) discoverMCPServer(ctx context.Context, endpointURL string, headerName string, headerValue string) (mcpServerDiscoverResult, bool, error) {
	discoverReq := mcpJSONRPCRequest{JSONRPC: mcpJSONRPCVersion, ID: 1, Method: mcpMethodServerDiscover}

	var discoverResult mcpServerDiscoverResult
	body, err := p.postJSONRPCForVersion(ctx, endpointURL, discoverReq, "", headerName, headerValue, mcpSpecVersionJuly2026)
	if err != nil {
		if isServerDiscoverRefusal(err) {
			return discoverResult, false, nil
		}
		return discoverResult, false, err
	}
	if err := json.Unmarshal(body, &discoverResult); err != nil {
		return discoverResult, false, fmt.Errorf("failed to parse server/discover response: %w, body: %s", err, string(body))
	}
	// HTTP 200 with a 2026-07-28 error, e.g. -32022 "Unsupported protocol version", comes from a
	// new server that refused this request: report it, as with a 4xx, instead of trying initialize.
	if isMCPJuly2026Error(discoverResult.Error) {
		return discoverResult, false, fmt.Errorf("server/discover failed: %s (code %d)",
			discoverResult.Error.Message, discoverResult.Error.Code)
	}
	// HTTP 200 with any other JSON-RPC error, e.g. -32601 "Method not found", is a refusal.
	serverAnswered := discoverResult.Error == nil
	return discoverResult, serverAnswered, nil
}

// isServerDiscoverRefusal reports whether a failed server/discover means "this server doesn't
// support the method", so Agent Manager should try initialize instead.
//
//	401, 403, 429                       -> no: credentials or rate limit; initialize would also fail
//	a 2026-07-28 error in the body      -> no: the server is new, e.g. it doesn't support client
//	                                       version (-32022) or rejected its headers (-32020)
//	other 4xx (e.g. 400, 404, 405)      -> yes: the server refused this request
//	5xx with a JSON-RPC error body      -> yes: the server's MCP layer refused the method
//	other 5xx                           -> no: the server is broken
//	unreachable, timeout, too large     -> no
func isServerDiscoverRefusal(err error) bool {
	var statusErr *mcpHTTPStatusError
	if !errors.As(err, &statusErr) {
		return false
	}
	rpcErr := parseJSONRPCError(statusErr.Body)
	switch {
	case statusErr.StatusCode == http.StatusForbidden, statusErr.StatusCode == http.StatusTooManyRequests:
		return false
	case isMCPJuly2026Error(rpcErr):
		return false
	case statusErr.StatusCode >= 400 && statusErr.StatusCode < 500:
		return true
	case statusErr.StatusCode >= 500:
		return rpcErr != nil
	default:
		return false
	}
}

// initializeMCPServer runs the initialize handshake (MCP before 2026-07-28). It returns the session
// ID, the MCP version the server agreed on, and the server's info.
func (p *MCPServerProbe) initializeMCPServer(ctx context.Context, endpointURL string, headerName string, headerValue string) (string, string, map[string]interface{}, error) {
	initReq := mcpJSONRPCRequest{
		JSONRPC: mcpJSONRPCVersion,
		ID:      1,
		Method:  mcpMethodInitialize,
		Params: map[string]interface{}{
			"protocolVersion": mcpSpecVersionJune2025,
			"capabilities":    map[string]interface{}{"roots": map[string]bool{"listChanged": true}},
			"clientInfo":      map[string]string{"name": mcpClientName, "version": mcpClientVersion},
		},
	}

	body, headers, err := p.postJSONRPC(ctx, endpointURL, initReq, "", headerName, headerValue, nil)
	if err != nil {
		return "", "", nil, err
	}

	var initResult mcpInitializeResult
	if err := json.Unmarshal(body, &initResult); err != nil {
		return "", "", nil, fmt.Errorf("failed to parse initialize response: %w, body: %s", err, string(body))
	}
	if initResult.Error != nil {
		return "", "", nil, fmt.Errorf("initialize request returned an error: %s", initResult.Error.Message)
	}

	return headers.Get(mcpSessionHeader), initResult.Result.ProtocolVersion, initResult.Result.ServerInfo, nil
}

func (p *MCPServerProbe) fetchTools(ctx context.Context, endpointURL string, sessionID string, headerName string, headerValue string, protocolVersion string) ([]map[string]interface{}, bool) {
	req := mcpJSONRPCRequest{JSONRPC: mcpJSONRPCVersion, ID: 2, Method: mcpMethodToolsList}
	body, err := p.postJSONRPCForVersion(ctx, endpointURL, req, sessionID, headerName, headerValue, protocolVersion)
	if err != nil {
		p.logger.Warn("Failed to fetch MCP tools, continuing with available info", "error", err)
		return nil, false
	}
	var result mcpToolsResult
	if err := json.Unmarshal(body, &result); err != nil {
		p.logger.Warn("Failed to parse MCP tools response, continuing with available info", "error", err)
		return nil, false
	}
	if result.Error != nil {
		p.logger.Warn("tools/list returned an error, continuing with available info", "error", result.Error.Message)
		return nil, false
	}
	// A missing or null list is no answer; only the array, even an empty one, is.
	return result.Result.Tools, result.Result.Tools != nil
}

func (p *MCPServerProbe) fetchPrompts(ctx context.Context, endpointURL string, sessionID string, headerName string, headerValue string, protocolVersion string) ([]map[string]interface{}, bool) {
	req := mcpJSONRPCRequest{JSONRPC: mcpJSONRPCVersion, ID: 3, Method: mcpMethodPromptsList}
	body, err := p.postJSONRPCForVersion(ctx, endpointURL, req, sessionID, headerName, headerValue, protocolVersion)
	if err != nil {
		p.logger.Warn("Failed to fetch MCP prompts, continuing with available info", "error", err)
		return nil, false
	}
	var result mcpPromptsResult
	if err := json.Unmarshal(body, &result); err != nil {
		p.logger.Warn("Failed to parse MCP prompts response, continuing with available info", "error", err)
		return nil, false
	}
	if result.Error != nil {
		p.logger.Warn("prompts/list returned an error, continuing with available info", "error", result.Error.Message)
		return nil, false
	}
	return result.Result.Prompts, result.Result.Prompts != nil
}

func (p *MCPServerProbe) fetchResources(ctx context.Context, endpointURL string, sessionID string, headerName string, headerValue string, protocolVersion string) ([]map[string]interface{}, bool) {
	req := mcpJSONRPCRequest{JSONRPC: mcpJSONRPCVersion, ID: 4, Method: mcpMethodResourcesList}
	body, err := p.postJSONRPCForVersion(ctx, endpointURL, req, sessionID, headerName, headerValue, protocolVersion)
	if err != nil {
		p.logger.Warn("Failed to fetch MCP resources, continuing with available info", "error", err)
		return nil, false
	}
	var result mcpResourcesResult
	if err := json.Unmarshal(body, &result); err != nil {
		p.logger.Warn("Failed to parse MCP resources response, continuing with available info", "error", err)
		return nil, false
	}
	if result.Error != nil {
		p.logger.Warn("resources/list returned an error, continuing with available info", "error", result.Error.Message)
		return nil, false
	}
	return result.Result.Resources, result.Result.Resources != nil
}

func (p *MCPServerProbe) postJSONRPCWithSession(ctx context.Context, endpointURL string, payload interface{}, sessionID string, headerName string, headerValue string) ([]byte, error) {
	body, _, err := p.postJSONRPC(ctx, endpointURL, payload, sessionID, headerName, headerValue, nil)
	return body, err
}

func (p *MCPServerProbe) postJSONRPC(ctx context.Context, endpointURL string, payload interface{}, sessionID string, headerName string, headerValue string, extraHeaders map[string]string) ([]byte, http.Header, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewBuffer(data))
	if err != nil {
		return nil, nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json, text/event-stream")
	setSafeHeader(httpReq.Header, headerName, headerValue)
	for name, value := range extraHeaders {
		httpReq.Header.Set(name, value)
	}
	if sessionID != "" {
		httpReq.Header.Set(mcpSessionHeader, sessionID)
	}

	resp, err := p.client.Do(httpReq)
	if err != nil {
		if errors.Is(err, ssrf.ErrInvalidURL) {
			return nil, nil, err
		}
		return nil, nil, fmt.Errorf("%w: failed to reach MCP server: %w", utils.ErrMCPServerUnreachable, err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			p.logger.Warn("Failed to close MCP server response body", "error", closeErr)
		}
	}()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMCPResponseBody+1))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read response body: %w", err)
	}
	if len(body) > maxMCPResponseBody {
		return nil, nil, fmt.Errorf("%w: response body exceeds %d bytes", utils.ErrMCPResponseTooLarge, maxMCPResponseBody)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, nil, utils.ErrMCPServerUnauthorized
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, &mcpHTTPStatusError{StatusCode: resp.StatusCode, Body: string(body)}
	}
	if isMCPEventStream(resp) {
		data, err := parseMCPEventStream(body)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to parse event stream: %w, body: %s", err, string(body))
		}
		body = data
	}

	return body, resp.Header, nil
}

func setSafeHeader(headers http.Header, headerName string, headerValue string) {
	if strings.TrimSpace(headerName) == "" {
		return
	}
	switch strings.ToLower(headerName) {
	case strings.ToLower(mcpSessionHeader), "content-type", "accept":
		return
	default:
		headers.Set(headerName, headerValue)
	}
}

func parseMCPEventStream(body []byte) ([]byte, error) {
	lines := bytes.Split(body, []byte("\n"))
	var eventData bytes.Buffer
	hasData := false
	flushEvent := func() []byte {
		if !hasData {
			return nil
		}
		data := eventData.Bytes()
		eventData.Reset()
		hasData = false
		if len(data) > 0 && !bytes.Equal(data, []byte("{}")) {
			return data
		}
		return nil
	}

	for _, line := range lines {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			if data := flushEvent(); data != nil {
				return data, nil
			}
			continue
		}
		data, ok := bytes.CutPrefix(line, []byte("data:"))
		if !ok {
			continue
		}
		data = bytes.TrimSpace(data)
		if hasData {
			eventData.WriteByte('\n')
		}
		eventData.Write(data)
		hasData = true
	}
	if data := flushEvent(); data != nil {
		return data, nil
	}
	return nil, errors.New("no data found in event stream")
}

func isMCPEventStream(resp *http.Response) bool {
	return strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream")
}

type mcpJSONRPCRequest struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      int         `json:"id,omitempty"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
}

// parseJSONRPCError returns the JSON-RPC error in a response body, or nil when the body isn't a
// JSON-RPC error response.
func parseJSONRPCError(body string) *mcpJSONRPCError {
	var response struct {
		Error *mcpJSONRPCError `json:"error"`
	}
	if json.Unmarshal([]byte(body), &response) != nil {
		return nil
	}
	return response.Error
}

// isMCPJuly2026Error reports whether a JSON-RPC error has one of the codes that only servers on
// MCP 2026-07-28 or later send (header mismatch, missing client capability, unsupported protocol
// version).
func isMCPJuly2026Error(rpcErr *mcpJSONRPCError) bool {
	if rpcErr == nil {
		return false
	}
	switch rpcErr.Code {
	case mcpErrorHeaderMismatch, mcpErrorMissingRequiredClientCapability, mcpErrorUnsupportedProtocolVersion:
		return true
	default:
		return false
	}
}

// mcpHTTPStatusError is a non-2xx answer from an MCP server, other than 401 (which is
// utils.ErrMCPServerUnauthorized). It keeps the status code so callers can decide what to do with it.
type mcpHTTPStatusError struct {
	StatusCode int
	Body       string
}

func (e *mcpHTTPStatusError) Error() string {
	return fmt.Sprintf("request failed with status %d: %s", e.StatusCode, e.Body)
}

type mcpJSONRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpServerDiscoverResult struct {
	Result struct {
		SupportedVersions []string `json:"supportedVersions"`
		Meta              struct {
			ServerInfo map[string]interface{} `json:"io.modelcontextprotocol/serverInfo"`
		} `json:"_meta"`
	} `json:"result"`
	Error *mcpJSONRPCError `json:"error"`
}

type mcpInitializeResult struct {
	Result struct {
		ProtocolVersion string                 `json:"protocolVersion"`
		ServerInfo      map[string]interface{} `json:"serverInfo"`
		Capabilities    map[string]interface{} `json:"capabilities"`
	} `json:"result"`
	Error *mcpJSONRPCError `json:"error"`
}

type mcpToolsResult struct {
	Result struct {
		Tools []map[string]interface{} `json:"tools"`
	} `json:"result"`
	Error *mcpJSONRPCError `json:"error"`
}

type mcpPromptsResult struct {
	Result struct {
		Prompts []map[string]interface{} `json:"prompts"`
	} `json:"result"`
	Error *mcpJSONRPCError `json:"error"`
}

type mcpResourcesResult struct {
	Result struct {
		Resources []map[string]interface{} `json:"resources"`
	} `json:"result"`
	Error *mcpJSONRPCError `json:"error"`
}
