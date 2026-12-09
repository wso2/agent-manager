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
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
)

func TestWriteArtifactGuardError(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		wrote   bool
		status  int
		wantSub string
	}{
		{"read only", gwerr.ErrArtifactReadOnly, true, http.StatusForbidden, "ARTIFACT_READ_ONLY"},
		{"deployed wrapped", fmt.Errorf("x: %w", gwerr.ErrArtifactDeployed), true, http.StatusConflict, "ARTIFACT_DEPLOYED"},
		{"other", errors.New("other"), false, http.StatusOK, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			if got := writeArtifactGuardError(rec, tc.err); got != tc.wrote {
				t.Fatalf("wrote = %v, want %v", got, tc.wrote)
			}
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			if tc.wrote && !strings.Contains(rec.Body.String(), tc.wantSub) {
				t.Fatalf("body %q lacks %q", rec.Body.String(), tc.wantSub)
			}
			if !tc.wrote && rec.Body.Len() != 0 {
				t.Fatalf("body = %q, want empty", rec.Body.String())
			}
		})
	}
}

func TestHandleCommonErrorsMapsArtifactGuards(t *testing.T) {
	for err, want := range map[error]int{
		gwerr.ErrArtifactReadOnly: http.StatusForbidden,
		gwerr.ErrArtifactDeployed: http.StatusConflict,
	} {
		rec := httptest.NewRecorder()
		handleCommonErrors(rec, err, "fallback")
		if rec.Code != want {
			t.Errorf("%v: status = %d, want %d", err, rec.Code, want)
		}
	}
}
