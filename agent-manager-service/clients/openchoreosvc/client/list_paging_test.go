// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package client

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/gen"
)

// OpenChoreo pages its lists, 20 items per page unless asked for more. Reading only the first
// page silently dropped every project, environment or pipeline past the 20th. Each list asks
// for 100 per page and follows the cursor to the end.

// twoPages answers the first request with first and a cursor, and the request carrying that
// cursor with second and no cursor. It checks every request asks for 100 items per page.
func twoPages(t *testing.T, first, second func() any) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "100", r.URL.Query().Get("limit"), "each page asks for 100 items")
		body := first()
		if r.URL.Query().Get("cursor") == "page-2" {
			body = second()
		}
		require.NoError(t, json.NewEncoder(w).Encode(body))
	})
}

func nextPage(cursor string) gen.Pagination {
	return gen.Pagination{NextCursor: &cursor}
}

func TestListProjects_ReadsEveryPage(t *testing.T) {
	c := newTestClient(t, twoPages(t,
		func() any {
			return gen.ProjectList{Items: []gen.Project{{Metadata: liveMeta("alpha")}}, Pagination: nextPage("page-2")}
		},
		func() any { return gen.ProjectList{Items: []gen.Project{{Metadata: liveMeta("zulu")}}} },
	))

	projects, err := c.ListProjects(context.Background(), "ou-acme")

	require.NoError(t, err)
	require.Len(t, projects, 2, "the project on the second page is not dropped")
	assert.Equal(t, "alpha", projects[0].Name)
	assert.Equal(t, "zulu", projects[1].Name)
}

func TestListEnvironments_ReadsEveryPage(t *testing.T) {
	c := newTestClient(t, twoPages(t,
		func() any {
			return gen.EnvironmentList{Items: []gen.Environment{{Metadata: liveMeta("development")}}, Pagination: nextPage("page-2")}
		},
		func() any { return gen.EnvironmentList{Items: []gen.Environment{{Metadata: liveMeta("production")}}} },
	))

	envs, err := c.ListEnvironments(context.Background(), "ou-acme")

	require.NoError(t, err)
	require.Len(t, envs, 2, "the environment on the second page is not dropped")
	assert.Equal(t, "development", envs[0].Name)
	assert.Equal(t, "production", envs[1].Name)
}

func TestListDeploymentPipelines_ReadsEveryPage(t *testing.T) {
	c := newTestClient(t, twoPages(t,
		func() any {
			return gen.DeploymentPipelineList{Items: []gen.DeploymentPipeline{{Metadata: liveMeta("default")}}, Pagination: nextPage("page-2")}
		},
		func() any {
			return gen.DeploymentPipelineList{Items: []gen.DeploymentPipeline{{Metadata: liveMeta("regulated")}}}
		},
	))

	pipelines, err := c.ListDeploymentPipelines(context.Background(), "ou-acme")

	require.NoError(t, err)
	require.Len(t, pipelines, 2, "the pipeline on the second page is not dropped")
	assert.Equal(t, "default", pipelines[0].Name)
	assert.Equal(t, "regulated", pipelines[1].Name)
}

// A server that keeps returning a cursor already followed would loop forever; the list fails
// instead of returning duplicates.
func TestListProjects_RepeatedCursorFails(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		require.NoError(t, json.NewEncoder(w).Encode(gen.ProjectList{
			Items: []gen.Project{{Metadata: liveMeta("alpha")}}, Pagination: nextPage("same"),
		}))
	}))

	_, err := c.ListProjects(context.Background(), "ou-acme")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "repeated")
}
