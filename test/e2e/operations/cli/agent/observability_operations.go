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

package cliagent

import (
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework/amctl"
)

// Traces is the data shape of `amctl agent traces --json`.
type Traces struct {
	Traces     []TraceOverview `json:"traces"`
	TotalCount int             `json:"totalCount"`
}

// TraceOverview is one trace in Traces.
type TraceOverview struct {
	TraceID      string `json:"traceId"`
	RootSpanName string `json:"rootSpanName"`
}

// AgentTraces runs `amctl agent traces <name>`.
func AgentTraces(g Gomega, h *amctl.Harness, org, project, name string) Traces {
	return amctl.DecodeData[Traces](g, h.Run("agent", "traces", name, "--org", org, "--project", project, "--json"))
}
