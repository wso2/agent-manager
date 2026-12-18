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

package controller

import (
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/controller/controllertest"
)

// testNow is the tests' clock.
var testNow = time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)

// loadKeys holds the signers' public keys.
func loadKeys(t *testing.T, signers ...controllertest.Signer) *Keys {
	t.Helper()
	k, err := ParseKeys(controllertest.KeySet(t, signers...))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// fileLogin are the user tokens from file login that keys sign.
func fileLogin(keys *Keys) UserTokens {
	return UserTokens{Keys: keys, Issuers: []string{controllertest.Issuer}, Audiences: []string{controllertest.Audience}}
}

// userToken is a token of a user of org who may read traces, signed by s.
func userToken(t *testing.T, s controllertest.Signer, org string) string {
	t.Helper()
	return s.Sign(t, controllertest.User(org, testNow))
}

// verify checks a user token as a route that needs scope does, and returns its organization's ID.
func (u UserTokens) verify(raw string, now time.Time, scope string) (string, error) {
	g, err := u.grant(raw, now)
	if err != nil {
		return "", err
	}
	if !g.has(scope) {
		return "", errPermission
	}
	return g.OrgID, nil
}
