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

package observability

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/catalog"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// TestTypesMatchTheSpec: each type a handler reads or writes has the JSON fields of its model in the API spec.
func TestTypesMatchTheSpec(t *testing.T) {
	for _, pair := range []struct {
		ours, spec any
		response   bool
	}{
		{AgentSetup{}, apiv1.AgentSetup{}, true},
		{EvaluatorResponse{}, apiv1.EvaluatorResponse{}, true},
		{catalog.ConfigParam{}, apiv1.EvaluatorConfigParam{}, true},
		{EvaluatorListResponse{}, apiv1.EvaluatorListResponse{}, true},
		{MonitorEvaluator{}, apiv1.MonitorEvaluator{}, true},
		{MonitorResponse{}, apiv1.MonitorResponse{}, true},
		{MonitorListResponse{}, apiv1.MonitorListResponse{}, true},
		{JudgeConnectionResponse{}, apiv1.JudgeConnectionResponse{}, true},
		{PlaneView{}, apiv1.ObservabilityPlane{}, true},
		{PlaneReport{}, apiv1.ObservabilityPlaneReport{}, true},
		{PlaneOrganization{}, apiv1.ObservabilityPlaneOrganization{}, true},
		{PlaneCredential{}, apiv1.ObservabilityPlaneCredential{}, true},
		{JoinCode{}, apiv1.ObservabilityPlaneJoinCode{}, true},
		{ConnectPlaneRequest{}, apiv1.ConnectObservabilityPlaneRequest{}, false},
		{JoinPlaneRequest{}, apiv1.JoinObservabilityPlaneRequest{}, false},
		{CreateEvaluatorRequest{}, apiv1.CreateEvaluatorRequest{}, false},
		{UpdateEvaluatorRequest{}, apiv1.UpdateEvaluatorRequest{}, false},
		{CreateMonitorRequest{}, apiv1.CreateMonitorRequest{}, false},
		{UpdateMonitorRequest{}, apiv1.UpdateMonitorRequest{}, false},
		{JudgeConnectionRequest{}, apiv1.JudgeConnectionRequest{}, false},
	} {
		name := reflect.TypeOf(pair.ours).Name()
		ours, spec := jsonFields(reflect.TypeOf(pair.ours)), jsonFields(reflect.TypeOf(pair.spec))
		require.NotEmpty(t, spec, name)
		assert.Equal(t, slices.Sorted(maps.Keys(spec)), slices.Sorted(maps.Keys(ours)), name)
		if !pair.response {
			continue
		}
		for field, optional := range spec {
			assert.False(t, !optional && ours[field], "%s.%s: the spec requires it, so it can't be omitempty", name, field)
		}
	}

	rec := httptest.NewRecorder()
	writeError(rec, http.StatusBadRequest, "bad")
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, slices.Sorted(maps.Keys(jsonFields(reflect.TypeOf(apiv1.ObservabilityErrorResponse{})))), slices.Sorted(maps.Keys(body)), "an error")
}

// jsonFields maps a struct's JSON field names to whether they are omitempty.
func jsonFields(t reflect.Type) map[string]bool {
	out := map[string]bool{}
	for i := range t.NumField() {
		tag := t.Field(i).Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		out[name] = strings.Contains(opts, "omitempty")
	}
	return out
}
