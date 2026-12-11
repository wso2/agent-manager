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
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// mcpProbeTestRequest is the part of a JSON-RPC request the fake MCP servers look at.
type mcpProbeTestRequest struct {
	ID     int    `json:"id"`
	Method string `json:"method"`
	Params struct {
		Meta map[string]interface{} `json:"_meta"`
	} `json:"params"`
}

func decodeMCPProbeTestRequest(r *http.Request) mcpProbeTestRequest {
	var req mcpProbeTestRequest
	_ = json.NewDecoder(r.Body).Decode(&req)
	return req
}

// loopbackProbe returns a probe that calls srv through its own client: the real client refuses loopback
// addresses.
func loopbackProbe(srv *httptest.Server) *MCPServerProbe {
	probe := NewMCPServerProbeWith(srv.Client(), func(context.Context, string) error { return nil })
	probe.logger = discardLogger()
	return probe
}

// fetchFromTestMCPServer probes a fake MCP server.
func fetchFromTestMCPServer(t *testing.T, server http.Handler) (*models.MCPServerInfo, error) {
	t.Helper()
	srv := httptest.NewServer(server)
	t.Cleanup(srv.Close)
	return loopbackProbe(srv).Fetch(context.Background(), "ou/user", srv.URL, "", "")
}

// oldMCPServerForTest is a fake old MCP server (2025-xx). It refuses server/discover the way the
// Go SDK v1.5 does, and answers initialize and tools/list. It records what it received.
type oldMCPServerForTest struct {
	// refuseDiscoverInJSONRPC makes it refuse server/discover with HTTP 200 and a JSON-RPC
	// "Method not found" error, the other way an old server can refuse.
	refuseDiscoverInJSONRPC bool
	// discoverStatus and discoverBody, when set, make it answer server/discover with that HTTP
	// status and body instead.
	discoverStatus int
	discoverBody   string

	methods        []string // the JSON-RPC method of each request, in order
	discoverHeader http.Header
	discoverMeta   map[string]interface{}
}

func (f *oldMCPServerForTest) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	req := decodeMCPProbeTestRequest(r)
	f.methods = append(f.methods, req.Method)

	switch req.Method {
	case "server/discover":
		f.discoverHeader = r.Header.Clone()
		f.discoverMeta = req.Params.Meta
		if f.discoverStatus != 0 {
			w.WriteHeader(f.discoverStatus)
			_, _ = w.Write([]byte(f.discoverBody))
			return
		}
		if f.refuseDiscoverInJSONRPC {
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"error":{"code":-32601,"message":"Method not found"}}`, req.ID)
			return
		}
		http.Error(w, "Bad Request: Unsupported protocol version", http.StatusBadRequest)
	case "initialize":
		w.Header().Set("Mcp-Session-Id", "session-1")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"protocolVersion":"2025-06-18","serverInfo":{"name":"old-server"}}}`, req.ID)
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/list":
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"tools":[{"name":"greet_old"}]}}`, req.ID)
	default:
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{}}`, req.ID)
	}
}

// Agent Manager asks server/discover first, in the MCP 2026-07-28 format. A server before
// 2026-07-28 refuses it with an HTTP error, and the fetch carries on with initialize.
func TestFetchMCPServerInfo_AsksServerDiscoverFirst(t *testing.T) {
	fake := &oldMCPServerForTest{}
	resp, err := fetchFromTestMCPServer(t, fake)

	// The old server refused server/discover, but the fetch still works the old way.
	require.NoError(t, err)
	require.NotEmpty(t, resp.Tools)
	assert.Equal(t, "greet_old", resp.Tools[0]["name"])
	assert.Equal(t, "old-server", resp.ServerInfo["name"])

	// server/discover is sent first, then the old flow.
	wantOrder := []string{
		"server/discover",
		"initialize", "notifications/initialized",
		"tools/list", "prompts/list", "resources/list",
	}
	assert.Equal(t, wantOrder, fake.methods)

	// server/discover uses the new format: headers and params._meta.
	assert.Equal(t, "2026-07-28", fake.discoverHeader.Get("MCP-Protocol-Version"))
	assert.Equal(t, "server/discover", fake.discoverHeader.Get("Mcp-Method"))
	assert.Equal(t, "2026-07-28", fake.discoverMeta["io.modelcontextprotocol/protocolVersion"])
	assert.NotNil(t, fake.discoverMeta["io.modelcontextprotocol/clientInfo"])
	assert.NotNil(t, fake.discoverMeta["io.modelcontextprotocol/clientCapabilities"])
}

