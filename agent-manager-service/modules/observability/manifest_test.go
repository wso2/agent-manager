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
	"slices"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// TestUserTracesScope: the scopes observability-query asks of a user token are
// the module's permissions to read traces and scores.
func TestUserTracesScope(t *testing.T) {
	if got := rbac.Permission(TracesRead).Scope(); got != obsproto.UserTracesScope {
		t.Errorf("a user token carries %q, observability-query asks for %q", got, obsproto.UserTracesScope)
	}
	if got := rbac.Permission(ScoreRead).Scope(); got != obsproto.UserScoresScope {
		t.Errorf("a user token carries %q, observability-query's score routes ask for %q", got, obsproto.UserScoresScope)
	}
}

// TestWorkloads: observability-query is the only workload; it is required
// and holds only the scopes of its own calls, never traces.read.
func TestWorkloads(t *testing.T) {
	ws := (module{}).Manifest().Workloads
	if len(ws) != 1 || ws[0].Name != QueryWorkload || !ws[0].Required {
		t.Fatalf("workloads = %+v, want only observability-query, required", ws)
	}
	if !slices.Equal(ws[0].Scopes, []string{obsproto.ScopeTracesDelete, obsproto.ScopeHealthReport, obsproto.ScopeRunsExecute}) {
		t.Errorf("observability-query's scopes = %v", ws[0].Scopes)
	}
	if !slices.Equal(ws[0].Protocols, []string{obsproto.Protocol}) {
		t.Errorf("observability-query speaks %v", ws[0].Protocols)
	}
}

// TestEvaluationGrants: the roles get main's evaluator, monitor and score
// permissions, every role keeps trace:read, and only Agent Manager Admin may
// write custom code and manage the judge connection.
func TestEvaluationGrants(t *testing.T) {
	grants := (module{}).Manifest().RoleGrants
	monitors := []string{PermMonitorRead, PermMonitorCreate, PermMonitorUpdate, PermMonitorDelete, PermMonitorExecute, PermScoreRead}
	for role, want := range map[string][]string{
		"Agent Manager Admin": {PermEvaluatorRead, PermEvaluatorCreate, PermEvaluatorUpdate, PermEvaluatorDelete, PermEvaluatorWriteCode, PermJudgeManage},
		"AI Lead":             {PermEvaluatorRead, PermEvaluatorCreate, PermEvaluatorUpdate, PermEvaluatorDelete},
		"Developer":           {PermEvaluatorRead},
		"Platform Engineer":   {PermEvaluatorRead},
	} {
		want = append(append([]string{PermTracesRead}, want...), monitors...)
		got := slices.Clone(grants[role])
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s gets %v, want %v", role, got, want)
		}
	}
	if len(grants) != 4 {
		t.Errorf("grants to %d roles, want 4", len(grants))
	}
}
