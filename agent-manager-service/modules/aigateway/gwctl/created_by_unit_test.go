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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

func TestCreateLLMProxyRecordsCallerSubject(t *testing.T) {
	tests := []struct {
		name      string
		principal *modkit.Principal
		want      string
	}{
		{
			name:      "signed-in user",
			principal: &modkit.Principal{User: "alice"},
			want:      "alice",
		},
		{
			name:      "no user principal falls back to system",
			principal: nil,
			want:      "system",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stored *gwmodels.LLMProxy
			h := newProxyHarness()
			h.proxies.ExistsFunc = func(_, _ string) (bool, error) { return false, nil }
			h.proxies.CreateFunc = func(_ context.Context, p *gwmodels.LLMProxy, _, _, _, _ string) error {
				p.UUID = proxyTestProxy
				p.Handle = "px"
				stored = p
				return nil
			}
			h.proxies.GetByIDFunc = func(_, _ string) (*gwmodels.LLMProxy, error) {
				return stored, nil
			}

			req := httptest.NewRequest(http.MethodPost, "/llm-proxies", strings.NewReader(proxyDocument("")))
			ctx := modkit.WithOrgID(req.Context(), proxyTestOrg)
			if tt.principal != nil {
				ctx = modkit.WithPrincipal(ctx, *tt.principal)
			}
			rec := httptest.NewRecorder()
			h.controller().CreateLLMProxy(rec, req.WithContext(ctx))

			require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
			require.NotNil(t, stored)
			require.Equal(t, tt.want, stored.CreatedBy)

			var doc apiv1.LlmProxyDocument
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &doc))
			require.NotNil(t, doc.Status)
			require.NotNil(t, doc.Status.CreatedBy)
			require.Equal(t, tt.want, *doc.Status.CreatedBy)
		})
	}
}
