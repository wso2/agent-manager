// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package controllers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/logger"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// A self-hosted gateway runs outside the cluster, so the log pipeline never
// reads its container output and its traffic would be missing from the audit
// trail. Its traffic_logging "http" sink can POST the same lines here instead.
// Agent Manager writes each accepted line to its own stdout, where the
// observability extension's Fluent Bit picks it up by the relay prefix (and
// only from this service's container) and indexes it as a gateway record.
//
// A relayed line is decoded into the traffic-log schema (relayedTrafficLog)
// and encoded again, so only the gateway's known fields, with their types,
// reach the shared audit indices: a gateway cannot add top-level fields or
// change a field's type there, which would claim a mapping in the day's index
// and make every other organization's records fail to index.
const (
	trafficLogRelayMaxBody = 2 << 20
	// trafficLogRelayMaxLines bounds one batch. The sink's batch_max_events
	// defaults to 100.
	trafficLogRelayMaxLines = 1000
	// trafficLogRelayMaxLine bounds a line as read. Longer lines are skipped.
	trafficLogRelayMaxLine = 256 << 10
	// trafficLogRelayMaxOut bounds a line as written. The container runtime
	// splits a log line longer than 16 KiB into partial records; keeping every
	// relayed line under that means no fragment of one can be read as a line
	// of its own. A traffic-log line without headers and bodies is a few KiB.
	trafficLogRelayMaxOut = 16000
	// trafficLogRelayPrefix opens every relayed line. Fluent Bit routes on
	// it, so it is the exact start of the line: component first, then the
	// relay marker. A gateway's own lines start {"component":"pol", and are
	// only accepted from gateway containers.
	trafficLogRelayPrefix = `{"component":"pol","relayedBy":"agent-manager"`
	// A line's own timestamp becomes the record's event time. A gateway may
	// hold lines while Agent Manager is unreachable, so older lines are
	// accepted for a day; a line from the future is not.
	trafficLogRelayMaxAge  = 24 * time.Hour
	trafficLogRelayMaxSkew = 5 * time.Minute
)

// The traffic-log line's schema, as the gateway writes it (TrafficLogEvent in
// the gateway's policy engine). Request/response headers and bodies are
// deliberately absent: they are not audit data. The free-form maps
// (properties, auth.claims, mcp.serverInfo) are flat_object fields in the
// index template, so their keys never become mappings.
type relayedTrafficLog struct {
	Component     string               `json:"component"`
	RelayedBy     string               `json:"relayedBy"`
	EventID       string               `json:"eventId,omitempty"`
	Seq           uint64               `json:"seq,omitempty"`
	Timestamp     string               `json:"timestamp"`
	CorrelationID string               `json:"correlationId,omitempty"`
	Gateway       relayedGateway       `json:"gateway"`
	Status        int                  `json:"status,omitempty"`
	API           *relayedAPI          `json:"api,omitempty"`
	Operation     *relayedOperation    `json:"operation,omitempty"`
	Target        *relayedTarget       `json:"target,omitempty"`
	Application   *relayedApplication  `json:"application,omitempty"`
	Client        *relayedClient       `json:"client,omitempty"`
	Auth          *relayedAuth         `json:"auth,omitempty"`
	Decision      *relayedDecision     `json:"decision,omitempty"`
	ErrorType     string               `json:"errorType,omitempty"`
	Error         *relayedError        `json:"error,omitempty"`
	Guardrail     *relayedGuardrail    `json:"guardrail,omitempty"`
	AI            *relayedAI           `json:"ai,omitempty"`
	MCP           *relayedMCP          `json:"mcp,omitempty"`
	A2A           *relayedA2A          `json:"a2a,omitempty"`
	GraphQL       *relayedGraphQL      `json:"graphql,omitempty"`
	Subscription  *relayedSubscription `json:"subscription,omitempty"`
	Latencies     *relayedLatencies    `json:"latencies,omitempty"`
	Properties    map[string]any       `json:"properties,omitempty"`
}

type relayedGateway struct {
	ID           string `json:"id"`
	Organization string `json:"organization"`
	Environment  string `json:"environment,omitempty"`
}

type relayedAPI struct {
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Version   string `json:"version,omitempty"`
	Context   string `json:"context,omitempty"`
	Kind      string `json:"kind,omitempty"`
	ProjectID string `json:"projectId,omitempty"`
}

type relayedOperation struct {
	Method       string `json:"method,omitempty"`
	Path         string `json:"path,omitempty"`
	PathTemplate string `json:"pathTemplate,omitempty"`
}