// A server before MCP 2026-07-28 can also refuse server/discover with HTTP 200 and a JSON-RPC
// error. That still counts as a refusal, so Agent Manager connects with initialize.
func TestFetchMCPServerInfo_OldServerRefusesDiscoverInJSONRPC(t *testing.T) {
	fake := &oldMCPServerForTest{refuseDiscoverInJSONRPC: true}
	resp, err := fetchFromTestMCPServer(t, fake)

	require.NoError(t, err)
	require.NotEmpty(t, resp.Tools)
	assert.Equal(t, "greet_old", resp.Tools[0]["name"])
	assert.Equal(t, []string{"server/discover", "initialize"}, fake.methods[:2])
}

// newMCPServerForTest is a fake new MCP server (2026-07-28 only). It answers server/discover,
// refuses initialize (new servers don't have it), and is strict: it refuses any request that
// lacks the new format (params._meta and the MCP-Protocol-Version and Mcp-Method headers).
// It records what it received.
type newMCPServerForTest struct {
	methods    []string // the JSON-RPC method of each request, in order
	sessionIDs []string // the Mcp-Session-Id header of each request, in order
}

func (f *newMCPServerForTest) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	req := decodeMCPProbeTestRequest(r)
	f.methods = append(f.methods, req.Method)
	f.sessionIDs = append(f.sessionIDs, r.Header.Get("Mcp-Session-Id"))

	hasNewFormat := r.Header.Get("MCP-Protocol-Version") == "2026-07-28" &&
		r.Header.Get("Mcp-Method") == req.Method &&
		req.Params.Meta["io.modelcontextprotocol/protocolVersion"] == "2026-07-28"
	if !hasNewFormat {
		http.Error(w, "Bad Request: missing MCP 2026-07-28 headers or _meta", http.StatusBadRequest)
		return
	}

	switch req.Method {
	case "server/discover":
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"supportedVersions":["2026-07-28"],"capabilities":{"tools":{}},`+
			`"_meta":{"io.modelcontextprotocol/serverInfo":{"name":"new-server","version":"1.0.0"}}}}`, req.ID)
	case "tools/list":
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"resultType":"complete","tools":[{"name":"greet_new"}]}}`, req.ID)
	case "prompts/list", "resources/list":
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"resultType":"complete"}}`, req.ID)
	default:
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"error":{"code":-32601,"message":"Method not found"}}`, req.ID)
	}
}

// A server that answers server/discover speaks MCP 2026-07-28. Agent Manager never sends it
// initialize, and lists its tools, prompts and resources in the 2026-07-28 format: params._meta
// and the MCP-Protocol-Version and Mcp-Method headers on every request, and no session.
func TestFetchMCPServerInfo_NewServerListsToolsTheNewWay(t *testing.T) {
	fake := &newMCPServerForTest{}
	resp, err := fetchFromTestMCPServer(t, fake)

	require.NoError(t, err)
	require.NotEmpty(t, resp.Tools)
	assert.Equal(t, "greet_new", resp.Tools[0]["name"])
	// The server's name comes from the server/discover answer.
	assert.Equal(t, "new-server", resp.ServerInfo["name"])
	// No initialize, and no notifications/initialized: straight from discover to the lists.
	assert.Equal(t, []string{"server/discover", "tools/list", "prompts/list", "resources/list"}, fake.methods)
	// No session on any request.
	assert.Equal(t, []string{"", "", "", ""}, fake.sessionIDs)
}

