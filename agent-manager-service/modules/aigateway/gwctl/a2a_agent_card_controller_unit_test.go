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

package gwctl

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
)

// cardServiceStub stands in for the card service; only SetA2ACardSource is wired.
type cardServiceStub struct {
	gwsvc.A2AAgentCardService
	SetSourceFunc func(ctx context.Context, ouID, projectName, agentName, envName, sourceURL string) error
}

func (s *cardServiceStub) SetA2ACardSource(ctx context.Context, ouID, projectName, agentName, envName, sourceURL string) error {
	return s.SetSourceFunc(ctx, ouID, projectName, agentName, envName, sourceURL)
}

func TestSetAgentCardSourceErrorsMapToStatusCodes(t *testing.T) {
	for sentinel, code := range map[error]int{
		gwerr.ErrA2AProxyOriginChangeNeedsAuthReset: http.StatusConflict,
		gwerr.ErrA2ACardURLNotProxyable:             http.StatusBadRequest,
		ssrf.ErrInvalidURL:                          http.StatusBadRequest,
		gwerr.ErrAgentCardSourceNotExternal:         http.StatusBadRequest,
	} {
		t.Run(sentinel.Error(), func(t *testing.T) {
			stub := &cardServiceStub{SetSourceFunc: func(context.Context, string, string, string, string, string) error {
				return fmt.Errorf("wrapped: %w", sentinel)
			}}
			rec := httptest.NewRecorder()
			NewA2AAgentCardController(stub).SetAgentCardSource(rec,
				agentEnvRequest(http.MethodPut, "agent-card/source", `{"url":"https://other.example/.well-known/agent-card.json"}`))
			assert.Equal(t, code, rec.Code)
		})
	}
}
