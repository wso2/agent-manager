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
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/acp/modules/observability"
)

// TestObservabilityModuleSwitchesOffAndOn: disabled, the module's routes are gone (its public routes answer 501 and its channel 404, so observability-controller stands by); enabled again, the same requests give the same results, and a message that waited before is still there.
func TestObservabilityModuleSwitchesOffAndOn(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)
	credential := w.credential(t)
	code, body := w.call(t, w.b.full, http.MethodDelete, "/api/v2/agents/"+obsAgent+"?project="+obsProject, nil)
	require.Equal(t, http.StatusNoContent, code, string(body))
	waiting := map[string]string{w.b.id: w.b.agentID}
	eventually(t, "the agent's message waiting", func() bool { return len(w.waitingDeletes(t)) == 1 })

	results := func() map[string]any {
		out := map[string]any{"channel": w.channelStatus(t, "Bearer "+credential), "waiting": w.waitingDeletes(t)}
		code, body := w.call(t, w.a.full, http.MethodGet, "/api/v2/observability/setup", nil)
		// Whether the plane is connected depends on when the channel was last seen, not on the restart.
		var setup map[string]any
		_ = json.Unmarshal(body, &setup)
		delete(setup, "connected")
		out["setup"] = []any{code, setup}
		return out
	}

	active := results()
	assert.Equal(t, http.StatusSwitchingProtocols, active["channel"])
	assert.Equal(t, http.StatusOK, active["setup"].([]any)[0])
	assert.Equal(t, waiting, active["waiting"], "a message nobody confirmed still waits")

	w = w.restart()
	off := results()
	assert.Equal(t, http.StatusNotFound, off["channel"])
	assert.Equal(t, http.StatusNotImplemented, off["setup"].([]any)[0])
	assert.Equal(t, waiting, off["waiting"])

	w = w.restart(observability.Name)
	assert.Equal(t, active, results(), "on again after a restart, the same results")
}