// MCP versions are dates, so the check compares dates. An empty version counts as old.
func TestMCPVersionNeedsInitialize(t *testing.T) {
	assert.True(t, mcpVersionNeedsInitialize("2025-06-18"))
	assert.True(t, mcpVersionNeedsInitialize("2025-11-25"))
	assert.False(t, mcpVersionNeedsInitialize("2026-07-28"))
	assert.False(t, mcpVersionNeedsInitialize("2027-01-01"))
	assert.True(t, mcpVersionNeedsInitialize(""))
}

// When server/discover fails, Agent Manager tries initialize only if the server refused the
// method. Credential, rate-limit and server problems are reported instead: initialize would
// fail the same way and hide the real error.
func TestFetchMCPServerInfo_WhenToFallBackToInitialize(t *testing.T) {
	jsonRPCError := `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"Method not found"}}`
	tests := []struct {
		name           string
		discoverStatus int
		discoverBody   string
		wantFallBack   bool
		wantErrorIs    error // checked only when not falling back; nil means any error
	}{
		{name: "404 refuses the method", discoverStatus: 404, discoverBody: "not found", wantFallBack: true},
		{name: "405 refuses the method", discoverStatus: 405, discoverBody: "method not allowed", wantFallBack: true},
		{name: "500 with a JSON-RPC error refuses the method", discoverStatus: 500, discoverBody: jsonRPCError, wantFallBack: true},
		{name: "400 with an old server's own JSON-RPC error refuses the method", discoverStatus: 400, discoverBody: `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"Bad Request: Server not initialized"}}`, wantFallBack: true},
		{name: "400 unsupported protocol version (-32022) is reported", discoverStatus: 400, discoverBody: `{"jsonrpc":"2.0","id":1,"error":{"code":-32022,"message":"Unsupported protocol version","data":{"supported":["2027-03-01"],"requested":"2026-07-28"}}}`},
		{name: "400 header mismatch (-32020) is reported", discoverStatus: 400, discoverBody: `{"jsonrpc":"2.0","id":1,"error":{"code":-32020,"message":"Header mismatch"}}`},
		{name: "401 is reported", discoverStatus: 401, discoverBody: "unauthorized", wantErrorIs: utils.ErrMCPServerUnauthorized},
		{name: "304 is reported", discoverStatus: 304},
		{name: "403 is reported", discoverStatus: 403, discoverBody: "forbidden"},
		{name: "429 is reported", discoverStatus: 429, discoverBody: "slow down"},
		{name: "500 without JSON-RPC is reported", discoverStatus: 500, discoverBody: "internal error"},
		{name: "200 that is not JSON-RPC is reported", discoverStatus: 200, discoverBody: "<html>sign in</html>"},
		{name: "200 with Method not found (-32601) refuses the method", discoverStatus: 200, discoverBody: jsonRPCError, wantFallBack: true},
		{name: "200 unsupported protocol version (-32022) is reported", discoverStatus: 200, discoverBody: `{"jsonrpc":"2.0","id":1,"error":{"code":-32022,"message":"Unsupported protocol version","data":{"supported":["2027-03-01"],"requested":"2026-07-28"}}}`},
		{name: "200 header mismatch (-32020) is reported", discoverStatus: 200, discoverBody: `{"jsonrpc":"2.0","id":1,"error":{"code":-32020,"message":"Header mismatch"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &oldMCPServerForTest{discoverStatus: tt.discoverStatus, discoverBody: tt.discoverBody}
			resp, err := fetchFromTestMCPServer(t, fake)

			if tt.wantFallBack {
				require.NoError(t, err)
				assert.Equal(t, []string{"server/discover", "initialize"}, fake.methods[:2])
				require.NotEmpty(t, resp.Tools)
				assert.Equal(t, "greet_old", resp.Tools[0]["name"])
				return
			}
			require.Error(t, err)
			if tt.wantErrorIs != nil {
				assert.ErrorIs(t, err, tt.wantErrorIs)
			}
			assert.Equal(t, []string{"server/discover"}, fake.methods, "initialize must not be sent")
		})
	}
}

// A server that can't be reached is reported as unreachable, without trying initialize.
func TestFetchMCPServerInfo_UnreachableServerIsReported(t *testing.T) {
	srv := httptest.NewServer(&oldMCPServerForTest{})
	probe := loopbackProbe(srv)
	srv.Close() // nothing listens on the URL any more

	_, err := probe.Fetch(context.Background(), "ou/user", srv.URL, "", "")

	assert.ErrorIs(t, err, utils.ErrMCPServerUnreachable)
}

// slowListsMCPServerForTest answers server/discover like a new server, then holds every list
// request until the client gives up (or two seconds pass, so the test server can always close).
type slowListsMCPServerForTest struct{ newMCPServerForTest }

func (f *slowListsMCPServerForTest) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Mcp-Method") != "server/discover" {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
		return
	}
	f.newMCPServerForTest.ServeHTTP(w, r)
}

// A probe cut off by its deadline while listing is an error, not a partial success.
func TestFetchMCPServerInfo_DeadlineDuringListsIsAnError(t *testing.T) {
	srv := httptest.NewServer(&slowListsMCPServerForTest{})
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	resp, err := loopbackProbe(srv).Fetch(ctx, "ou/user", srv.URL, "", "")

	assert.Nil(t, resp)
	assert.ErrorIs(t, err, utils.ErrMCPServerUnreachable)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

// A probe the caller cancels is not reported as an unreachable server.
func TestFetchMCPServerInfo_CancelDuringListsIsNotUnreachable(t *testing.T) {
	srv := httptest.NewServer(&slowListsMCPServerForTest{})
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	resp, err := loopbackProbe(srv).Fetch(ctx, "ou/user", srv.URL, "", "")

	assert.Nil(t, resp)
	assert.ErrorIs(t, err, context.Canceled)
	assert.NotErrorIs(t, err, utils.ErrMCPServerUnreachable)
}

// The status error says which status the server answered with, and what it said.
func TestMCPHTTPStatusError_Text(t *testing.T) {
	err := &mcpHTTPStatusError{StatusCode: 403, Body: "forbidden"}
	assert.Equal(t, "request failed with status 403: forbidden", err.Error())
}

func TestChooseMCPVersion(t *testing.T) {
	tests := []struct {
		name           string
		serverVersions []string
		want           string
	}{
		{name: "highest shared version", serverVersions: []string{"2025-11-25", "2026-07-28"}, want: "2026-07-28"},
		{name: "only versions before 2026-07-28", serverVersions: []string{"2025-06-18", "2025-11-25"}, want: "2025-11-25"},
		{name: "versions Agent Manager doesn't support are skipped", serverVersions: []string{"2027-03-01", "2026-07-28"}, want: "2026-07-28"},
		{name: "empty list: none", serverVersions: []string{}, want: ""},
		{name: "no version in common: none", serverVersions: []string{"2027-03-01"}, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, chooseMCPVersion(tt.serverVersions))
		})
	}
}

// A server can answer server/discover yet give no 2026-07-28 or later version Agent Manager
// supports. Like the Go MCP SDK's client, Agent Manager then connects with initialize.
func TestFetchMCPServerInfo_DiscoverAnsweredButInitializeStillNeeded(t *testing.T) {
	tests := []struct {
		name              string
		supportedVersions string
	}{
		{name: "only versions before 2026-07-28", supportedVersions: `["2025-11-25","2025-06-18"]`},
		{name: "empty list", supportedVersions: `[]`},
		{name: "no version in common", supportedVersions: `["2027-03-01"]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &oldMCPServerForTest{
				discoverStatus: 200,
				discoverBody:   `{"jsonrpc":"2.0","id":1,"result":{"supportedVersions":` + tt.supportedVersions + `}}`,
			}
			resp, err := fetchFromTestMCPServer(t, fake)

			require.NoError(t, err)
			require.NotEmpty(t, resp.Tools)
			assert.Equal(t, "greet_old", resp.Tools[0]["name"])
			assert.Equal(t, []string{"server/discover", "initialize"}, fake.methods[:2])
		})
	}
}

