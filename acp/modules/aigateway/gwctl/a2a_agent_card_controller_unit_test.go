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
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wso2/agent-manager/acp/modules/aigateway/gwerr"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/acp/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/acp/pkg/logger"
	"github.com/wso2/agent-manager/acp/pkg/ssrf"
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

// An agent with no card is what most agent overviews get, so it isn't logged; an unexpected error is.
func TestAgentCardErrorsLogOnlyUnexpected(t *testing.T) {
	for _, tc := range []struct {
		err    error
		code   int
		logged bool
	}{
		{gwerr.ErrAgentCardNotFound, http.StatusNotFound, false},
		{gwerr.ErrAgentNotDeployedInEnvironment, http.StatusNotFound, false},
		{errors.New("database is down"), http.StatusInternalServerError, true},
	} {
		t.Run(tc.err.Error(), func(t *testing.T) {
			var logs bytes.Buffer
			r := agentEnvRequest(http.MethodGet, "agent-card", "")
			r = r.WithContext(logger.WithLogger(r.Context(), slog.New(slog.NewTextHandler(&logs, nil))))
			rec := httptest.NewRecorder()
			writeAgentCardError(rec, r, fmt.Errorf("wrapped: %w", tc.err), "Failed to get agent card")
			assert.Equal(t, tc.code, rec.Code)
			assert.Equal(t, tc.logged, bytes.Contains(logs.Bytes(), []byte("Agent card request failed")), logs.String())
		})
	}
}
