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

package app

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/config"
)

// ThunderID's admin features run only when idp sign-in goes through a ThunderID.
func TestIdentityProviderConnected(t *testing.T) {
	for _, tc := range []struct {
		authMode, provider string
		want               bool
	}{
		{config.AuthModeFile, config.IdentityProviderThunderID, false},
		{config.AuthModeIDP, config.IdentityProviderOIDC, false},
		{config.AuthModeIDP, config.IdentityProviderThunderID, true},
	} {
		cfg := &config.Config{AuthMode: tc.authMode, IdentityProvider: config.IdentityProviderConfig{Provider: tc.provider}}
		assert.Equal(t, tc.want, identityProviderConnected(cfg), "%s with %s", tc.authMode, tc.provider)
	}
}
