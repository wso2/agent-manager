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

package gwctl

import (
	"errors"
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// writeArtifactGuardError writes the 403 or 409 for a gateway-created
// artifact's guard errors, and for a create that takes the reserved name,
// and reports whether it wrote anything.
func writeArtifactGuardError(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, gwerr.ErrArtifactReadOnly):
		httpx.WriteErrorResponseWithReason(w, http.StatusForbidden,
			"Artifact is read-only", err.Error(), gwerr.ErrCodeArtifactReadOnly)
	case errors.Is(err, gwerr.ErrHandleReserved):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"Name is reserved", err.Error(), gwerr.ErrCodeHandleReserved)
	case errors.Is(err, gwerr.ErrArtifactDeployed):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"Artifact is deployed", err.Error(), gwerr.ErrCodeArtifactDeployed)
	default:
		return false
	}
	return true
}
