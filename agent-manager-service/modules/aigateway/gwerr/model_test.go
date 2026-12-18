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

package gwerr_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
)

// A bound-agents refusal names each configuration once, says whether force helps, and wraps its sentinel.
func TestBoundAgentsError(t *testing.T) {
	uses := []gwerr.BoundAgentUse{
		{AgentName: "support", ConfigurationName: "llm"},
		{AgentName: "support", ConfigurationName: "llm", Endpoint: "partners"},
		{AgentName: "billing", ConfigurationName: "chat"},
	}
	err := &gwerr.BoundAgentsError{Err: gwerr.ErrModelInUse, Change: "renaming the model", Uses: uses}
	assert.Equal(t, gwerr.ErrModelInUse.Error()+": renaming the model would break agent model configurations "+
		"support/llm, billing/chat; repeat with force=true to change it anyway", err.Error())
	assert.True(t, errors.Is(err, gwerr.ErrModelInUse))

	err.NoForce = true
	assert.Equal(t, gwerr.ErrModelInUse.Error()+": renaming the model would cut off agent model configurations "+
		"support/llm, billing/chat; delete them, or switch them to another Model, first", err.Error())
}

// An endpoint refusal lists its Models, with why when there is a reason, and wraps its sentinel.
func TestEndpointModelsError(t *testing.T) {
	err := &gwerr.EndpointModelsError{
		Err:    gwerr.ErrModelEndpointInUse,
		Detail: "Models name it:",
		Models: []gwerr.EndpointModel{{Model: "gpt"}, {Model: "claude", Reason: "no transformer"}},
	}
	assert.Equal(t, gwerr.ErrModelEndpointInUse.Error()+": Models name it: gpt, claude (no transformer)", err.Error())
	assert.True(t, errors.Is(err, gwerr.ErrModelEndpointInUse))
}
