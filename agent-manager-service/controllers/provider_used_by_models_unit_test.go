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
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

// A provider that Models target is refused with the shape the model endpoint 409s send: additionalData.models as
// [{model}].
func TestProviderUsedByModelsNamesThemAsTheEndpointRefusalsDo(t *testing.T) {
	w := httptest.NewRecorder()
	writeProviderError(w, &repositories.LLMProviderUsedByModelsError{Provider: "openai-prod", Models: []string{"a", "b"}}, "")
	require.Equal(t, http.StatusConflict, w.Code)
	var body struct {
		Code           string `json:"code"`
		AdditionalData struct {
			Models []map[string]string `json:"models"`
		} `json:"additionalData"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "LLM_PROVIDER_USED_BY_MODELS", body.Code)
	assert.Equal(t, []map[string]string{{"model": "a"}, {"model": "b"}}, body.AdditionalData.Models)
}
