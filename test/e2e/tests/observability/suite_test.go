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

// Package observabilitytests holds the observability module's journeys: an
// agent's spans read back through the API and amctl, span and gateway keys,
// and the evaluation settings.
package observabilitytests

import (
	"net/http"
	"slices"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
	"github.com/wso2/agent-manager/test/e2e/framework/amctl"
	"github.com/wso2/agent-manager/test/e2e/testsetup"
)

// Client is the shared API client.
var Client *framework.ACPClient

// Cfg is the shared test configuration.
var Cfg *framework.Config

// H is the amctl harness. It owns the suite's only SynchronizedBeforeSuite.
var H = amctl.RegisterSuite(amctl.WithSharedSetup(func() []byte {
	cfg := framework.LoadConfig()
	framework.WaitForAPIReady(cfg)
	client, err := framework.NewACPClient(cfg)
	Expect(err).NotTo(HaveOccurred(), "failed to create API client")
	framework.VerifyDefaultOrg(client, cfg.DefaultOrg)
	By("Ensuring shared project exists")
	testsetup.EnsureProject(client, cfg, framework.E2ESharedProjectName,
		"E2E Shared Project", "Shared project for e2e tests")
	return nil
}, func([]byte) {
	Cfg = framework.LoadConfig()
	var err error
	Client, err = framework.NewACPClient(Cfg)
	Expect(err).NotTo(HaveOccurred(), "failed to create API client")
}))

func TestObservability(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Observability Suite")
}

// skipWithoutObservability skips the calling container's specs on a stack without the observability module.
func skipWithoutObservability() {
	resp, err := Client.GetUnauthenticated("/api/v2/config")
	Expect(err).NotTo(HaveOccurred())
	defer resp.Body.Close()
	config := framework.ExpectStatusAndDecode[struct {
		Modules []string `json:"modules"`
	}](Default, resp, http.StatusOK)
	if !slices.Contains(config.Modules, "observability") {
		Skip("the observability module is off (list observability in config.yaml's modules, or ACP_MODULES)")
	}
}
