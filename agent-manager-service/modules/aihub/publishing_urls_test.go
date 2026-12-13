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

package aihub

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// As on the API Control Plane's publish page: a production URL that starts as the
// gateway URL and is kept as saved, and an optional sandbox URL.
func TestSaveDraftURLs(t *testing.T) {
	f := newFixture(t)
	f.pubs.GetFunc = notFound
	var saved *Publication
	f.pubs.CreateDraftFunc = func(_ context.Context, p *Publication) error { saved = p; return nil }
	save := func(in DraftInput) error {
		in.DisplayName, in.Version = "DeepWiki", "v1"
		_, err := f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", in)
		return err
	}
	gateway := f.catalog.proxy.URL

	// A new draft without one starts with the gateway URL, stored; no sandbox.
	require.NoError(t, save(DraftInput{}))
	assert.Equal(t, gateway, saved.EndpointURL)
	require.NotNil(t, saved.ProductionURL)
	assert.Equal(t, gateway, *saved.ProductionURL)
	assert.Nil(t, saved.SandboxURL)
	assert.Equal(t, gateway, productionURL(saved))

	// A URL of one's own, and a sandbox.
	require.NoError(t, save(DraftInput{ProductionURL: "https://api.example.com/mcp", SandboxURL: "https://sandbox.example.com/mcp"}))
	assert.Equal(t, "https://api.example.com/mcp", *saved.ProductionURL)
	assert.Equal(t, "https://sandbox.example.com/mcp", *saved.SandboxURL)
	assert.Equal(t, "https://api.example.com/mcp", productionURL(saved))

	// An MCP server is reached over HTTP: anything else could never work.
	for name, in := range map[string]DraftInput{
		"relative":  {ProductionURL: "/mcp"},
		"scheme":    {SandboxURL: "javascript:alert(1)"},
		"websocket": {ProductionURL: "wss://example.com/mcp"},
		"no host":   {ProductionURL: "https://"},
		"too long":  {SandboxURL: "https://example.com/" + strings.Repeat("a", maxListingURL)},
		"not a URL": {ProductionURL: "http://exa mple.com:x"},
	} {
		err := save(in)
		assert.True(t, errors.Is(err, httpx.ErrInvalidInput), "%s: %v", name, err)
	}
}

func TestUpdateDraftStoresTheURLsAsSaved(t *testing.T) {
	f := newFixture(t)
	existing := f.draft(twoTools)
	custom := "https://old.example.com"
	existing.ProductionURL = &custom
	f.pubs.GetFunc = func(context.Context, string, uuid.UUID, uuid.UUID, bool) (*Publication, error) { return existing, nil }
	var stored *Publication
	f.pubs.UpdateDraftFunc = func(_ context.Context, p *Publication, _ time.Time) error { stored = p; return nil }
	save := func(in DraftInput) {
		in.DisplayName, in.Version = "D", "v1"
		_, err := f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", in)
		require.NoError(t, err)
	}

	// The gateway URL is kept as text: it doesn't follow the gateway.
	save(DraftInput{ProductionURL: f.catalog.proxy.URL, SandboxURL: "http://sandbox.local:8080"})
	assert.Equal(t, f.catalog.proxy.URL, *stored.ProductionURL)
	assert.Equal(t, "http://sandbox.local:8080", *stored.SandboxURL)

	// A save without them clears them, as a Platform API draft save does.
	save(DraftInput{})
	assert.Nil(t, stored.ProductionURL)
	assert.Nil(t, stored.SandboxURL)
	assert.Equal(t, "", productionURL(stored))
}

func TestPublishSendsTheURLs(t *testing.T) {
	f := newFixture(t)
	draft := f.draft(twoTools)
	prod, sandbox := "https://api.example.com/mcp", "https://sandbox.example.com/mcp"
	draft.ProductionURL, draft.SandboxURL = &prod, &sandbox
	f.onlyDraft(draft)
	f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return false, nil
	}
	var sent portalclient.Listing
	f.client.CreateFunc = func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, l portalclient.Listing) error {
		sent = l
		return nil
	}
	f.client.PutContentFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string, []byte) error {
		return nil
	}
	f.pubs.PromoteFunc = func(_ context.Context, _ string, _ uuid.UUID, _ time.Time, _ string) (*Publication, bool, error) {
		live := *draft
		live.IsDraft = false
		return &live, true, nil
	}
	_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
	assert.Equal(t, prod, sent.ProductionURL)
	assert.Equal(t, sandbox, sent.SandboxURL)
}

func ptr(s string) *string { return &s }
