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
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// Only the binding's own overrides are returned, not the Workload values the binding inherits,
// and only the requested environment's.
func TestGetReleaseBindingEnvVars_ReturnsOnlyTheBindingsOwnEntries(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/v1/namespaces/default/releasebindings", r.URL.Path)
		require.Equal(t, "agent", r.URL.Query().Get("component"))
		_, err := w.Write([]byte(`{"items":[` +
			`{"metadata":{"name":"agent-dev"},"spec":{"owner":{"projectName":"proj","componentName":"agent"},"environment":"dev",` +
			`"workloadOverrides":{"container":{"env":[{"key":"DEV_ONLY","value":"dev"}]}}}},` +
			`{"metadata":{"name":"agent-stage"},"spec":{"owner":{"projectName":"proj","componentName":"agent"},"environment":"stage",` +
			`"workloadOverrides":{"container":{"env":[{"key":"URL","value":"https://stage/proxy"},` +
			`{"key":"KEY","valueFrom":{"secretKeyRef":{"name":"stage-secret","key":"api-key"}}}]}}}}` +
			`],"pagination":{}}`))
		require.NoError(t, err)
	}))

	vars, err := c.GetReleaseBindingEnvVars(context.Background(), "org", "agent", "stage")
	require.NoError(t, err)
	require.Equal(t, []EnvVar{
		{Key: "URL", Value: "https://stage/proxy"},
		{Key: "KEY", ValueFrom: &EnvVarValueFrom{SecretKeyRef: &SecretKeyRef{Name: "stage-secret", Key: "api-key"}}},
	}, vars)

	vars, err = c.GetReleaseBindingEnvVars(context.Background(), "org", "agent", "prod")
	require.NoError(t, err)
	require.Empty(t, vars, "no binding in the environment: nothing of its own")
}
