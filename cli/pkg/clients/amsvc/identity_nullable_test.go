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

package amsvc_test

import (
	"encoding/json"
	"github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clients/amsvc/nullable"
	"testing"
)

func TestAgentIdentityUpdateJSONStates(t *testing.T) {
	for _, state := range []string{"absent", "null", "value"} {
		t.Run(state, func(t *testing.T) {
			var field nullable.Nullable[gen.AgentIdentity]
			if state == "null" {
				field.SetNull()
			}
			if state == "value" {
				field.Set(gen.AgentIdentity{Source: gen.TrustedIdp, Issuer: "https://idp.example.com", Claims: []gen.AgentIdentityClaim{{Claim: "sub", Value: "test-agent"}}})
			}
			for _, request := range []any{gen.AgentSpec{Identity: field}, gen.CreateAgentRequest{Identity: field}} {
				b, err := json.Marshal(request)
				if err != nil {
					t.Fatal(err)
				}
				var got map[string]json.RawMessage
				if err := json.Unmarshal(b, &got); err != nil {
					t.Fatal(err)
				}
				value, present := got["identity"]
				if present != (state != "absent") {
					t.Fatalf("%s: presence %v", state, present)
				}
				if state == "null" && string(value) != "null" {
					t.Fatalf("null became %s", value)
				}
				if state == "value" && (len(value) == 0 || string(value) == "null") {
					t.Fatalf("identity lost: %s", value)
				}
			}
		})
	}
	b, err := json.Marshal(gen.RepositoryConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	// The create command explicitly sets null; the generator's non-optional field needs a specified state.
	var repository gen.RepositoryConfig
	repository.SecretRef.SetNull()
	b, err = json.Marshal(repository)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if string(got["secretRef"]) != "null" {
		t.Fatalf("public secret=%s", got["secretRef"])
	}
}
