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

package openbao

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/vault"
	"github.com/wso2/agent-manager/agent-manager-service/vault/kvv2"
)

func TestRegistersItsProvider(t *testing.T) {
	assert.Equal(t, "openbao", Provider)
	assert.Equal(t, kvv2.OpenBao.Provider, Provider)
	assert.Contains(t, vault.Providers(), Provider)
}

func TestConstructorsUseTheFlavor(t *testing.T) {
	_, err := StaticToken(" ")
	require.ErrorContains(t, err, kvv2.OpenBao.EnvPrefix+"_TOKEN")
	tok, err := StaticToken("token")
	require.NoError(t, err)
	_, err = AppRole(AppRoleConfig{Mount: "", RoleID: "", SecretIDFile: "/f"})
	require.ErrorContains(t, err, kvv2.OpenBao.EnvPrefix+"_APPROLE_ROLE_ID")
	_, err = New("http://10.0.0.1:8200", tok, "")
	require.ErrorContains(t, err, kvv2.OpenBao.EnvPrefix+"_ADDR must use HTTPS")
	v, err := New("http://10.0.0.1:8200", tok, "", AllowInsecureHTTP())
	require.NoError(t, err)
	assert.Equal(t, Provider, v.Provider())
	assert.Equal(t, kvv2.MaxValueBytes, MaxValueBytes)
	assert.Equal(t, kvv2.AuthAppRole, AuthAppRole)
	assert.Equal(t, kvv2.AuthToken, AuthToken)
}

// The policy shipped with the provider is what CheckWrite asks the server for.
func TestPolicyFileIsShipped(t *testing.T) {
	policy, err := os.ReadFile("policy.hcl")
	require.NoError(t, err)
	assert.Equal(t, "vault/openbao/policy.hcl", kvv2.OpenBao.PolicyFile)
	for _, want := range []string{`"secret/data/amp/*"`, `"secret/destroy/amp/*"`, `"secret/metadata/amp/*"`, `"sys/capabilities-self"`} {
		assert.Contains(t, string(policy), want)
	}
}
