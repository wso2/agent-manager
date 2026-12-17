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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
)

func TestModuleMCPProbeReturnsTheListsAsJSON(t *testing.T) {
	srv := httptest.NewServer(&oldMCPServerForTest{})
	t.Cleanup(srv.Close)

	offers, err := NewModuleMCPProbe(loopbackProbe(srv)).Probe(context.Background(), "org-1", srv.URL, "", "")

	require.NoError(t, err)
	assert.JSONEq(t, `[{"name":"greet_old"}]`, string(offers.Tools))
	assert.Nil(t, offers.Prompts, "an answer without the list is no answer")
}

func TestModuleMCPProbeTellsAnEmptyListFromANullOne(t *testing.T) {
	old := &oldMCPServerForTest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(string(body), `"prompts/list"`):
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":3,"result":{"prompts":[]}}`))
		case strings.Contains(string(body), `"resources/list"`):
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":4,"result":null}`))
		default:
			r.Body = io.NopCloser(bytes.NewReader(body))
			old.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	offers, err := NewModuleMCPProbe(loopbackProbe(srv)).Probe(context.Background(), "org-1", srv.URL, "", "")

	require.NoError(t, err)
	assert.JSONEq(t, `[]`, string(offers.Prompts), "an empty list is an answer, which clears the stored one")
	assert.Nil(t, offers.Resources, "a null result keeps the stored list")
}

func TestModuleMCPProbeLeavesAFailedListNil(t *testing.T) {
	old := &oldMCPServerForTest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), `"resources/list"`) {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		old.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	offers, err := NewModuleMCPProbe(loopbackProbe(srv)).Probe(context.Background(), "org-1", srv.URL, "", "")

	require.NoError(t, err)
	assert.NotNil(t, offers.Tools)
	assert.Nil(t, offers.Resources, "a list request that failed is nil, so the stored list stays")
}

func TestModuleMCPProbeRefusesAPrivateURL(t *testing.T) {
	_, err := NewModuleMCPProbe(NewMCPServerProbe()).Probe(context.Background(), "org-1", "http://127.0.0.1:1/mcp", "", "")

	require.ErrorIs(t, err, ssrf.ErrInvalidURL)
}