// The probe reports which MCP versions the server supports, so the server can be stored with
// them.
func TestFetchMCPServerInfo_ReportsSupportedVersions(t *testing.T) {
	tests := []struct {
		name   string
		server http.Handler
		want   []string
	}{
		{
			name:   "server before 2026-07-28: the version initialize agreed on",
			server: &oldMCPServerForTest{},
			want:   []string{"2025-06-18"},
		},
		{
			name:   "server on 2026-07-28: the versions server/discover reported",
			server: &newMCPServerForTest{},
			want:   []string{"2026-07-28"},
		},
		{
			name: "server/discover answered with only earlier versions: that list, not just initialize's one",
			server: &oldMCPServerForTest{
				discoverStatus: 200,
				discoverBody:   `{"jsonrpc":"2.0","id":1,"result":{"supportedVersions":["2025-11-25","2025-06-18"]}}`,
			},
			want: []string{"2025-11-25", "2025-06-18"},
		},
		{
			name: "server/discover answered with an empty list: the version initialize agreed on",
			server: &oldMCPServerForTest{
				discoverStatus: 200,
				discoverBody:   `{"jsonrpc":"2.0","id":1,"result":{"supportedVersions":[]}}`,
			},
			want: []string{"2025-06-18"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := fetchFromTestMCPServer(t, tt.server)

			require.NoError(t, err)
			assert.Equal(t, tt.want, resp.SupportedVersions)
		})
	}
}

