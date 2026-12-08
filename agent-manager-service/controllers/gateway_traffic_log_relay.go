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
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"sync"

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
// Limits match the gateway sink's defaults with headroom: a batch is at most
// batch_max_bytes (1 MiB) by default.
const (
	trafficLogRelayMaxBody  = 2 << 20
	trafficLogRelayMaxLines = 1000
	trafficLogRelayMaxLine  = 256 << 10
	// trafficLogRelayPrefix opens every relayed line. Fluent Bit routes on
	// it, so it is the exact start of the line: component first, then the
	// relay marker. A gateway's own lines start {"component":"pol", and are
	// only accepted from gateway containers.
	trafficLogRelayPrefix = `{"component":"pol","relayedBy":"agent-manager"`
)

// trafficLogRelayDropped are keys a relayed line may not carry. Request and
// response headers and bodies are not audit data and must not reach the audit
// indices even when a self-hosted gateway captures them. The rest are keys
// the log pipeline and the audit API set or read themselves, which a gateway
// must not be able to supply.
var trafficLogRelayDropped = map[string]bool{
	"requestHeaders": true, "responseHeaders": true, "requestBody": true, "responseBody": true,
	"relayedBy": true, "audit_source": true, "kubernetes": true, "log_type": true, "event": true,
	"@timestamp": true, "collectedAt": true, "log": true,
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
// gateway's id and its organization's handle. A line that is not a JSON
// object with component "pol" is rejected and counted; the rest of the batch
// is still accepted, because the gateway's sink drops a whole batch on a 4xx.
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
	if c.ouHandleLookup == nil {
		http.Error(w, "Traffic-log relay is not available", http.StatusServiceUnavailable)
		return
	}
	orgHandle, err := c.ouHandleLookup(ctx, identity.OUID)
	if err != nil || orgHandle == "" {
		// 5xx: the gateway's sink retries the batch.
		log.Error("Failed to resolve the gateway's organization for the traffic-log relay",
			"gatewayID", identity.ID, "error", err)
		http.Error(w, "Failed to resolve the gateway's organization", http.StatusServiceUnavailable)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, trafficLogRelayMaxBody)
	scanner := bufio.NewScanner(r.Body)
	scanner.Buffer(make([]byte, 0, 64<<10), trafficLogRelayMaxLine)
	var lines [][]byte
	rejected, seen := 0, 0
	for scanner.Scan() {
		raw := bytes.TrimSpace(scanner.Bytes())
		if len(raw) == 0 {
			continue
		}
		seen++
		if seen > trafficLogRelayMaxLines {
			http.Error(w, "Too many lines in one batch", http.StatusRequestEntityTooLarge)
			return
		}
		out, ok := relayTrafficLogLine(raw, identity.ID, orgHandle)
		if !ok {
			rejected++
			continue
		}
		lines = append(lines, out)
	}
	if err := scanner.Err(); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) || errors.Is(err, bufio.ErrTooLong) {
			http.Error(w, "Batch or line too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "Failed to read the batch", http.StatusBadRequest)
		return
	}
	if len(lines) > 0 {
		if err := c.trafficLogOut.write(lines); err != nil {
			log.Error("Failed to write relayed traffic-log lines", "gatewayID", identity.ID, "error", err)
			http.Error(w, "Failed to accept the batch", http.StatusServiceUnavailable)
			return
		}
	}
	if rejected > 0 {
		log.Warn("Rejected malformed relayed traffic-log lines", "gatewayID", identity.ID, "rejected", rejected)
	}
	utils.WriteSuccessResponse(w, http.StatusAccepted, trafficLogRelayResponse{Accepted: len(lines), Rejected: rejected})
}

// relayTrafficLogLine returns the line to write for one relayed traffic-log
// line, or false when it is not a gateway traffic-log record.
func relayTrafficLogLine(raw []byte, gatewayID, orgHandle string) ([]byte, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil, false
	}
	var component string
	if err := json.Unmarshal(fields["component"], &component); err != nil || component != "pol" {
		return nil, false
	}
	environment := ""
	if gwRaw, ok := fields["gateway"]; ok {
		var gw map[string]any
		if json.Unmarshal(gwRaw, &gw) == nil {
			if env, ok := gw["environment"].(string); ok {
				environment = env
			}
		}
	}
	gateway := map[string]string{"id": gatewayID, "organization": orgHandle}
	if environment != "" {
		gateway["environment"] = environment
	}
	gwJSON, err := json.Marshal(gateway)
	if err != nil {
		return nil, false
	}
	fields["gateway"] = gwJSON

	keys := make([]string, 0, len(fields))
	for k := range fields {
		if k == "component" || trafficLogRelayDropped[k] {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var buf bytes.Buffer
	buf.WriteString(trafficLogRelayPrefix)
	for _, k := range keys {
		name, err := json.Marshal(k)
		if err != nil {
			return nil, false
		}
		buf.WriteByte(',')
		buf.Write(name)
		buf.WriteByte(':')
		buf.Write(fields[k])
	}
	buf.WriteByte('}')
	// A value carrying a raw newline would split the line in the log
	// pipeline. json.Unmarshal accepted it, so it can only be inside a string
	// as an escape; compact to be sure no literal newline survives.
	var compact bytes.Buffer
	if err := json.Compact(&compact, buf.Bytes()); err != nil {
		return nil, false
	}
	return compact.Bytes(), true
}
