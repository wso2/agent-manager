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

package gwsvc

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/modelv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
)

// A gateway rule a core change breaks reaches the core as a refusal with its code; any other error passes as it is.
func TestRefusalCodes(t *testing.T) {
	assert.NoError(t, refusal(nil))
	other := errors.New("boom")
	assert.Same(t, other, refusal(other))

	for _, tc := range []struct {
		name string
		err  error
		code string
		data string
	}{
		{
			"an endpoint that stops serving a Model",
			&gwerr.EndpointModelsError{Err: gwerr.ErrModelEndpointUnservable, Models: []gwerr.EndpointModel{{Model: "gpt"}}},
			"MODEL_ENDPOINT_UNSERVABLE", "models",
		},
		{
			"an endpoint Models are deployed with",
			&gwerr.EndpointModelsError{Err: gwerr.ErrModelEndpointInUse, Models: []gwerr.EndpointModel{{Model: "gpt"}}},
			"MODEL_ENDPOINT_IN_USE", "models",
		},
		{
			"agents bound to the Model",
			&gwerr.BoundAgentsError{Err: gwerr.ErrModelInUse, Uses: []gwerr.BoundAgentUse{{AgentName: "a"}}},
			"MODEL_IN_USE", "affectedBindings",
		},
		{
			"agents bound through the endpoint",
			&gwerr.BoundAgentsError{Err: gwerr.ErrModelEndpointInUse, Uses: []gwerr.BoundAgentUse{{AgentName: "a"}}},
			"MODEL_ENDPOINT_IN_USE", "affectedBindings",
		},
		{"a provider not on the gateway", fmt.Errorf("%w: p", gwerr.ErrModelNotOnGateway), "PREREQUISITE_NOT_DEPLOYED", ""},
		{"a provider route that lets nothing through", fmt.Errorf("%w: p", gwerr.ErrModelProviderRouteClosed), "PROVIDER_ROUTE_CLOSED", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r *modelv1.Refusal
			require.ErrorAs(t, refusal(tc.err), &r)
			assert.Equal(t, tc.code, r.Code)
			assert.Equal(t, tc.err.Error(), r.Message)
			if tc.data != "" {
				assert.Contains(t, r.Data, tc.data)
			}
		})
	}
}
