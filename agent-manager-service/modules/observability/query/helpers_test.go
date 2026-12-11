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

package query

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query/querytest"
)

// testNow is the tests' clock.
var testNow = time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)

// loadKeys writes the signers' keys file and loads it.
func loadKeys(t *testing.T, signers ...querytest.Signer) (*Keys, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "jwks.json")
	querytest.WriteKeySet(t, path, signers...)
	k, err := LoadKeys(path)
	if err != nil {
		t.Fatal(err)
	}
	return k, path
}

// fileLogin are the user tokens from file login that keys sign.
func fileLogin(keys *Keys) UserTokens {
	return UserTokens{Keys: keys, Issuers: []string{querytest.Issuer}, Audiences: []string{querytest.Audience}}
}

// userToken is a token of a user of org who may read traces, signed by s.
func userToken(t *testing.T, s querytest.Signer, org string) string {
	t.Helper()
	return s.Sign(t, querytest.User(org, testNow))
}