type relayedTarget struct {
	StatusCode  int    `json:"statusCode,omitempty"`
	Destination string `json:"destination,omitempty"`
}

type relayedApplication struct {
	ID      string `json:"id,omitempty"`
	Name    string `json:"name,omitempty"`
	Owner   string `json:"owner,omitempty"`
	KeyType string `json:"keyType,omitempty"`
}

type relayedClient struct {
	IP        string `json:"ip,omitempty"`
	PeerIP    string `json:"peerIp,omitempty"`
	UserAgent string `json:"userAgent,omitempty"`
}

type relayedAuth struct {
	Subject       string         `json:"subject,omitempty"`
	Authenticated *bool          `json:"authenticated,omitempty"`
	Type          string         `json:"type,omitempty"`
	Issuer        string         `json:"issuer,omitempty"`
	ClientID      string         `json:"clientId,omitempty"`
	TokenID       string         `json:"tokenId,omitempty"`
	Audience      []string       `json:"audience,omitempty"`
	Scopes        []string       `json:"scopes,omitempty"`
	Authorized    *bool          `json:"authorized,omitempty"`
	Claims        map[string]any `json:"claims,omitempty"`
}

type relayedDecision struct {
	TerminalReason string           `json:"terminalReason,omitempty"`
	DeniedBy       *relayedDeniedBy `json:"deniedBy,omitempty"`
}

type relayedDeniedBy struct {
	Policy  string `json:"policy,omitempty"`
	Version string `json:"version,omitempty"`
	Phase   string `json:"phase,omitempty"`
}

type relayedError struct {
	ErrorCode      int                    `json:"errorCode"`
	ErrorMessage   string                 `json:"errorMessage"`
	Wso2ErrorCode  int                    `json:"wso2ErrorCode,omitempty"`
	Type           string                 `json:"type,omitempty"`
	Direction      string                 `json:"direction,omitempty"`
	Summary        string                 `json:"summary,omitempty"`
	Policy         string                 `json:"policy,omitempty"`
	PolicyPhase    string                 `json:"policyPhase,omitempty"`
	Source         string                 `json:"source,omitempty"`
	OriginalStatus int                    `json:"originalStatus,omitempty"`
	Guardrail      *relayedErrorGuardrail `json:"guardrail,omitempty"`
	JSONRPCCode    int                    `json:"jsonRpcCode,omitempty"`
}

