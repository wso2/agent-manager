//go:build integration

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

package tests

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// TestObservabilityModuleSwitchesOffAndOn: disabled, the module's routes are
// gone (its public routes answer 404, its internal routes and
// observability-query's heartbeats 401, so the query service stands by);
// enabled again, the same requests give the same results, and a delete
// queued before is still there.
func TestObservabilityModuleSwitchesOffAndOn(t *testing.T) {
	w := newObsWorld(t)
	ctx := context.Background()
	_, err := w.host.Install(ctx, observability.Name, false)
	require.NoError(t, err)
	w.withAgents(t)
	cred, err := w.host.IssueCredential(audit.WithRecorder(ctx, audit.NewNoopRecorder()),
		observability.Name, observability.QueryWorkload, observability.QueryWorkload)
	require.NoError(t, err)
	code, body := w.call(t, w.b.full, http.MethodDelete, "/api/v1/agents/"+obsAgent+"?project="+obsProject, nil)
	require.Equal(t, http.StatusNoContent, code, string(body))
	eventually(t, "the span delete queued", func() bool {
		var n int64
		require.NoError(t, w.db.Table("mod_observability_span_deletes").Where("org_id = ?", w.b.id).Count(&n).Error)
		return n == 1
	})

	var token string
	results := func() map[string]any {
		out := map[string]any{}
		code, body := w.call(t, w.internal, http.MethodPost, "/api/internal/v1/workloads/heartbeat",
			map[string]string{"credential": cred.Secret, "protocol": obsproto.Protocol, "instance": "q-0", "version": "test"})
		out["heartbeat"] = code
		if code == http.StatusOK {
			var beat struct {
				Token string `json:"token"`
			}
			require.NoError(t, json.Unmarshal(body, &beat))
			token = beat.Token
		}
		code, body = w.call(t, w.a.full, http.MethodGet, "/m/observability/setup", nil)
		out["setup"] = []any{code, string(body)}
		code, _, _ = w.mintReadToken(t, w.a.full, map[string]string{"project": obsProject, "agent": obsAgent})
		out["read-token"] = code
		code, body = w.call(t, w.internal, http.MethodPost, "/m/observability/internal/deletes/lease",
			obsproto.LeaseRequest{Max: 10}, "Authorization", "Bearer "+token)
		var lease obsproto.LeaseResponse
		if code == http.StatusOK {
			require.NoError(t, json.Unmarshal(body, &lease))
			// Released, so the next run leases it again.
			require.NoError(t, w.db.Table("mod_observability_span_deletes").Where("org_id = ?", w.b.id).
				Updates(map[string]any{"claimed_by": nil, "claimed_until": nil}).Error)
		}
		out["lease"] = []any{code, len(lease.Tasks)}
		return out
	}

	active := results()
	assert.Equal(t, http.StatusOK, active["heartbeat"])
	assert.Equal(t, http.StatusOK, active["setup"].([]any)[0])
	assert.Equal(t, http.StatusOK, active["read-token"])
	assert.Equal(t, []any{http.StatusOK, 1}, active["lease"])

	require.NoError(t, w.host.Disable(ctx, observability.Name))
	off := results()
	assert.Equal(t, http.StatusUnauthorized, off["heartbeat"])
	assert.Equal(t, http.StatusNotFound, off["setup"].([]any)[0])
	assert.Equal(t, http.StatusNotFound, off["read-token"])
	assert.Equal(t, []any{http.StatusUnauthorized, 0}, off["lease"])

	require.NoError(t, w.host.Enable(ctx, observability.Name))
	assert.Equal(t, active, results(), "enabled again, the same results")
}
