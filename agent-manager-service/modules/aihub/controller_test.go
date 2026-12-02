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
package aihub

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

func TestWriteAPIPortalError(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{ErrPortalNotFound, http.StatusNotFound, CodePortalNotFound},
		{ErrPortalHandleTaken, http.StatusConflict, CodePortalHandleTaken},
		{fmt.Errorf("%w: bad handle", httpx.ErrInvalidInput), http.StatusBadRequest, httpx.ErrCodeInvalidInput},
		{fmt.Errorf("%w: refused key", ErrPortalUnavailable), http.StatusServiceUnavailable, CodePortalUnavailable},
		{fmt.Errorf("%w: changed", httpx.ErrConflict), http.StatusConflict, httpx.ErrCodeConflict},
	}
	for _, tc := range cases {
		t.Run(tc.err.Error(), func(t *testing.T) {
			w := httptest.NewRecorder()
			writeAPIPortalError(w, httptest.NewRequest(http.MethodGet, "/", nil), tc.err, "fallback")
			assert.Equal(t, tc.status, w.Code)
			var body struct{ Code string }
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, tc.code, body.Code)
		})
	}

	t.Run("an unexpected error is not leaked", func(t *testing.T) {
		w := httptest.NewRecorder()
		writeAPIPortalError(w, httptest.NewRequest(http.MethodGet, "/", nil), errors.New("pq: relation does not exist"), "Failed to list API portals")
		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.NotContains(t, w.Body.String(), "pq:")
		assert.Contains(t, w.Body.String(), "Failed to list API portals")
	})
}
