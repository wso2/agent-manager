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

package controllers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/clients/keymanager"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// An identity provider failure answers with what it means and the identity provider's own explanation, not only a
// generic "failed".
func TestWriteOAuth2KeyError_ShowsTheIdentityProvidersExplanation(t *testing.T) {
	cases := []struct {
		name    string
		err     *keymanager.CallError
		status  int
		message string
	}{
		{
			"the platform's credential, with the identity provider's answer",
			&keymanager.CallError{
				Reason: keymanager.ReasonProvisioningCredentialRejected, UpstreamStatus: 403,
				Message: "access_denied: Insufficient privileges.", Detail: "wso2is POST https://internal/x",
			},
			http.StatusBadGateway,
			oauth2KeyCallMessages[keymanager.ReasonProvisioningCredentialRejected].message +
				" The identity provider answered: access_denied: Insufficient privileges.",
		},
		{
			"the caller's credentials",
			&keymanager.CallError{Reason: keymanager.ReasonTokenRequestRejected, UpstreamStatus: 401, Message: "invalid_client: bad secret"},
			http.StatusBadRequest,
			oauth2KeyCallMessages[keymanager.ReasonTokenRequestRejected].message + " The identity provider answered: invalid_client: bad secret",
		},
		{
			"no answer",
			&keymanager.CallError{Reason: keymanager.ReasonUnreachable, Message: "dial tcp: connection refused"},
			http.StatusBadGateway,
			"The platform could not reach the identity provider. Cause: dial tcp: connection refused",
		},
		{
			"nothing to add",
			&keymanager.CallError{Reason: keymanager.ReasonUpstreamError, UpstreamStatus: 500},
			http.StatusBadGateway,
			"The identity provider returned an error.",
		},
		{
			"an unknown reason keeps the operation's message",
			&keymanager.CallError{Reason: "something_new", UpstreamStatus: 418, Message: "teapot"},
			http.StatusBadGateway,
			"Failed to create the OAuth2 key. The identity provider answered: teapot",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			writeOAuth2KeyError(rr, req, fmt.Errorf("register: %w", c.err), "Failed to create the OAuth2 key")

			require.Equal(t, c.status, rr.Code)
			var body apiv1.ErrorResponse
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
			assert.Equal(t, c.message, body.Message)
			assert.NotContains(t, body.Message, "internal", "the logged detail stays in the log")
		})
	}
}
