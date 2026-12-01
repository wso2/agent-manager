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

package project

import (
	"net/http"

	"github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
)

// CreateProjectParams holds parameters for creating a project.
type CreateProjectParams struct {
	OrgName string
	Request framework.ProjectDocument
}

// CreateProject creates a new project and returns the response.
func CreateProject(g Gomega, client *framework.AMPClient, params *CreateProjectParams) framework.ProjectDocument {
	basePath := "/api/v1/projects"

	resp, err := client.Post(basePath, params.Request)
	g.Expect(err).NotTo(HaveOccurred(), "create project request failed")
	defer resp.Body.Close()
	framework.ExpectStatusIn(g, resp, 202, 409)
	if resp.StatusCode == http.StatusConflict {
		ginkgo.GinkgoWriter.Printf("Project %q already exists, reusing\n", params.Request.Metadata.Name)
	}

	return framework.DecodeBody[framework.ProjectDocument](g, resp)
}