// Only values shaped like an MCP version (a date) are reported; none left means no versions.
func TestObtainValidMCPVersionsFromServer(t *testing.T) {
	assert.Equal(t, []string{"2026-07-28", "2025-06-18"},
		obtainValidMCPVersionsFromServer([]string{"2026-07-28", "latest", "", "2025-06-18", "2026-7-28", "2025-13-45", "2025-06-31"}))
	assert.Nil(t, obtainValidMCPVersionsFromServer([]string{"latest"}))
	assert.Nil(t, obtainValidMCPVersionsFromServer(nil))
}

// A server that answers over an event stream is read from the stream's data lines, and the
// credential goes in the header the caller names, which may not replace the probe's own headers.
func TestFetchMCPServerInfo_ReadsEventStreamAndSendsTheCredential(t *testing.T) {
	var gotKey, gotAccept, gotContentType []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeMCPProbeTestRequest(r)
		gotKey = append(gotKey, r.Header.Get("X-Api-Key"))
		gotAccept = append(gotAccept, r.Header.Get("Accept"))
		gotContentType = append(gotContentType, r.Header.Get("Content-Type"))
		w.Header().Set("Content-Type", "text/event-stream")
		var result string
		switch req.Method {
		case "server/discover":
			result = `{"supportedVersions":["2026-07-28"]}`
		case "tools/list":
			result = `{"tools":[{"name":"streamed"}]}`
		case "prompts/list":
			result = `{"prompts":[{"name":"a-prompt"}]}`
		case "resources/list":
			result = `{"resources":[{"uri":"file:///a"}]}`
		}
		// A comment line, an empty event and then the answer split over two data lines, with the stream ending
		// right after it.
		_, _ = fmt.Fprintf(w, ": keep-alive\n\ndata: {}\n\nevent: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%d,\ndata: \"result\":%s}",
			req.ID, result)
	}))
	t.Cleanup(srv.Close)

	resp, err := loopbackProbe(srv).Fetch(context.Background(), "ou/user", srv.URL, "X-Api-Key", "k-1")

	require.NoError(t, err)
	require.Len(t, resp.Tools, 1)
	assert.Equal(t, "streamed", resp.Tools[0]["name"])
	require.Len(t, resp.Prompts, 1)
	assert.Equal(t, "a-prompt", resp.Prompts[0]["name"])
	require.Len(t, resp.Resources, 1)
	assert.Equal(t, "file:///a", resp.Resources[0]["uri"])
	for i := range gotKey {
		assert.Equal(t, "k-1", gotKey[i])
		assert.Equal(t, "application/json, text/event-stream", gotAccept[i])
		assert.Equal(t, "application/json", gotContentType[i])
	}

	// A credential header that would replace one the probe sets is not sent.
	_, err = loopbackProbe(srv).Fetch(context.Background(), "ou/user", srv.URL, "Accept", "text/html")
	require.NoError(t, err)
	assert.Equal(t, "application/json, text/event-stream", gotAccept[len(gotAccept)-1])
}

