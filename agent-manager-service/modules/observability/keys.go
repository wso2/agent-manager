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
	"context"
	"log/slog"
	"net/http"
)

// publicKeys answers observability-query's key fetches, which keep the keys
// file the collector checks agent keys against.
type publicKeys struct {
	keys func(context.Context) ([]byte, error)
	log  *slog.Logger
}

// serve serves POST /internal/keys: the core's JWK Set as it reads it, never
// cached. It records no audit event, so a fetch every heartbeat writes nothing.
func (p publicKeys) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !fromQueryService(r) {
		writeError(w, http.StatusForbidden, "only observability-query fetches the public keys")
		return
	}
	keys, err := p.keys(r.Context())
	if err != nil {
		p.log.ErrorContext(r.Context(), "observability: reading the core's public keys failed", "error", err)
		writeError(w, http.StatusServiceUnavailable, "the public keys are not available")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(keys)
}
