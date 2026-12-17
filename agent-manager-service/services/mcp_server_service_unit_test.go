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
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// storingServer records what the repository is asked to create.
func storingServer(got *repositories.MCPServerInput) *repomocks.MCPServerRepositoryMock {
	return &repomocks.MCPServerRepositoryMock{
		CreateFunc: func(_ context.Context, _ string, in repositories.MCPServerInput) (*models.MCPServerResponse, error) {
			*got = in
			return &models.MCPServerResponse{Handle: in.Handle}, nil
		},
	}
}

func validServer() repositories.MCPServerInput {
	return repositories.MCPServerInput{
		Handle: "weather", DisplayName: "Weather",
		Upstream: models.MCPServerUpstream{
			URL:  " https://mcp.example.com/mcp ",
			Auth: &models.MCPServerAuth{Type: "api-key", Header: "Authorization", Value: ptr("Bearer x")},
		},
		SpecVersions: []string{"2025-06-18"},
	}
}

// A server is stored with its URL trimmed.
func TestMCPServerCreateStoresTheServer(t *testing.T) {
	var got repositories.MCPServerInput
	_, err := NewMCPServerService(storingServer(&got), nil).Create(context.Background(), "ou", validServer())
	require.NoError(t, err)
	assert.Equal(t, "https://mcp.example.com/mcp", got.Upstream.URL)
	assert.Equal(t, "Bearer x", *got.Upstream.Auth.Value)
}

// What a server must be is checked before anything is stored.
func TestMCPServerCreateRefusesAnInvalidServer(t *testing.T) {
	for name, change := range map[string]func(*repositories.MCPServerInput){
		"bad handle":       func(in *repositories.MCPServerInput) { in.Handle = "no spaces" },
		"long description": func(in *repositories.MCPServerInput) { in.Description = string(make([]byte, 1025)) },
		"no url":           func(in *repositories.MCPServerInput) { in.Upstream.URL = " " },
		"not http":         func(in *repositories.MCPServerInput) { in.Upstream.URL = "ftp://mcp.example.com" },
		"bad auth type":    func(in *repositories.MCPServerInput) { in.Upstream.Auth.Type = "basic" },
		"api-key, no header": func(in *repositories.MCPServerInput) {
			in.Upstream.Auth.Header = ""
		},
		"bad spec version": func(in *repositories.MCPServerInput) { in.SpecVersions = []string{"2025-13-45"} },
		// The credential goes with the auth block; an empty value removes nothing.
		"api-key, empty value": func(in *repositories.MCPServerInput) { in.Upstream.Auth.Value = ptr(" ") },
	} {
		t.Run(name, func(t *testing.T) {
			in := validServer()
			change(&in)
			var got repositories.MCPServerInput
			_, err := NewMCPServerService(storingServer(&got), nil).Create(context.Background(), "ou", in)
			require.Error(t, err)
			assert.ErrorIs(t, err, httpx.ErrInvalidInput)
			assert.Empty(t, got.Handle, "nothing is stored")
		})
	}
}

// A page past the end of the list is empty, and the total counts them all.
func TestMCPServerListPages(t *testing.T) {
	repo := &repomocks.MCPServerRepositoryMock{
		ListFunc: func(context.Context, string, repositories.MCPServerListFilter) ([]*models.MCPServerResponse, error) {
			return []*models.MCPServerResponse{{Handle: "a"}, {Handle: "b"}, {Handle: "c"}}, nil
		},
	}
	svc := NewMCPServerService(repo, nil)
	page, total, err := svc.List(context.Background(), "ou", repositories.MCPServerListFilter{}, 2, 1)
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	require.Len(t, page, 2)
	assert.Equal(t, "b", page[0].Handle)
	page, _, err = svc.List(context.Background(), "ou", repositories.MCPServerListFilter{}, 2, 5)
	require.NoError(t, err)
	assert.Empty(t, page)
}

