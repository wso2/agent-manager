// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

func TestPublishScores_BodyLimits(t *testing.T) {
	item := []byte(`{"evaluatorName":"e","level":"trace","traceId":"t"},`)
	oversized := append([]byte(`{"individualScores":[`), bytes.Repeat(item, maxPublishScoresBytes/len(item)+1)...)
	// The request carries no organization, so a body that decodes ends at the
	// service's 403 before any repository is used.
	svc := services.NewMonitorScoresService(nil, nil, slog.Default())
	for name, tc := range map[string]struct {
		body []byte
		want int
	}{
		"oversized": {oversized, http.StatusRequestEntityTooLarge},
		"malformed": {[]byte(`{"individualScores":`), http.StatusBadRequest},
		"no scores": {[]byte(`{}`), http.StatusBadRequest},
		"decoded":   {[]byte(`{"aggregatedScores":[{"identifier":"i","evaluatorName":"e","level":"trace"}]}`), http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/publisher/monitors/m/runs/r/scores", bytes.NewReader(tc.body))
			r.SetPathValue(utils.PathParamMonitorId, uuid.NewString())
			r.SetPathValue(utils.PathParamRunId, uuid.NewString())
			w := httptest.NewRecorder()

			NewMonitorScoresPublisherController(svc).PublishScores(w, r)

			assert.Equal(t, tc.want, w.Code)
		})
	}
}

// Any body is refused cleanly: unreadable ones with 400, readable ones at the service's 403.
func FuzzPublishScores_Body(f *testing.F) {
	f.Add([]byte(`{"individualScores":[{"evaluatorName":"e","level":"trace","traceId":"t"}]}`))
	f.Add([]byte(`{"aggregatedScores":[{"identifier":"i","evaluatorName":"e","level":"trace"}]}`))
	f.Add([]byte(`{"individualScores":[`))
	f.Add([]byte(`[]`))
	svc := services.NewMonitorScoresService(nil, nil, slog.Default())
	f.Fuzz(func(t *testing.T, body []byte) {
		r := httptest.NewRequest(http.MethodPost, "/publisher/monitors/m/runs/r/scores", bytes.NewReader(body))
		r.SetPathValue(utils.PathParamMonitorId, uuid.NewString())
		r.SetPathValue(utils.PathParamRunId, uuid.NewString())
		w := httptest.NewRecorder()

		NewMonitorScoresPublisherController(svc).PublishScores(w, r)

		if w.Code != http.StatusBadRequest && w.Code != http.StatusForbidden {
			t.Fatalf("body %q: status %d", body, w.Code)
		}
	})
}
