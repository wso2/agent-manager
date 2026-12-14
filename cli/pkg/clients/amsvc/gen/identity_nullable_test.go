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

package gen_test

import (
	"encoding/json"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/clients/amsvc/nullable"

	"github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
)

func TestAgentIdentityNullableRoundTrip(t *testing.T) {
	identity := gen.AgentIdentity{Source: gen.TrustedIdp, Issuer: "https://idp.example.com/", Claims: []gen.AgentIdentityClaim{{Claim: "sub", Value: "6db"}}}
	for name, newRequest := range map[string]func() (any, *nullable.Nullable[gen.AgentIdentity]){
		"AgentSpec": func() (any, *nullable.Nullable[gen.AgentIdentity]) {
			request := &gen.AgentSpec{}
			return request, &request.Identity
		},
		"CreateAgentRequest": func() (any, *nullable.Nullable[gen.AgentIdentity]) {
			request := &gen.CreateAgentRequest{}
			return request, &request.Identity
		},
	} {
		for _, state := range []string{"absent", "null", "value"} {
			t.Run(name+"/"+state, func(t *testing.T) {
				in, field := newRequest()
				field.Set(identity)
				switch state {
				case "absent":
					field.SetUnspecified()
				case "null":
					field.SetNull()
				}
				body, err := json.Marshal(in)
				if err != nil {
					t.Fatal(err)
				}
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(body, &fields); err != nil {
					t.Fatal(err)
				}
				raw, present := fields["identity"]
				if present != (state != "absent") || (state == "null" && string(raw) != "null") {
					t.Fatalf("identity: present=%v, raw=%s; want %s", present, raw, state)
				}
				out, decoded := newRequest()
				if err := json.Unmarshal(body, out); err != nil {
					t.Fatal(err)
				}
				if decoded.IsSpecified() != (state != "absent") || decoded.IsNull() != (state == "null") {
					t.Fatalf("identity state after decode: %v; want %s", decoded, state)
				}
				if state == "value" {
					got, err := decoded.Get()
					if err != nil || got.Source != identity.Source || got.Issuer != identity.Issuer || len(got.Claims) != 1 || got.Claims[0] != identity.Claims[0] {
						t.Fatalf("identity after decode: %+v, error: %v", got, err)
					}
				}
				roundTrip, err := json.Marshal(out)
				if err != nil || string(body) != string(roundTrip) {
					t.Fatalf("round trip changed JSON: %s -> %s, error: %v", body, roundTrip, err)
				}
			})
		}
	}
}