// toolsServer answers server/discover on MCP 2026-07-28 and lists one tool, and keeps the auth header it got.
func toolsServer(t *testing.T, auth *string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*auth = r.Header.Get("X-Api-Key")
		req := decodeMCPRequest(r)
		switch req.Method {
		case "server/discover":
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"supportedVersions":["2026-07-28","not-a-date"]}}`, req.ID)
		case "tools/list":
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"tools":[{"name":"forecast"}]}}`, req.ID)
		default:
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{}}`, req.ID)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// fetch-server-info sends the caller's credential in the header it names, and reports the server's tools and the
// versions it supports that are dates.
func TestMCPServerFetchServerInfo(t *testing.T) {
	var auth string
	srv := toolsServer(t, &auth)
	probe := NewMCPServerProbeWith(srv.Client(), func(context.Context, string) error { return nil })
	svc := NewMCPServerService(nil, probe)

	info, err := svc.FetchServerInfo(context.Background(), "ou", srv.URL,
		&models.MCPServerAuth{Type: "api-key", Header: "X-Api-Key", Value: ptr("k-1")})
	require.NoError(t, err)
	require.Len(t, info.Tools, 1)
	assert.Equal(t, "forecast", info.Tools[0]["name"])
	assert.Equal(t, []string{"2026-07-28"}, info.SupportedVersions)
	assert.Equal(t, "k-1", auth)

	_, err = svc.FetchServerInfo(context.Background(), "ou", "  ", nil)
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
}

// The server's probe calls only public addresses.
func TestMCPServerFetchServerInfoRefusesAPrivateAddress(t *testing.T) {
	svc := NewMCPServerService(nil, NewMCPServerProbe())
	for _, url := range []string{"http://127.0.0.1:9/mcp", "http://10.0.0.1/mcp", "http://169.254.169.254/latest"} {
		_, err := svc.FetchServerInfo(context.Background(), "ou", url, nil)
		assert.ErrorIs(t, err, ssrf.ErrInvalidURL, url)
	}
}

// A caller over the probe limit is refused at once, and a slot freed is taken again.
func TestMCPServerProbeLimitsEachCaller(t *testing.T) {
	probe := NewMCPServerProbeWith(http.DefaultClient, func(context.Context, string) error { return nil })
	var releases []func()
	for range mcpServerInfoMaxInFlightPerUser {
		release, ok := probe.limiter.tryAcquire("ou/alice")
		require.True(t, ok)
		releases = append(releases, release)
	}
	_, err := probe.Fetch(context.Background(), "ou/alice", "https://mcp.example.com", "", "")
	assert.ErrorIs(t, err, utils.ErrTooManyMCPServerProbes)
	_, ok := probe.limiter.tryAcquire("ou/bob")
	assert.True(t, ok, "another caller still gets a slot")
	releases[0]()
	_, ok = probe.limiter.tryAcquire("ou/alice")
	assert.True(t, ok)
}

// mcpRequest is the part of a JSON-RPC request the fake MCP servers look at.
type mcpRequest struct {
	ID     int    `json:"id"`
	Method string `json:"method"`
}

func decodeMCPRequest(r *http.Request) mcpRequest {
	var req mcpRequest
	_ = json.NewDecoder(r.Body).Decode(&req)
	return req
}

// Reads, updates and deletes refuse a bad handle or server before the repository, and a failed list is reported.
func TestMCPServerReadsUpdatesAndDeletes(t *testing.T) {
	repo := &repomocks.MCPServerRepositoryMock{
		ListFunc: func(context.Context, string, repositories.MCPServerListFilter) ([]*models.MCPServerResponse, error) {
			return nil, assert.AnError
		},
	}
	svc := NewMCPServerService(repo, nil)
	_, _, err := svc.List(context.Background(), "ou", repositories.MCPServerListFilter{}, 10, 0)
	require.ErrorIs(t, err, assert.AnError)

	_, err = svc.Get(context.Background(), "ou", "Bad Handle")
	require.NotNil(t, httpx.IsValidationError(err), "a 400, got %v", err)
	err = svc.Delete(context.Background(), "ou", "Bad Handle")
	require.NotNil(t, httpx.IsValidationError(err), "a 400, got %v", err)
	bad := validServer()
	bad.Upstream.URL = ""
	_, err = svc.Update(context.Background(), "ou", bad)
	require.NotNil(t, httpx.IsValidationError(err), "a 400, got %v", err)

	assert.Empty(t, repo.GetCalls())
	assert.Empty(t, repo.DeleteCalls())
	assert.Empty(t, repo.UpdateCalls())
}

// The Tx functions refuse what Create and Update refuse, the URL check included, and write through the caller's
// transaction.
func TestMCPServerTxFunctionsValidate(t *testing.T) {
	sameTx := &gorm.DB{}
	var writes int
	repo := &repomocks.MCPServerRepositoryMock{
		CreateTxFunc: func(_ context.Context, tx *gorm.DB, _ uuid.UUID, in repositories.MCPServerInput) (*models.MCPServerResponse, error) {
			require.Same(t, sameTx, tx)
			writes++
			return &models.MCPServerResponse{Handle: in.Handle}, nil
		},
		UpdateTxFunc: func(_ context.Context, tx *gorm.DB, _ uuid.UUID, in repositories.MCPServerInput) (*models.MCPServerResponse, error) {
			require.Same(t, sameTx, tx)
			writes++
			return &models.MCPServerResponse{Handle: in.Handle}, nil
		},
	}
	svc := NewMCPServerService(repo, nil)
	ctx, org := context.Background(), uuid.New()

	for name, in := range map[string]repositories.MCPServerInput{
		"bad handle":       {Handle: "a b", Upstream: models.MCPServerUpstream{URL: "https://mcp.example.com"}},
		"no url":           {Handle: "m"},
		"user info in url": {Handle: "m", Upstream: models.MCPServerUpstream{URL: "https://user:pw@mcp.example.com/mcp"}},
	} {
		_, err := svc.CreateTx(ctx, sameTx, org, in)
		assert.NotNil(t, httpx.IsValidationError(err), "%s: a 400, got %v", name, err)
		_, err = svc.UpdateTx(ctx, sameTx, org, in)
		assert.NotNil(t, httpx.IsValidationError(err), "%s: a 400, got %v", name, err)
	}
	assert.Zero(t, writes, "nothing is written when the check fails")

	ok := repositories.MCPServerInput{Handle: "m", Upstream: models.MCPServerUpstream{URL: "https://mcp.example.com"}}
	_, err := svc.CreateTx(ctx, sameTx, org, ok)
	require.NoError(t, err)
	_, err = svc.UpdateTx(ctx, sameTx, org, ok)
	require.NoError(t, err)
	assert.Equal(t, 2, writes)
}

// A failed write keeps its identity and names the operation.
func TestMCPServerTxFunctionsNameTheOperation(t *testing.T) {
	boom := errors.New("connection reset")
	repo := &repomocks.MCPServerRepositoryMock{
		CreateTxFunc: func(context.Context, *gorm.DB, uuid.UUID, repositories.MCPServerInput) (*models.MCPServerResponse, error) {
			return nil, boom
		},
		UpdateTxFunc: func(context.Context, *gorm.DB, uuid.UUID, repositories.MCPServerInput) (*models.MCPServerResponse, error) {
			return nil, utils.ErrMCPServerNotFound
		},
	}
	svc := NewMCPServerService(repo, nil)
	in := repositories.MCPServerInput{Handle: "m", Upstream: models.MCPServerUpstream{URL: "https://mcp.example.com"}}
	_, err := svc.CreateTx(context.Background(), &gorm.DB{}, uuid.New(), in)
	require.ErrorIs(t, err, boom)
	assert.Contains(t, err.Error(), `creating MCP server "m"`)
	_, err = svc.UpdateTx(context.Background(), &gorm.DB{}, uuid.New(), in)
	require.ErrorIs(t, err, utils.ErrMCPServerNotFound)
	assert.Contains(t, err.Error(), `updating MCP server "m"`)
}
