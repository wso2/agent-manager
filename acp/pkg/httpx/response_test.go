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

package httpx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An error with additionalData is sent whole; additionalData that cannot be encoded is left out, and the status,
// code and message are still sent.
func TestWriteErrorResponseWithData(t *testing.T) {
	w := httptest.NewRecorder()
	WriteErrorResponseWithData(w, http.StatusConflict, "in use", "", "MODEL_ENDPOINT_IN_USE",
		map[string]any{"models": []map[string]string{{"model": "gpt"}}})
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.JSONEq(t, `{"message":"in use","code":"MODEL_ENDPOINT_IN_USE","additionalData":{"models":[{"model":"gpt"}]}}`,
		w.Body.String())

	w = httptest.NewRecorder()
	WriteErrorResponseWithData(w, http.StatusConflict, "in use", "", "MODEL_ENDPOINT_IN_USE", map[string]any{"bad": func() {}})
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Equal(t, "application/json", w.Header().Get("Content-Type"))
	var got map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, map[string]any{"message": "in use", "code": "MODEL_ENDPOINT_IN_USE"}, got)
}
