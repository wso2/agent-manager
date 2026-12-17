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
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
)

func TestWriteArtifactGuardError(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"read-only", gwerr.ErrArtifactReadOnly, http.StatusForbidden, gwerr.ErrCodeArtifactReadOnly},
		{"wrapped read-only", fmt.Errorf("guard: %w", gwerr.ErrArtifactReadOnly), http.StatusForbidden, gwerr.ErrCodeArtifactReadOnly},
		{"deployed", gwerr.ErrArtifactDeployed, http.StatusConflict, gwerr.ErrCodeArtifactDeployed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()

			require.True(t, writeArtifactGuardError(rec, tt.err))

			assert.Equal(t, tt.status, rec.Code)
			assert.Contains(t, rec.Body.String(), tt.code)
		})
	}

	rec := httptest.NewRecorder()
	assert.False(t, writeArtifactGuardError(rec, errors.New("other")))
	assert.Empty(t, rec.Body.String(), "an unrelated error writes nothing")
}
