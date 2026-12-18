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

// J9: an operator disables the AI Gateway module on a running server. Its
// routes go away and the console's manifest drops it while the core keeps
// working; enabling it again brings the routes back with its data intact.
//
// Disabling a module affects every client of the server, so this suite runs
// its specs serially and alone; Ginkgo runs suite packages one at a time.

package modules

import (
	"net/http"
	"regexp"
	"slices"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
)

const module = "ai-gateway"

func configModules(g Gomega) []string {
	resp, err := Client.GetUnauthenticated("/api/v2/config")
	g.Expect(err).NotTo(HaveOccurred())
	defer resp.Body.Close()
	config := framework.ExpectStatusAndDecode[struct {
		Modules []string `json:"modules"`
	}](g, resp, http.StatusOK)
	return config.Modules
}

// listed parses `acp module list`: each module's name and whether it is on.
var listed = regexp.MustCompile(`(?m)^(\S+)\s+(on|off)\s`)

// The modules that are on are read from config.yaml once, at boot; turning one on
// or off takes a restart, which the integration tests cover. Here the running
// server is checked against its own list.
var _ = Describe("Modules", Label("modules"), func() {
	BeforeEach(func() {
		if framework.APIContainer() == "" {
			Skip("no local acp-api container to run the acp CLI in")
		}
	})

	It("serves the modules acp module list reports as on, and only those", func() {
		out, err := framework.RunACP("module", "list")
		Expect(err).NotTo(HaveOccurred(), out)
		on, off := []string{}, []string{}
		for _, m := range listed.FindAllStringSubmatch(out, -1) {
			if m[2] == "on" {
				on = append(on, m[1])
			} else {
				off = append(off, m[1])
			}
		}
		Expect(on).To(ContainElement(module), out)

		listed := configModules(Default)
		Expect(listed).To(ConsistOf(on), "GET /api/v2/config lists the modules that are on, and only those")
		for _, name := range off {
			Expect(listed).NotTo(ContainElement(name), "%s is off", name)
		}
	})

	It("serves the AI Gateway's routes", func() {
		framework.Call(Default, Client, http.MethodGet, framework.AIGW("/gateways"), nil, http.StatusOK)
	})

	It("serves the observability module's routes", func() {
		if !slices.Contains(configModules(Default), "observability") {
			Skip("the observability module is off")
		}
		framework.Call(Default, Client, http.MethodGet, "/api/v2/observability/setup", nil, http.StatusOK)
	})
})
