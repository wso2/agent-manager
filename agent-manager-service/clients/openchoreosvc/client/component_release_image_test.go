//
// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

func TestGetComponentReleaseImage(t *testing.T) {
	serveStatus := func(t *testing.T, status int, body any) *openChoreoClient {
		t.Helper()
		return newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			require.NoError(t, json.NewEncoder(w).Encode(body))
		}))
	}
	release := func(workload map[string]interface{}) gen.ComponentRelease {
		return gen.ComponentRelease{
			Metadata: gen.ObjectMeta{Name: "myagent-r2"},
			Spec:     &gen.ComponentReleaseSpec{Workload: workload},
		}
	}

	t.Run("the image the release was cut with", func(t *testing.T) {
		var path string
		c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			path = req.URL.Path
			require.NoError(t, json.NewEncoder(w).Encode(release(map[string]interface{}{
				"container": map[string]interface{}{"image": "registry/agent:v2"},
			})))
		}))

		image, err := c.GetComponentReleaseImage(context.Background(), "acme", "myagent-r2")

		require.NoError(t, err)
		assert.Equal(t, "registry/agent:v2", image)
		assert.Contains(t, path, "/componentreleases/myagent-r2")
	})
	t.Run("a missing release is not found", func(t *testing.T) {
		c := serveStatus(t, http.StatusNotFound, gen.ErrorResponse{Error: "release not found"})

		_, err := c.GetComponentReleaseImage(context.Background(), "acme", "myagent-r2")

		assert.ErrorIs(t, err, utils.ErrNotFound)
	})
	t.Run("a server error is an error", func(t *testing.T) {
		c := serveStatus(t, http.StatusInternalServerError, gen.ErrorResponse{Error: "boom"})

		_, err := c.GetComponentReleaseImage(context.Background(), "acme", "myagent-r2")

		require.Error(t, err)
		assert.NotErrorIs(t, err, utils.ErrNotFound)
	})
	t.Run("a workload without a container has no image", func(t *testing.T) {
		c := serveStatus(t, http.StatusOK, release(map[string]interface{}{"endpoints": map[string]interface{}{}}))

		image, err := c.GetComponentReleaseImage(context.Background(), "acme", "myagent-r2")

		require.NoError(t, err)
		assert.Empty(t, image)
	})
}
