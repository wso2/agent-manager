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
	"net/http/httptest"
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
	assert.Nil(t, offers.Prompts, "a list the server doesn't offer stays nil")
}

func TestModuleMCPProbeRefusesAPrivateURL(t *testing.T) {
	_, err := NewModuleMCPProbe(NewMCPServerProbe()).Probe(context.Background(), "org-1", "http://127.0.0.1:1/mcp", "", "")

	require.ErrorIs(t, err, ssrf.ErrInvalidURL)
}
