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

package utils

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Every archived entry extracts into its own deployment's directory.
func FuzzCreateBatchDeploymentTarGz(f *testing.F) {
	for _, s := range [][2]string{{"d-1", "proxy"}, {"d-1", "../../outside/x"}, {"..", "a"}, {"d", `a\..\b`}, {"", "a"}, {"d", "a/../../d-2/b"}} {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(t *testing.T, deploymentID, artifactID string) {
		archive, skipped, err := CreateBatchDeploymentTarGz([]BatchDeployment{
			{DeploymentID: deploymentID, Kind: "LlmProxy", ArtifactID: artifactID, Content: []byte("x")},
		})
		require.NoError(t, err)
		deployments, names := extractLikeTheGateway(t, archive)
		if len(names) == 0 {
			require.Equal(t, []string{deploymentID}, skipped)
			return
		}
		require.Len(t, names, 1)
		clean := filepath.Clean(names[0])
		if filepath.Dir(clean) != deploymentID || len(deployments) != 1 {
			t.Fatalf("entry %q for deployment %q extracts to %q", names[0], deploymentID, clean)
		}
	})
}
