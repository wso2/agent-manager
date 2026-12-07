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

package middleware

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// No kid, however crafted, may cause more JWKS downloads than the refresh
// interval allows.
func FuzzValidateWithJWKS_RefreshBudget(f *testing.F) {
	key := newRSAKey(f)
	var keys atomic.Pointer[JWKS]
	keys.Store(&JWKS{Keys: []JSONWebKey{publicJWK(testKID, key)}})
	var hits atomic.Int32
	cfg := jwksTestConfig(countingJWKSServer(f, &keys, &hits, nil))
	start := time.Now()

	for _, kid := range []string{testKID, "unknown", "not a kid", strings.Repeat("a", 300), "", "a/../b"} {
		f.Add(kid)
	}
	f.Fuzz(func(t *testing.T, kid string) {
		token := signRSATokenWithKID(t, key, kid, validJWKSClaims())
		_, err := validateWithJWKS(context.Background(), token, cfg)
		if err == nil && kid != testKID {
			t.Fatalf("token with kid %q accepted", kid)
		}
		if budget := 2 + int32(time.Since(start)/jwksMinRefreshInterval); hits.Load() > budget {
			t.Fatalf("%d JWKS downloads, budget %d", hits.Load(), budget)
		}
	})
}
