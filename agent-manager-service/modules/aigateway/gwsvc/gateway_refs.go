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

package gwsvc

import (
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// lookupGatewayHandle returns the organization's gateway with this handle (its name). A document names a gateway by
// its handle only, as api-platform does: a UUID is refused so a document never depends on IDs that differ from one
// installation to the next. Every refusal wraps httpx.ErrInvalidInput, which the callers answer with 400.
//
// where prefixes each refusal with the part of the document at fault, such as `endpoint "primary": `.
func lookupGatewayHandle(repo gwrepo.GatewayRepository, ouID, raw, where string) (*gwmodels.Gateway, error) {
	handle := strings.TrimSpace(raw)
	if handle == "" {
		return nil, fmt.Errorf("%w: %sa gateway handle is empty", httpx.ErrInvalidInput, where)
	}
	// A gateway name is never UUID-shaped (RegisterGateway refuses one), so a UUID here names no gateway.
	if _, err := uuid.Parse(handle); err == nil {
		return nil, fmt.Errorf("%w: %sgateway %q: name the gateway by its handle (metadata.name), not its UUID",
			httpx.ErrInvalidInput, where, handle)
	}
	gateway, err := normalizeGatewayLookup(repo.GetByNameAndOrgID(handle, ouID))
	if errors.Is(err, gwerr.ErrGatewayNotFound) {
		return nil, fmt.Errorf("%w: %sgateway %q not found", httpx.ErrInvalidInput, where, handle)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read gateway %q: %w", handle, err)
	}
	return gateway, nil
}

// ResolveGatewayHandles turns the gateway handles of a spec.gateways list into the gateways' UUIDs, in order, so the
// placement code keeps working on UUIDs. Everything is checked before anything is written: an empty or unknown
// handle, a UUID, and a gateway listed twice are each refused with httpx.ErrInvalidInput.
//
// nil stays nil and an empty list stays empty: on a PUT the first leaves the placement alone and the second
// undeploys everywhere.
func ResolveGatewayHandles(repo gwrepo.GatewayRepository, ouID string, handles []string) ([]string, error) {
	if handles == nil {
		return nil, nil
	}
	resolved := make([]string, 0, len(handles))
	seen := make(map[uuid.UUID]bool, len(handles))
	for _, raw := range handles {
		gateway, err := lookupGatewayHandle(repo, ouID, raw, "")
		if err != nil {
			return nil, err
		}
		if seen[gateway.UUID] {
			return nil, fmt.Errorf("%w: gateway %q is listed more than once", httpx.ErrInvalidInput, gateway.Name)
		}
		seen[gateway.UUID] = true
		resolved = append(resolved, gateway.UUID.String())
	}
	return resolved, nil
}

// ResolveGatewayHandles resolves a Model's or model endpoint's spec.gateways; see the package function.
func (s *ModelDeploymentService) ResolveGatewayHandles(ouID string, handles []string) ([]string, error) {
	return ResolveGatewayHandles(s.gatewayRepo, ouID, handles)
}

// ResolveGatewayHandles resolves a provider's or proxy's spec.gateways; see the package function.
func (s *LLMProviderService) ResolveGatewayHandles(ouID string, handles []string) ([]string, error) {
	return ResolveGatewayHandles(s.gatewayRepo, ouID, handles)
}