type relayedErrorGuardrail struct {
	Name   string `json:"name,omitempty"`
	Action string `json:"action,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type relayedGuardrail struct {
	Hit  bool   `json:"hit"`
	Name string `json:"name,omitempty"`
}

type relayedAI struct {
	Provider         string `json:"provider,omitempty"`
	ProviderVersion  string `json:"providerVersion,omitempty"`
	Model            string `json:"model,omitempty"`
	RequestModel     string `json:"requestModel,omitempty"`
	PromptTokens     int    `json:"promptTokens,omitempty"`
	CompletionTokens int    `json:"completionTokens,omitempty"`
	TotalTokens      int    `json:"totalTokens,omitempty"`
	// Cost is any on the gateway: a number, or the raw x-llm-cost text when it
	// did not parse. Only a number is kept (cost is a double in the index).
	Cost             relayedNumber `json:"cost,omitzero"`
	ModelHandle      string        `json:"modelHandle,omitempty"`
	ModelName        string        `json:"modelName,omitempty"`
	ModelTarget      string        `json:"modelTarget,omitempty"`
	ProviderHandle   string        `json:"providerHandle,omitempty"`
	ProviderTemplate string        `json:"providerTemplate,omitempty"`
}

type relayedMCP struct {
	Method      string             `json:"method,omitempty"`
	ID          string             `json:"id,omitempty"`
	Capability  string             `json:"capability,omitempty"`
	Name        string             `json:"name,omitempty"`
	ResourceURI string             `json:"resourceUri,omitempty"`
	SessionID   string             `json:"sessionId,omitempty"`
	ClientInfo  *relayedClientInfo `json:"clientInfo,omitempty"`
	IsError     *bool              `json:"isError,omitempty"`
	// ErrorCode is a JSON-RPC error code: a number, or a string on servers
	// that send one. It is a keyword in the index, so either is kept as text.
	ErrorCode  relayedScalar `json:"errorCode,omitempty"`
	ResultType string        `json:"resultType,omitempty"`
	// ServerInfo is any on the gateway; only an object is kept (flat_object).
	ServerInfo relayedObject `json:"serverInfo,omitempty"`
}

type relayedClientInfo struct {
	RequestedProtocolVersion string `json:"requestedProtocolVersion,omitempty"`
	Name                     string `json:"name,omitempty"`
	Version                  string `json:"version,omitempty"`
}

// relayedA2A is the gateway's dto.A2AAnalytics, with its embedded request and
// response analytics flattened as encoding/json flattens them.
type relayedA2A struct {
	RequestType     string `json:"requestType,omitempty"`
	Operation       string `json:"operation,omitempty"`
	Transport       string `json:"transport,omitempty"`
	ProtocolVersion string `json:"protocolVersion,omitempty"`
	// A2ARequestAnalytics
	MessageID         string `json:"messageId,omitempty"`
	TaskID            string `json:"taskId,omitempty"`
	ContextID         string `json:"contextId,omitempty"`
	InputPartCount    *int   `json:"inputPartCount,omitempty"`
	ReturnImmediately *bool  `json:"returnImmediately,omitempty"`
	HistoryLength     *int   `json:"historyLength,omitempty"`
	// A2AResponseAnalytics
	IsError            *bool  `json:"isError,omitempty"`
	ErrorCode          *int   `json:"errorCode,omitempty"`
	IsStreaming        *bool  `json:"isStreaming,omitempty"`
	TimeToFirstEventMs *int64 `json:"timeToFirstEventMs,omitempty"`
	StreamDurationMs   *int64 `json:"streamDurationMs,omitempty"`
	PayloadType        string `json:"payloadType,omitempty"`
	ResponseTaskID     string `json:"responseTaskId,omitempty"`
	ResponseContextID  string `json:"responseContextId,omitempty"`
	TaskState          string `json:"taskState,omitempty"`

	Terminal      *bool  `json:"terminal,omitempty"`
	Outcome       string `json:"outcome,omitempty"`
	FailureOrigin string `json:"failureOrigin,omitempty"`
}

type relayedGraphQL struct {
	OperationName string `json:"operationName,omitempty"`
	OperationType string `json:"operationType,omitempty"`
	RequestType   string `json:"requestType,omitempty"`
	IsBatched     *bool  `json:"isBatched,omitempty"`
	IsError       *bool  `json:"isError,omitempty"`
}

type relayedSubscription struct {
	BillingSubscriptionID string `json:"billingSubscriptionId,omitempty"`
	BillingCustomerID     string `json:"billingCustomerId,omitempty"`
	PlanName              string `json:"planName,omitempty"`
	Status                string `json:"status,omitempty"`
}

type relayedLatencies struct {
	DurationUs                 int64 `json:"durationUs"`
	RequestMediationLatencyUs  int64 `json:"requestMediationLatencyUs"`
	ResponseMediationLatencyUs int64 `json:"responseMediationLatencyUs"`
	BackendLatencyUs           int64 `json:"backendLatencyUs"`
}

// relayedNumber keeps a JSON number and drops any other value, so a field the
// gateway types as any is never rejected and never changes type in the index.
type relayedNumber struct{ v *float64 }

func (n *relayedNumber) UnmarshalJSON(b []byte) error {
	var f float64
	if json.Unmarshal(b, &f) == nil {
		n.v = &f
	}
	return nil
}

func (n relayedNumber) MarshalJSON() ([]byte, error) {
	if n.v == nil {
		return []byte("null"), nil
	}
	return json.Marshal(*n.v)
}

// IsZero omits a non-number cost (the field is tagged omitzero).
func (n relayedNumber) IsZero() bool { return n.v == nil }

// relayedObject keeps a JSON object and drops any other value.
type relayedObject map[string]any

func (o *relayedObject) UnmarshalJSON(b []byte) error {
	var m map[string]any
	if json.Unmarshal(b, &m) == nil {
		*o = m
	}
	return nil
}

// relayedScalar accepts a JSON number or string and keeps it as text.
type relayedScalar string

func (s *relayedScalar) UnmarshalJSON(b []byte) error {
	var str string
	if err := json.Unmarshal(b, &str); err == nil {
		*s = relayedScalar(str)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return errors.New("errorCode is neither a number nor a string")
	}
	*s = relayedScalar(n.String())
	return nil
}

// trafficLogRelayWriter writes relayed lines whole: one Write per batch,
// under a lock, so concurrent batches never interleave inside a line.
type trafficLogRelayWriter struct {
	mu  sync.Mutex
	out io.Writer
}

func newTrafficLogRelayWriter(out io.Writer) *trafficLogRelayWriter {
	return &trafficLogRelayWriter{out: out}
}

func (w *trafficLogRelayWriter) write(lines [][]byte) error {
	var buf bytes.Buffer
	for _, l := range lines {
		buf.Write(l)
		buf.WriteByte('\n')
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	_, err := w.out.Write(buf.Bytes())
	return err
}

// trafficLogRelayLimits bounds what the relay accepts, per gateway and in
// total: each gateway's sink posts a batch every flush interval (5s by
// default), so a steady rate of a few batches a second is generous, and a
// gateway over it is told to back off (429, which its sink retries).
type trafficLogRelayLimits struct {
	mu       sync.Mutex
	gateways map[string]*rate.Limiter
	inFlight chan struct{}
}

const (
	trafficLogRelayRatePerGateway  = 2
	trafficLogRelayBurstPerGateway = 10
	trafficLogRelayMaxInFlight     = 8
	trafficLogRelayMaxGateways     = 10000
)

func newTrafficLogRelayLimits() *trafficLogRelayLimits {
	return &trafficLogRelayLimits{
		gateways: map[string]*rate.Limiter{},
		inFlight: make(chan struct{}, trafficLogRelayMaxInFlight),
	}
}

// admit reports whether the gateway may relay a batch now, and the function
// that releases its in-flight slot.
func (l *trafficLogRelayLimits) admit(gatewayID string) (func(), bool) {
	l.mu.Lock()
	lim, ok := l.gateways[gatewayID]
	if !ok {
		if len(l.gateways) >= trafficLogRelayMaxGateways {
			l.gateways = map[string]*rate.Limiter{}
		}
		lim = rate.NewLimiter(trafficLogRelayRatePerGateway, trafficLogRelayBurstPerGateway)
		l.gateways[gatewayID] = lim
	}
	l.mu.Unlock()
	if !lim.Allow() {
		return nil, false
	}
	select {
	case l.inFlight <- struct{}{}:
		return func() { <-l.inFlight }, true
	default:
		return nil, false
	}
}

// orgHandleCache keeps the organization handle of an OU for a few minutes:
// a self-hosted gateway posts every few seconds, and the handle comes from
// ThunderID.
type orgHandleCache struct {
	mu      sync.Mutex
	lookup  middleware.OUHandleLookup
	entries map[string]orgHandleEntry
	now     func() time.Time
}

type orgHandleEntry struct {
	handle  string
	expires time.Time
}

const orgHandleCacheTTL = 5 * time.Minute

func newOrgHandleCache(lookup middleware.OUHandleLookup) *orgHandleCache {
	return &orgHandleCache{lookup: lookup, entries: map[string]orgHandleEntry{}, now: time.Now}
}

func (c *orgHandleCache) get(ctx context.Context, ouID string) (string, error) {
	now := c.now()
	c.mu.Lock()
	if e, ok := c.entries[ouID]; ok && now.Before(e.expires) {
		c.mu.Unlock()
		return e.handle, nil
	}
	c.mu.Unlock()
	handle, err := c.lookup(ctx, ouID)
	if err != nil || handle == "" {
		return "", err
	}
	c.mu.Lock()
	if len(c.entries) >= trafficLogRelayMaxGateways {
		c.entries = map[string]orgHandleEntry{}
	}
	c.entries[ouID] = orgHandleEntry{handle: handle, expires: now.Add(orgHandleCacheTTL)}
	c.mu.Unlock()
	return handle, nil
}

type trafficLogRelayResponse struct {
	Accepted int `json:"accepted"`
	Rejected int `json:"rejected"`
}

// IngestTrafficLogs handles POST /api/internal/v1/gateways/traffic-logs: a
// batch of newline-delimited traffic-log lines from a self-hosted gateway.
//
// The gateway is authenticated by its token (the api-key header, as on every
// internal route), and the org a line belongs to is taken from that token:
// whatever the line says, its gateway block is replaced by the authenticated
// gateway's id and its organization's handle. A line that is not a valid
// traffic-log record is rejected and counted; the rest of the batch is still
// accepted, because the gateway's sink drops a whole batch on a 4xx.
func (c *gatewayInternalController) IngestTrafficLogs(w http.ResponseWriter, r *http.Request) {
	identity, ok := c.authenticateGateway(w, r, "traffic-log-relay")
	if !ok {
		return
	}
	c.relayTrafficLogs(w, r, identity)
}

// relayTrafficLogs relays the batch of an authenticated gateway.
func (c *gatewayInternalController) relayTrafficLogs(w http.ResponseWriter, r *http.Request, identity gatewayIdentity) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	if identity.Hosting != models.GatewayHostingSelfHosted {
		// A managed gateway's lines are already collected in-cluster; relaying
		// them too would index every request twice.
		http.Error(w, "Only self-hosted gateways relay traffic logs", http.StatusForbidden)
		return
	}
	if c.orgHandles == nil || c.trafficLogLimits == nil {
		http.Error(w, "Traffic-log relay is not available", http.StatusServiceUnavailable)
		return
	}
	release, admitted := c.trafficLogLimits.admit(identity.ID)
	if !admitted {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "Too many traffic-log batches; retry later", http.StatusTooManyRequests)
		return
	}
	defer release()
	orgHandle, err := c.orgHandles.get(ctx, identity.OUID)
	if err != nil || orgHandle == "" {
		// 5xx: the gateway's sink retries the batch.
		log.Error("Failed to resolve the gateway's organization for the traffic-log relay",
			"gatewayID", identity.ID, "error", err)
		http.Error(w, "Failed to resolve the gateway's organization", http.StatusServiceUnavailable)
		return
	}

	reader := bufio.NewReaderSize(http.MaxBytesReader(w, r.Body, trafficLogRelayMaxBody), 64<<10)
	now := time.Now()
	var lines [][]byte
	rejected, seen := 0, 0
	for {
		raw, tooLong, err := readRelayLine(reader)
		if len(bytes.TrimSpace(raw)) > 0 || tooLong {
			seen++
			if seen > trafficLogRelayMaxLines {
				http.Error(w, "Too many lines in one batch", http.StatusRequestEntityTooLarge)
				return
			}
			if out, ok := relayTrafficLogLine(bytes.TrimSpace(raw), identity.ID, orgHandle, now); ok && !tooLong {
				lines = append(lines, out)
			} else {
				rejected++
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				http.Error(w, "Batch too large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "Failed to read the batch", http.StatusBadRequest)
			return
		}
	}
	if len(lines) == 0 {
		// Nothing in the batch is a traffic-log record, or the batch is empty:
		// a misconfigured sink (the gateway's sink never posts an empty batch).
		// A 4xx makes the sink drop it and the failure visible in its metrics.
		http.Error(w, "No line in the batch is a traffic-log record", http.StatusBadRequest)
		return
	}
	if err := c.trafficLogOut.write(lines); err != nil {
		log.Error("Failed to write relayed traffic-log lines", "gatewayID", identity.ID, "error", err)
		http.Error(w, "Failed to accept the batch", http.StatusServiceUnavailable)
		return
	}
	if rejected > 0 {
		log.Warn("Rejected relayed traffic-log lines", "gatewayID", identity.ID, "rejected", rejected)
	}
	utils.WriteSuccessResponse(w, http.StatusAccepted, trafficLogRelayResponse{Accepted: len(lines), Rejected: rejected})
}

// readRelayLine reads one line. A line longer than trafficLogRelayMaxLine is
// consumed and reported as too long, so it is counted and skipped without
// failing the rest of the batch.
func readRelayLine(r *bufio.Reader) (line []byte, tooLong bool, err error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if !tooLong {
			if len(buf)+len(chunk) > trafficLogRelayMaxLine {
				tooLong, buf = true, nil
			} else {
				buf = append(buf, chunk...)
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return buf, tooLong, err
	}
}

// relayTrafficLogLine returns the line to write for one relayed traffic-log
// line, or false when it is not a valid gateway traffic-log record.
func relayTrafficLogLine(raw []byte, gatewayID, orgHandle string, now time.Time) ([]byte, bool) {
	var in relayedTrafficLog
	if err := json.Unmarshal(raw, &in); err != nil || in.Component != "pol" {
		return nil, false
	}
	ts, err := time.Parse(time.RFC3339Nano, in.Timestamp)
	if err != nil || ts.After(now.Add(trafficLogRelayMaxSkew)) || ts.Before(now.Add(-trafficLogRelayMaxAge)) {
		return nil, false
	}
	in.RelayedBy = "agent-manager"
	in.Gateway = relayedGateway{ID: gatewayID, Organization: orgHandle, Environment: in.Gateway.Environment}
	out, err := json.Marshal(in)
	if err != nil || len(out) > trafficLogRelayMaxOut || !bytes.HasPrefix(out, []byte(trafficLogRelayPrefix+",")) {
		return nil, false
	}
	// The marker appears once, at the start: no value in the line repeats it.
	if bytes.Count(out, []byte(`"relayedBy"`)) != 1 {
		return nil, false
	}
	return out, true
}
