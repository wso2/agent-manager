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
	"log/slog"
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
	k, err := LoadKeys(path, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return k, path
}

// readToken is a valid read token's claims for org's agent in project.
func readToken(org, project, agent string) querytest.Claims {
	return querytest.Read(org, project, agent, testNow)
}