// An event stream with no data in it is an error, as is a body too large to read.
func TestFetchMCPServerInfo_RefusesUnreadableAnswers(t *testing.T) {
	t.Run("event stream without data", func(t *testing.T) {
		_, err := fetchFromTestMCPServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(": nothing here\n\n"))
		}))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no data found in event stream")
	})
	t.Run("body over the limit", func(t *testing.T) {
		_, err := fetchFromTestMCPServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(strings.Repeat("x", maxMCPResponseBody+1)))
		}))
		assert.ErrorIs(t, err, utils.ErrMCPResponseTooLarge)
	})
}

// A list the server fails to answer is left out; the rest of the probe still succeeds. An
// initialize the server refuses fails the probe.
func TestFetchMCPServerInfo_FailedListsAreLeftOut(t *testing.T) {
	t.Run("lists that fail or answer with an error", func(t *testing.T) {
		resp, err := fetchFromTestMCPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			req := decodeMCPProbeTestRequest(r)
			switch req.Method {
			case "server/discover":
				_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"supportedVersions":["2026-07-28"]}}`, req.ID)
			case "tools/list":
				_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"error":{"code":-32603,"message":"boom"}}`, req.ID)
			case "prompts/list":
				_, _ = w.Write([]byte("not json"))
			default:
				w.WriteHeader(http.StatusInternalServerError)
			}
		}))
		require.NoError(t, err)
		assert.Empty(t, resp.Tools)
		assert.Empty(t, resp.Prompts)
		assert.Empty(t, resp.Resources)
		assert.Equal(t, []string{"2026-07-28"}, resp.SupportedVersions)
	})
	t.Run("session lists that fail or answer with an error", func(t *testing.T) {
		resp, err := fetchFromTestMCPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			req := decodeMCPProbeTestRequest(r)
			switch req.Method {
			case "server/discover":
				w.WriteHeader(http.StatusNotFound)
			case "initialize":
				_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"protocolVersion":"2025-06-18"}}`, req.ID)
			case "notifications/initialized":
				w.WriteHeader(http.StatusAccepted)
			case "tools/list":
				_, _ = w.Write([]byte("not json"))
			default:
				_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"error":{"code":-32603,"message":"boom"}}`, req.ID)
			}
		}))
		require.NoError(t, err)
		assert.Empty(t, resp.Tools)
		assert.Empty(t, resp.Prompts)
		assert.Empty(t, resp.Resources)
	})
	for name, initialize := range map[string]func(w http.ResponseWriter, id int){
		"initialize answers with an error": func(w http.ResponseWriter, id int) {
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"error":{"code":-32603,"message":"no"}}`, id)
		},
		"initialize answers with no JSON": func(w http.ResponseWriter, _ int) { _, _ = w.Write([]byte("not json")) },
		"initialize is refused":           func(w http.ResponseWriter, _ int) { w.WriteHeader(http.StatusBadGateway) },
	} {
		t.Run(name, func(t *testing.T) {
			_, err := fetchFromTestMCPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				req := decodeMCPProbeTestRequest(r)
				if req.Method == "server/discover" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				initialize(w, req.ID)
			}))
			assert.ErrorContains(t, err, "failed to initialize MCP server")
		})
	}
	t.Run("notifications/initialized is refused", func(t *testing.T) {
		_, err := fetchFromTestMCPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			req := decodeMCPProbeTestRequest(r)
			switch req.Method {
			case "server/discover":
				w.WriteHeader(http.StatusNotFound)
			case "initialize":
				_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"protocolVersion":"2025-06-18"}}`, req.ID)
			default:
				w.WriteHeader(http.StatusBadGateway)
			}
		}))
		assert.ErrorContains(t, err, "failed to send notification")
	})
}

