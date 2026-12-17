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

package model

import (
	"reflect"
	"testing"

	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/config"
)

// testRoot builds root → model and root → model-endpoint, so flag parsing and
// the RunE wiring are exercised end to end.
func testRoot(t *testing.T, client clientFn) *cobra.Command {
	t.Helper()
	ios, _, _ := testIO(true, false)
	f := &cmdutil.Factory{
		IOStreams: ios,
		Prompter:  &fakePrompter{confirmOK: true},
		AIGateway: client,
		Config: func() (*config.Config, error) {
			return &config.Config{CurrentInstance: "default",
				Instances: map[string]config.Instance{"default": {URL: "http://test", CurrentOrg: "acme"}}}, nil
		},
	}
	root := &cobra.Command{Use: "amctl", SilenceErrors: true, SilenceUsage: true}
	cmdutil.EnableOrgOverride(root, f)
	root.AddCommand(NewModelCmd(f), NewModelEndpointCmd(f))
	return root
}

func TestCommandsRunThroughCobra(t *testing.T) {
	list := map[string]any{"count": 0, "list": []any{}, "pagination": map[string]any{}}
	client, rec := newServer(t, map[string]reply{
		"GET /models":                                  {200, list},
		"GET /models/chat":                             {200, modelDoc()},
		"GET /models/chat/gateway-config":              {200, modelGateway()},
		"POST /models":                                 {201, modelDoc()},
		"PUT /models/chat":                             {200, modelDoc()},
		"PUT /models/chat/gateway-config":              {200, modelGateway()},
		"DELETE /models/chat":                          {204, nil},
		"POST /models/chat/detach":                     {200, modelDoc()},
		"GET /model-endpoints":                         {200, list},
		"GET /model-endpoints/partners":                {200, endpointDoc("partners", false)},
		"GET /model-endpoints/partners/gateway-config": {200, endpointGateway()},
		"POST /model-endpoints":                        {201, endpointDoc("partners", false)},
		"PUT /model-endpoints/partners":                {200, endpointDoc("partners", false)},
		"PUT /model-endpoints/partners/gateway-config": {200, endpointGateway()},
		"DELETE /model-endpoints/partners":             {204, nil},
		"POST /model-endpoints/partners/detach":        {200, endpointDoc("partners", false)},
		"GET " + keysPath:                              {200, map[string]any{"keys": []any{}}},
		"POST " + keysPath:                             {201, keyResponse(true)},
		"PUT " + keysPath + "/k":                       {200, keyResponse(true)},
		"DELETE " + keysPath + "/k":                    {204, nil},
	})
	runs := [][]string{
		{"model", "list", "--provider", "p", "--limit", "10", "--offset", "20"},
		{"model", "create", "chat", "--display-name", "Chat", "--target", "provider=a,model=m,alias=x",
			"--target", "provider=b,model=m,alias=y", "--routing", "model-weighted-round-robin@v1",
			"--routing-params", `{"models": [{"model": "x", "weight": 2}]}`},
		{"model", "show", "chat"},
		{"model", "create", "chat", "--display-name", "Chat", "--target", "p:m", "--gateways", "blue"},
		{"model", "update", "chat", "--description", "x", "--endpoints", "partners"},
		{"model", "deploy", "chat", "--gateways", "blue"},
		{"model", "export", "chat"},
		{"model", "detach", "chat", "--yes"},
		{"model", "delete", "chat", "--yes"},
		{"model-endpoint", "list", "--limit", "5"},
		{"model-endpoint", "show", "partners"},
		{"model-endpoint", "create", "partners", "--display-name", "P", "--context", "/p", "--inbound-format", "openai"},
		{"model-endpoint", "update", "partners", "--version", "v2.0"},
		{"model-endpoint", "deploy", "partners", "--none"},
		{"model-endpoint", "detach", "partners", "--yes"},
		{"model-endpoint", "delete", "partners", "--yes"},
		{"model-endpoint", "api-key", "list", "partners"},
		{"model-endpoint", "api-key", "create", "partners", "--name", "k"},
		{"model-endpoint", "api-key", "rotate", "partners", "k", "--yes"},
		{"model-endpoint", "api-key", "revoke", "partners", "k", "--yes"},
	}
	for _, args := range runs {
		root := testRoot(t, client)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
	// update sent only what was given, over what the server had.
	spec := rec.body("PUT /models/chat")["spec"].(map[string]any)
	if spec["description"] != "x" || !reflect.DeepEqual(spec["endpoints"], []any{"partners"}) || spec["modelName"] != "chat-standard" {
		t.Errorf("update spec = %v", spec)
	}
	if q := rec.query["GET /models"]; q != "limit=10&offset=20&provider=p" {
		t.Errorf("list query = %q", q)
	}
	if q := rec.query["GET /model-endpoints"]; q != "limit=5&offset=0" {
		t.Errorf("endpoint list query = %q", q)
	}
	// export reads only.
	if spec := rec.body("PUT /model-endpoints/partners")["spec"].(map[string]any); spec["version"] != "v2.0" {
		t.Errorf("endpoint update spec = %v", spec)
	}
}

// --target is a string array, so the commas of the keyed form are not split.
func TestKeyedTargetFlagKeepsCommas(t *testing.T) {
	client, rec := newServer(t, map[string]reply{"POST /models": {201, modelDoc()}})
	root := testRoot(t, client)
	root.SetArgs([]string{"model", "create", "chat", "--display-name", "Chat",
		"--target", "provider=a,model=m,alias=x", "--target", "b:m", "--routing", "model-round-robin"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	spec := rec.body("POST /models")["spec"].(map[string]any)
	want := []any{map[string]any{"provider": "a", "name": "m", "alias": "x"}, map[string]any{"provider": "b", "name": "m"}}
	if !reflect.DeepEqual(spec["targets"], want) {
		t.Errorf("targets = %v", spec["targets"])
	}
	if r := spec["routing"].(map[string]any)["policy"]; !reflect.DeepEqual(r, map[string]any{"name": "model-round-robin", "version": "v1"}) {
		t.Errorf("policy = %v", r)
	}
}
