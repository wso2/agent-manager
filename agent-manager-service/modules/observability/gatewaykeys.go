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

package observability

import (
	"log/slog"
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/gatewaykeyv1"
)

// gatewayKeys serves observability-query the public keys of the gateway keys,
// from the module that makes them.
type gatewayKeys struct {
	// lookup finds the module that makes gateway keys, when one is on.
	lookup func() (gatewaykeyv1.Keys, bool)
	log    *slog.Logger
}

// keySet is a JWK Set.
type keySet struct {
	Keys []gatewaykeyv1.JWK `json:"keys"`
}

// serve answers with every gateway key's public key, or none while no module makes them.
func (g gatewayKeys) serve(w http.ResponseWriter, r *http.Request) {
	if !fromQueryService(r) {
		writeError(w, http.StatusForbidden, "only observability-query downloads the gateway keys")
		return
	}
	set := keySet{Keys: []gatewaykeyv1.JWK{}}
	if src, ok := g.lookup(); ok {
		keys, err := src.PublicKeys(r.Context())
		if err != nil {
			g.log.Error("Failed to list the gateway keys' public keys", "error", err)
			writeError(w, http.StatusInternalServerError, "the gateway keys could not be listed")
			return
		}
		set.Keys = append(set.Keys, keys...)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, set)
}