// A URL no request can be made for is an error.
func TestMCPServerProbe_MalformedURLIsAnError(t *testing.T) {
	probe := NewMCPServerProbeWith(http.DefaultClient, func(context.Context, string) error { return nil })
	_, err := probe.Fetch(context.Background(), "ou/user", "http://[::1", "", "")
	require.Error(t, err)
	assert.NotErrorIs(t, err, utils.ErrMCPServerUnreachable)
}

// A URL the probe's check refuses is never called.
func TestMCPServerProbe_RefusedURLIsNotCalled(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	t.Cleanup(srv.Close)
	probe := NewMCPServerProbeWith(srv.Client(), func(context.Context, string) error { return assert.AnError })

	_, err := probe.Fetch(context.Background(), "ou/user", srv.URL, "", "")

	assert.ErrorIs(t, err, assert.AnError)
	assert.False(t, called)
}

func TestConcurrencyLimiter_PerKeyLimit(t *testing.T) {
	l := newConcurrencyLimiter(10, 2)
	r1, ok := l.tryAcquire("org1")
	require.True(t, ok)
	_, ok = l.tryAcquire("org1")
	require.True(t, ok)
	_, ok = l.tryAcquire("org1")
	assert.False(t, ok, "third slot for the same key must be refused")
	_, ok = l.tryAcquire("org2")
	assert.True(t, ok, "another key is not affected")

	r1()
	r1() // a second release must not free another slot
	_, ok = l.tryAcquire("org1")
	assert.True(t, ok)
	_, ok = l.tryAcquire("org1")
	assert.False(t, ok)
}

func TestConcurrencyLimiter_TotalLimit(t *testing.T) {
	l := newConcurrencyLimiter(2, 2)
	_, ok := l.tryAcquire("org1")
	require.True(t, ok)
	r2, ok := l.tryAcquire("org2")
	require.True(t, ok)
	_, ok = l.tryAcquire("org3")
	assert.False(t, ok, "pod-wide limit must hold across orgs")
	r2()
	_, ok = l.tryAcquire("org3")
	assert.True(t, ok)
	assert.Equal(t, 0, l.perKey["org2"])
}

// asUser returns ctx carrying a token for user.
func asUser(user string) context.Context {
	return jwtassertion.ContextWithTokenClaims(context.Background(), &jwtassertion.TokenClaims{Sub: user})
}

// The probes NewMCPServerProbe returns share one limiter, so a user over the limit is refused
// whichever probe they reach.
func TestFetchServerInfo_RefusedWhenUserOverLimit(t *testing.T) {
	ouID, user := "ou-limit-test", "user-1"
	var releases []func()
	for range mcpServerInfoMaxInFlightPerUser {
		release, ok := mcpServerInfoLimiter.tryAcquire(ouID + "/" + user)
		require.True(t, ok)
		releases = append(releases, release)
	}
	t.Cleanup(func() {
		for _, release := range releases {
			release()
		}
	})

	svc := NewMCPServerService(nil, NewMCPServerProbe())
	_, err := svc.FetchServerInfo(asUser(user), ouID, "https://mcp.example.com/mcp", nil)
	assert.ErrorIs(t, err, utils.ErrTooManyMCPServerProbes)
}

// The probe limit is per user within an organization: the same user in another organization,
// and another user in the same one, still get a slot.
func TestMCPServerInfoLimit_SeparatesUsersAndOrgs(t *testing.T) {
	var auth string
	srv := toolsServer(t, &auth)
	probe := loopbackProbe(srv)
	svc := NewMCPServerService(nil, probe)
	for range mcpServerInfoMaxInFlightPerUser {
		_, ok := probe.limiter.tryAcquire("ou1/alice")
		require.True(t, ok)
	}

	_, err := svc.FetchServerInfo(asUser("alice"), "ou1", srv.URL, nil)
	require.ErrorIs(t, err, utils.ErrTooManyMCPServerProbes)

	_, err = svc.FetchServerInfo(asUser("bob"), "ou1", srv.URL, nil)
	require.NoError(t, err, "another user in the same organization")
	_, err = svc.FetchServerInfo(asUser("alice"), "ou2", srv.URL, nil)
	require.NoError(t, err, "the same user in another organization")
}
