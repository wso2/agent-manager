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

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// TestUserTracesScope: the scope observability-controller asks of a user
// token is the module's permission to read traces.
func TestUserTracesScope(t *testing.T) {
	if got := rbac.Permission(TracesRead).Scope(); got != obsproto.UserTracesScope {
		t.Errorf("a user token carries %q, observability-controller asks for %q", got, obsproto.UserTracesScope)
	}
}

// TestUserScoresScope: the scope observability-controller asks of a user token to read scores is the module's permission.
func TestUserScoresScope(t *testing.T) {
	if got := rbac.Permission(ScoreRead).Scope(); got != obsproto.UserScoresScope {
		t.Errorf("a user token carries %q, observability-controller asks for %q", got, obsproto.UserScoresScope)
	}
}

// TestUserMonitorScope: the scope observability-controller asks of a user token
// on its run routes is the module's permission to read monitors.
func TestUserMonitorScope(t *testing.T) {
	if got := rbac.Permission(MonitorRead).Scope(); got != obsproto.UserMonitorReadScope {
		t.Errorf("a user token carries %q, observability-controller asks for %q", got, obsproto.UserMonitorReadScope)
	}
}

// TestWorkloads: observability-controller of the shared plane and of a connected plane are the workloads; neither is
// required, so no shared plane is no fault, and each holds only the channel's scope, never traces.read.
func TestWorkloads(t *testing.T) {
	ws := (module{}).Manifest().Workloads
	if len(ws) != 2 || ws[0].Name != ControllerWorkload || ws[1].Name != PlaneWorkload {
		t.Fatalf("workloads = %+v, want observability-controller and observability-plane", ws)
	}
	for _, w := range ws {
		if w.Required {
			t.Errorf("%s is required", w.Name)
		}
		if !slices.Equal(w.Scopes, []string{obsproto.ScopeChannel}) {
			t.Errorf("%s's scopes = %v", w.Name, w.Scopes)
		}
		if !slices.Equal(w.Protocols, []string{obsproto.Protocol}) {
			t.Errorf("%s speaks %v", w.Name, w.Protocols)
		}
	}
}

// TestSpanKeysNeedTheAgentKeyPermission: the span key route checks the core's
// agent:token_manage.
func TestSpanKeysNeedTheAgentKeyPermission(t *testing.T) {
	if permAgentTokenManage != string(rbac.AgentTokenManage) {
		t.Errorf("the span key route checks %q, want %q", permAgentTokenManage, rbac.AgentTokenManage)
	}
}

// TestSpanKeyAuditAction: the contract names the action the span key route
// records, as the host names it.
func TestSpanKeyAuditAction(t *testing.T) {
	if got := Name + ":" + auditSpanKeyCreate; got != spankeyv1.AuditAction {
		t.Errorf("the route records %q, the contract names %q", got, spankeyv1.AuditAction)
	}
}

// TestEvaluationGrants: every role keeps trace:read, and only the admin writes code and manages the judge connection and the plane.
func TestEvaluationGrants(t *testing.T) {
	grants := (module{}).Manifest().RoleGrants
	monitors := []string{PermMonitorRead, PermMonitorCreate, PermMonitorUpdate, PermMonitorDelete, PermMonitorExecute, PermScoreRead}
	for role, want := range map[string][]string{
		"Agent Manager Admin": {PermEvaluatorRead, PermEvaluatorCreate, PermEvaluatorUpdate, PermEvaluatorDelete, PermEvaluatorWriteCode, PermJudgeManage, PermPlaneManage},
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
