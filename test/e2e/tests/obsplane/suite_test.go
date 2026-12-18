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

// Package obsplane checks connecting an observability plane of the
// organization's own. It is its own suite so it never runs beside the
// observability suite, which reads traces from the shared plane.
package obsplane

import (
	"net/http"
	"slices"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
)

// Client is the full-privilege API client.
var Client *framework.ACPClient

// Cfg is the shared test configuration.
var Cfg *framework.Config

func TestObservabilityPlane(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Observability Plane Suite")
}

var _ = BeforeSuite(func() {
	Cfg = framework.LoadConfig()
	framework.WaitForAPIReady(Cfg)
	var err error
	Client, err = framework.NewACPClient(Cfg)
	Expect(err).NotTo(HaveOccurred(), "failed to create API client")
})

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
