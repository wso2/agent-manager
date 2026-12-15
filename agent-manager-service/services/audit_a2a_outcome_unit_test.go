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

package services

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// An A2A call answers 200 for a task that failed; the trail must not call it a
// success. The Go rule and the OpenSearch outcome filter decide the same.
func TestAuditGatewayOutcome_A2ATaskStates(t *testing.T) {
	doc := func(a2a map[string]any) map[string]any {
		return map[string]any{"audit_source": auditSourceGateway, "status": float64(200), "a2a": a2a}
	}
	cases := []struct {
		name string
		a2a  map[string]any
		want string
	}{
		{"completed", map[string]any{"operation": "SendMessage", "taskState": "TASK_STATE_COMPLETED", "isError": false}, AuditOutcomeSuccess},
		{"still working", map[string]any{"operation": "SendStreamingMessage", "taskState": "TASK_STATE_WORKING"}, AuditOutcomeSuccess},
		{"canceled on purpose", map[string]any{"operation": "SendMessage", "taskState": "TASK_STATE_CANCELED"}, AuditOutcomeSuccess},
		{"agent card", map[string]any{"requestType": "agentCard"}, AuditOutcomeSuccess},
		{"task failed", map[string]any{"operation": "SendMessage", "taskState": "TASK_STATE_FAILED", "isError": false}, AuditOutcomeFailed},
		{"streamed task rejected", map[string]any{"operation": "SendStreamingMessage", "taskState": "TASK_STATE_REJECTED"}, AuditOutcomeFailed},
		{"reading a failed task is a successful read", map[string]any{"operation": "GetTask", "taskState": "TASK_STATE_FAILED"}, AuditOutcomeSuccess},
		{"subscribing to a failed task too", map[string]any{"operation": "SubscribeToTask", "taskState": "TASK_STATE_FAILED"}, AuditOutcomeSuccess},
		{"json-rpc error", map[string]any{"operation": "GetTask", "isError": true}, AuditOutcomeFailed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := doc(c.a2a)
			assert.Equal(t, c.want, auditGatewayOutcome(d))
			assert.True(t, evalOS(t, auditOutcomeQuery(c.want), d), "the outcome filter agrees")
			for _, other := range []string{AuditOutcomeSuccess, AuditOutcomeFailed, AuditOutcomeDenied} {
				if other != c.want {
					assert.False(t, evalOS(t, auditOutcomeQuery(other), d), "not also %s", other)
				}
			}
		})
	}

	// A denial stays a denial whatever the task state says.
	denied := map[string]any{
		"audit_source": auditSourceGateway, "status": float64(401),
		"a2a": map[string]any{"taskState": "TASK_STATE_FAILED"},
	}
	assert.Equal(t, AuditOutcomeDenied, auditGatewayOutcome(denied))
	assert.True(t, evalOS(t, auditOutcomeQuery(AuditOutcomeDenied), denied))
}
