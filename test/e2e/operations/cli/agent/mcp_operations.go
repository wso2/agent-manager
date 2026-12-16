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

// amctl agent mcp commands as thin, assertion-backed operations over the amctl
// harness, in the cliagent package beside llm_operations.go, reusing its
// DeleteResult. `agent mcp delete` needs --yes for a whole-config delete (the llm
// equivalent does not).
package cliagent

import (
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
	"github.com/wso2/agent-manager/test/e2e/framework/amctl"
)

// AgentMCPConfig is the configuration document `agent mcp create`/`show --json` prints.
type AgentMCPConfig = framework.AgentConfigDocument

// AgentMCPConfigList is the list response `agent mcp list --json` prints.
type AgentMCPConfigList struct {
	Count int              `json:"count"`
	List  []AgentMCPConfig `json:"list"`
}

// Names returns the config names in the list, for membership assertions.
func (l AgentMCPConfigList) Names() []string {
	names := make([]string, 0, len(l.List))
	for _, c := range l.List {
		names = append(names, c.Metadata.Name)
	}
	return names
}

// CreateAgentMCPParams are the inputs to `agent mcp create`.
type CreateAgentMCPParams struct {
	Name        string
	Env         string
	Proxy       string
	URLEnv      string
	APIKeyEnv   string
	Description string
}

// CreateAgentMCP runs `agent mcp create <agent>` and returns the config.
func CreateAgentMCP(g Gomega, h *amctl.Harness, org, project, agent string, p CreateAgentMCPParams) AgentMCPConfig {
	args := []string{"agent", "mcp", "create", agent, "--name", p.Name, "--proxy", p.Proxy}
	if p.URLEnv != "" {
		args = append(args, "--url-env", p.URLEnv)
	}
	if p.APIKeyEnv != "" {
		args = append(args, "--api-key-env", p.APIKeyEnv)
	}
	if p.Description != "" {
		args = append(args, "--description", p.Description)
	}
	args = append(args, "--org", org, "--project", project, "--json")
	return amctl.DecodeData[AgentMCPConfig](g, h.Run(args...))
}

// GetAgentMCP runs `agent mcp show <agent> --name` and returns the config.
func GetAgentMCP(g Gomega, h *amctl.Harness, org, project, agent, name string) AgentMCPConfig {
	return amctl.DecodeData[AgentMCPConfig](g, h.Run(
		"agent", "mcp", "show", agent, "--name", name,
		"--org", org, "--project", project, "--json"))
}

// GetAgentMCPExpectError runs `agent mcp show` expecting a non-zero exit (e.g. the
// config no longer exists) and returns the error envelope — the deletion check.
func GetAgentMCPExpectError(g Gomega, h *amctl.Harness, org, project, agent, name string) amctl.EnvelopeError {
	return h.Run("agent", "mcp", "show", agent, "--name", name,
		"--org", org, "--project", project, "--json").ExpectError(g)
}

// ListAgentMCP runs `agent mcp list <agent>` and returns the (type=mcp) configs.
func ListAgentMCP(g Gomega, h *amctl.Harness, org, project, agent string) AgentMCPConfigList {
	return amctl.DecodeData[AgentMCPConfigList](g, h.Run(
		"agent", "mcp", "list", agent,
		"--org", org, "--project", project, "--json"))
}

// DeleteAgentMCP runs `agent mcp delete <agent> --name --yes` (whole-config delete)
// and returns the delete result. --yes is required because the harness runs with
// a non-terminal stdin and the command refuses an unconfirmed whole-config delete.
func DeleteAgentMCP(g Gomega, h *amctl.Harness, org, project, agent, name string) DeleteResult {
	return amctl.DecodeData[DeleteResult](g, h.Run(
		"agent", "mcp", "delete", agent, "--name", name, "--yes",
		"--org", org, "--project", project, "--json"))
}
