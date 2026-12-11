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

package kinds

import (
	"context"
	"errors"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

func asCLI(err error, out *clierr.CLIError) bool { return errors.As(err, out) }

func settingsDoc(spec map[string]any) apply.Doc {
	return apply.Doc{Kind: apply.KindAgentGatewaySettings, Name: "triage-bot", Owner: "triage-bot", Project: "triage",
		Body: map[string]any{"spec": spec}}
}

func TestSettingsUpdateOnlyWhenDifferent(t *testing.T) {
	var put map[string]any
	c, s := newServer(t, map[string]route{
		"GET /agents/triage-bot/configurations": {status: 200, body: map[string]any{
			"agentName": "triage-bot", "projectName": "triage", "environment": "dev", "enableApiKeySecurity": false}},
		"PUT /agents/triage-bot/deploy-settings": {status: 200, capture: &put},
	})
	h := NewGatewaySettings(c)
	d := settingsDoc(map[string]any{"enableApiKeySecurity": true})
	ch, err := h.Plan(context.Background(), d, false)
	if err != nil || ch.Action != apply.Updated {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	if _, err := h.Apply(context.Background(), d, ch); err != nil {
		t.Fatal(err)
	}
	if put["enableApiKeySecurity"] != true || s.count("PUT /agents/triage-bot/deploy-settings") != 1 {
		t.Fatalf("put = %v", put)
	}
	same := settingsDoc(map[string]any{"enableApiKeySecurity": false})
	ch, err = h.Plan(context.Background(), same, false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
}

func TestSettingsAgentMissingPlansAll(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot/configurations": {status: 404, body: map[string]any{"code": "NOT_FOUND", "message": "no"}},
	})
	ch, err := NewGatewaySettings(c).Plan(context.Background(), settingsDoc(map[string]any{"enableApiKeySecurity": true}), false)
	if err != nil || ch.Action != apply.Updated || len(ch.Fields) != 1 || ch.Fields[0] != "spec.enableApiKeySecurity" {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
}

func TestSettingsDeleteIsKept(t *testing.T) {
	c, _ := newServer(t, map[string]route{})
	act, err := NewGatewaySettings(c).Delete(context.Background(), settingsDoc(nil), false)
	if err != nil || act != apply.Kept {
		t.Fatalf("delete = %v, %v", act, err)
	}
}
