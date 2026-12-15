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
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

const (
	// scoreKeyLifetime is how long the key one request of score spans is sent with lives.
	scoreKeyLifetime = 5 * time.Minute
	// scoreSendTimeout bounds one request to the collector.
	scoreSendTimeout = 30 * time.Second
	// maxScoreRequestBytes is about the most one request to the collector holds; its limit is 20 MiB.
	maxScoreRequestBytes = 4 << 20
	// otlpTracesPath is where an OTLP/HTTP receiver takes spans.
	otlpTracesPath = "/v1/traces"
	// otlpSpanKindInternal is OTLP's SPAN_KIND_INTERNAL.
	otlpSpanKindInternal = 1
)

// ScoreSink takes a batch's score spans, all of one agent. The batch counts as done only once Send returns nil.
type ScoreSink interface {
	Send(ctx context.Context, sc store.Scope, spans []store.ScoreSpan) error
}

// CollectorSink sends score spans to the OTel collector's agent port over OTLP/HTTP, as an agent sends its spans:
// each request carries a short-lived key the plane's signer makes for the scored agent.
type CollectorSink struct {
	url    string
	signer *Signer
	client *http.Client
}

// CheckCollectorURL refuses a collector address that is not http or https with a host, or has a login, query or fragment.
func CheckCollectorURL(v string) error {
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return errors.New("must be an http or https URL with no login, query or fragment")
	}
	return nil
}

// NewCollectorSink sends score spans to the collector at collectorURL with keys signer signs.
func NewCollectorSink(collectorURL string, signer *Signer) (*CollectorSink, error) {
	if err := CheckCollectorURL(collectorURL); err != nil {
		return nil, err
	}
	// The key is in a header: no proxy and no redirect may take it elsewhere.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &CollectorSink{url: strings.TrimSuffix(collectorURL, "/") + otlpTracesPath, signer: signer, client: client}, nil
}

// otlpValue is an OTLP attribute's string value.
type otlpValue struct {
	StringValue string `json:"stringValue"`
}

// otlpAttribute is one OTLP attribute.
type otlpAttribute struct {
	Key   string    `json:"key"`
	Value otlpValue `json:"value"`
}

// otlpSpan is a span in OTLP's JSON: IDs in hex and times in nanoseconds, as text.
type otlpSpan struct {
	TraceID      string          `json:"traceId"`
	SpanID       string          `json:"spanId"`
	ParentSpanID string          `json:"parentSpanId,omitempty"`
	Name         string          `json:"name"`
	Kind         int             `json:"kind"`
	Start        string          `json:"startTimeUnixNano"`
	End          string          `json:"endTimeUnixNano"`
	Attributes   []otlpAttribute `json:"attributes"`
}

// otlpScope is a span's instrumentation scope.
type otlpScope struct {
	Name string `json:"name"`
}

// otlpScopeSpans are the spans of one scope.
type otlpScopeSpans struct {
	Scope otlpScope         `json:"scope"`
	Spans []json.RawMessage `json:"spans"`
}

// otlpResource is who sent the spans; the collector sets the agent's labels itself, from the key.
type otlpResource struct {
	Attributes []otlpAttribute `json:"attributes"`
}

// otlpResourceSpans are the spans of one resource.
type otlpResourceSpans struct {
	Resource   otlpResource     `json:"resource"`
	ScopeSpans []otlpScopeSpans `json:"scopeSpans"`
}

// otlpRequest is an OTLP/HTTP trace export.
type otlpRequest struct {
	ResourceSpans []otlpResourceSpans `json:"resourceSpans"`
}

// otlpAnswer is the collector's answer to an export it took at least part of.
type otlpAnswer struct {
	PartialSuccess struct {
		RejectedSpans json.Number `json:"rejectedSpans"`
	} `json:"partialSuccess"`
}

// hexID reports whether id is n bytes in hex and not all zero, as OTLP needs a trace or span ID.
func hexID(id string, n int) bool {
	b, err := hex.DecodeString(id)
	return err == nil && len(b) == n && !bytes.Equal(b, make([]byte, n))
}

// otlpScoreSpan is a score span in OTLP's JSON.
func otlpScoreSpan(s store.ScoreSpan) (json.RawMessage, error) {
	if !hexID(s.TraceID, 16) || !hexID(s.ID, 8) || (s.ParentSpanID != "" && !hexID(s.ParentSpanID, 8)) {
		return nil, errors.New("a score's trace or span ID is not an OTLP ID")
	}
	at := strconv.FormatInt(s.At.UnixNano(), 10)
	attrs := s.Attributes()
	span := otlpSpan{
		TraceID: s.TraceID, SpanID: s.ID, ParentSpanID: s.ParentSpanID, Name: store.ScoreSpanName, Kind: otlpSpanKindInternal,
		Start: at, End: at, Attributes: make([]otlpAttribute, 0, len(attrs)),
	}
	for _, key := range slices.Sorted(maps.Keys(attrs)) {
		span.Attributes = append(span.Attributes, otlpAttribute{Key: key, Value: otlpValue{StringValue: attrs[key]}})
	}
	return json.Marshal(span)
}

// Send sends the spans in requests of about maxScoreRequestBytes and returns once the collector accepted them all.
// Sending the same spans again is safe: a score read twice is the same score.
func (c *CollectorSink) Send(ctx context.Context, sc store.Scope, spans []store.ScoreSpan) error {
	var group []json.RawMessage
	size := 0
	for _, s := range spans {
		raw, err := otlpScoreSpan(s)
		if err != nil {
			return err
		}
		if len(group) > 0 && size+len(raw) > maxScoreRequestBytes {
			if err := c.post(ctx, sc, group); err != nil {
				return err
			}
			group, size = nil, 0
		}
		group = append(group, raw)
		size += len(raw) + 1
	}
	if len(group) == 0 {
		return nil
	}
	return c.post(ctx, sc, group)
}

// post sends one request of spans with a new key for the agent. Its errors hold no key and nothing of the spans.
func (c *CollectorSink) post(ctx context.Context, sc store.Scope, spans []json.RawMessage) error {
	key, err := c.signer.SignScoreKey(sc, scoreKeyLifetime)
	if err != nil {
		return err
	}
	body, err := json.Marshal(otlpRequest{ResourceSpans: []otlpResourceSpans{{
		Resource:   otlpResource{Attributes: []otlpAttribute{{Key: "service.name", Value: otlpValue{StringValue: scoreKeySubject}}}},
		ScopeSpans: []otlpScopeSpans{{Scope: otlpScope{Name: store.ScoreScope}, Spans: spans}},
	}}})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, scoreSendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return errors.New("the collector's address can't be called")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("calling the collector: %w", redact(err))
	}
	defer func() { _ = resp.Body.Close() }()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("the collector answered %d to the score spans", resp.StatusCode)
	}
	var a otlpAnswer
	if json.Unmarshal(answer, &a) == nil {
		if n, err := a.PartialSuccess.RejectedSpans.Int64(); err == nil && n > 0 {
			return fmt.Errorf("the collector rejected %d of %d score spans", n, len(spans))
		}
	}
	return nil
}
