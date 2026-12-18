//
// Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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
//

package utils

type AgentProvisioningType string

const (
	InternalAgent AgentProvisioningType = "internal"
	ExternalAgent AgentProvisioningType = "external"
)

type AgentType string

const (
	AgentTypeAPI         AgentType = "agent-api"
	AgentTypeExternalAPI AgentType = "external-agent-api"
)

// AgentTypeForProvisioning is the agentType.type the API reports for an agent.
// It is not stored: it follows from the provisioning type one-to-one.
func AgentTypeForProvisioning(provisioningType string) AgentType {
	if provisioningType == string(InternalAgent) {
		return AgentTypeAPI
	}
	return AgentTypeExternalAPI
}

type InputInterfaceType string

const (
	InputInterfaceTypeHTTP InputInterfaceType = "HTTP"
)

// HealthCheckType is how a health check reaches the agent: TCP opens a connection
// to the port, HTTP sends a GET request to a path.
type HealthCheckType string

const (
	HealthCheckTypeTCP  HealthCheckType = "TCP"
	HealthCheckTypeHTTP HealthCheckType = "HTTP"
)
