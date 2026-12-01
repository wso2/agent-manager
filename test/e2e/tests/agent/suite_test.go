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

// Package agent holds e2e tests for the agent lifecycle domain. It is the
// canonical builder of the shared IT helpdesk agents: internal_agent_test.go
// builds the single-env agent and promote_agent_test.go builds the
// two-env agent, both as explicit lifecycle test steps. The
// configuration, llmprovider and traces domains reuse those agents
// by name via the idempotent helpers in the testsetup package.

package agent

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
	"github.com/wso2/agent-manager/test/e2e/framework/amctl"
	"github.com/wso2/agent-manager/test/e2e/testsetup"
)

// Client is the shared API client.
var Client *framework.AMPClient

// Cfg is the shared test configuration.
var Cfg *framework.Config

// H is the amctl harness, the second channel journeys read their changes back
// through. It owns the suite's only SynchronizedBeforeSuite.
var H = amctl.RegisterSuite(amctl.WithSharedSetup(func() []byte {
	cfg := framework.LoadConfig()
	framework.WaitForAPIReady(cfg)
	client, err := framework.NewAMPClient(cfg)
	Expect(err).NotTo(HaveOccurred(), "failed to create API client")
	framework.VerifyDefaultOrg(client, cfg.DefaultOrg)
	By("Ensuring shared project exists")
	testsetup.EnsureProject(client, cfg, framework.E2ESharedProjectName,
		"E2E Shared Project", "Shared project for e2e tests")
	return nil
}, func([]byte) {
	Cfg = framework.LoadConfig()
	var err error
	Client, err = framework.NewAMPClient(Cfg)
	Expect(err).NotTo(HaveOccurred(), "failed to create API client")
}))

func TestAgent(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Agent Suite")
}
