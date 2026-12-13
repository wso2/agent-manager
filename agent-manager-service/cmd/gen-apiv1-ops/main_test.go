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

package main

import (
	"go/parser"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sample = `
openapi: 3.0.3
x-amp-events:
  - type: ai-gateway.llm_provider.deployed
    scope: org
    category: LLM providers
    description: An LLM provider was deployed to a gateway.
    module: ai-gateway
paths:
  /agents:
    post:
      operationId: createAgent
      x-amp-event:
        type: agent.created
        scope: project
        category: Agents
        description: An agent was created.
    get:
      operationId: listAgents
  /orgs/{orgName}/gateways:
    parameters:
      - name: orgName
        in: path
    post:
      operationId: createGateway
      x-amp-module: ai-gateway
      responses:
        "501":
          $ref: "#/components/responses/ModuleDisabled"
      x-amp-event:
        type: ai-gateway.gateway.created
        scope: org
        category: Gateways
        description: A gateway was registered.
        data: none
`

func TestGenReadsModulesAndEvents(t *testing.T) {
	out, err := gen([]byte(sample))
	require.NoError(t, err)
	src := string(out)
	_, err = parser.ParseFile(token.NewFileSet(), "operations_gen.go", out, 0)
	require.NoError(t, err, src)

	assert.Contains(t, src, "package apiv1")
	assert.Contains(t, src, `{Method: "GET", Path: "/agents", OperationID: "listAgents"}`)
	assert.Contains(t, src, `{Method: "POST", Path: "/orgs/{orgName}/gateways", OperationID: "createGateway", Module: "ai-gateway"`)
	assert.Contains(t, src, `Type: "ai-gateway.gateway.created", Scope: "org", Category: "Gateways", Description: "A gateway was registered.", NoData: true, Module: "ai-gateway", Method: "POST", Path: "/orgs/{orgName}/gateways"`)
	assert.Contains(t, src, `Type: "agent.created", Scope: "project", Category: "Agents", Description: "An agent was created.", Method: "POST", Path: "/agents"`)
	assert.Contains(t, src, `Type: "ai-gateway.llm_provider.deployed", Scope: "org", Category: "LLM providers", Description: "An LLM provider was deployed to a gateway.", Module: "ai-gateway"}`)
	assert.Less(t, indexOf(src, `"agent.created"`), indexOf(src, `"ai-gateway.gateway.created"`), "event types are sorted")
}

func TestGenRefusesDuplicateEventTypes(t *testing.T) {
	_, err := gen([]byte(`
paths:
  /a:
    post:
      x-amp-event: {type: thing.created, scope: org, category: X, description: d}
  /b:
    post:
      x-amp-event: {type: thing.created, scope: org, category: X, description: d}
`))
	assert.ErrorContains(t, err, `"thing.created"`)
}

func TestGenRefusesAnEventWithoutScope(t *testing.T) {
	_, err := gen([]byte(`
paths:
  /a:
    post:
      x-amp-event: {type: thing.created, category: X, description: d}
`))
	assert.ErrorContains(t, err, "scope")
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// A module operation answers 501 while its module is off, so the spec says so:
// generated clients then decode the module_disabled body.
func TestGenRequiresModuleDisabledResponse(t *testing.T) {
	_, err := gen([]byte(`
paths:
  /gateways:
    get:
      operationId: listGateways
      x-amp-module: ai-gateway
      responses:
        "200":
          description: ok
`))
	assert.ErrorContains(t, err, `GET /gateways (ai-gateway) does not declare its "501" response`)
}

// A module operation raises its own module's event types, a core one the core's.
func TestGenRequiresEventTypesOfTheOperationsModule(t *testing.T) {
	_, err := gen([]byte(`
paths:
  /gateways:
    get:
      x-amp-module: ai-gateway
      responses: {"501": {description: off}}
  /agents:
    post:
      x-amp-event: {type: ai-gateway.thing.created, scope: org, category: X, description: d}
`))
	assert.ErrorContains(t, err, "ai-gateway.thing.created (POST /agents) is named after a module")
}
