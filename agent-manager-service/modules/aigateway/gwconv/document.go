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

package gwconv

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// GroupVersion is the document schema version.
const GroupVersion = "ai-control-plane.choreolabs.com/v1"

// resourceStatus renders one entry per gateway, replacing v1's single status string plus flat ID
// list, which could not say which gateway had failed. nil means "not reported" and leaves status
// absent; an empty array means "reported, placed nowhere".
//
// It also carries who created the resource and when it last changed, which are server-written facts and so live in
// status, not in metadata.
func resourceStatus(placement []gwmodels.DeploymentSummary, createdBy string, updated time.Time) *apiv1.ResourceStatus {
	status := &apiv1.ResourceStatus{}
	status.CreatedBy, status.UpdateTimestamp = auditFields(createdBy, updated)
	if placement == nil {
		if status.CreatedBy == nil && status.UpdateTimestamp == nil {
			return nil
		}
		return status
	}
	gateways := make([]apiv1.DeploymentSummary, 0, len(placement))
	for _, p := range placement {
		id, name, status := p.GatewayID.String(), p.GatewayName, string(p.Status)
		entry := apiv1.DeploymentSummary{GatewayId: id, GatewayName: name, Status: status}
		if p.DeployedAt != nil {
			entry.DeployedAt = p.DeployedAt
		}
		if p.VHost != "" {
			vhost := p.VHost
			entry.Vhost = &vhost
		}
		gateways = append(gateways, entry)
	}
	status.Gateways = gateways
	return status
}

// auditFields returns who created a resource and when it last changed, each nil when unknown.
func auditFields(createdBy string, updated time.Time) (*string, *time.Time) {
	var by *string
	if createdBy != "" {
		by = &createdBy
	}
	var at *time.Time
	if !updated.IsZero() {
		at = &updated
	}
	return by, at
}

// PlacementWarnings names each gateway a placement change could not reach, for status.warnings.
func PlacementWarnings(deployed, undeployed []gwmodels.GatewayDeploymentResult) []string {
	var warnings []string
	for _, r := range deployed {
		if !r.Success {
			warnings = append(warnings, fmt.Sprintf("could not deploy to gateway %s: %s", r.GatewayID, r.Error))
		}
	}
	for _, r := range undeployed {
		if !r.Success {
			warnings = append(warnings, fmt.Sprintf("could not undeploy from gateway %s: %s", r.GatewayID, r.Error))
		}
	}
	return warnings
}

// AllFailed reports whether a placement attempted at least one deploy and none of them took.
func AllFailed(deployed []gwmodels.GatewayDeploymentResult) bool {
	for _, r := range deployed {
		if r.Success {
			return false
		}
	}
	return len(deployed) > 0
}

// WithWarnings returns status carrying warnings, creating it when the resource reported no placement.
func WithWarnings(status *apiv1.ResourceStatus, warnings []string) *apiv1.ResourceStatus {
	if len(warnings) == 0 {
		return status
	}
	if status == nil {
		status = &apiv1.ResourceStatus{}
	}
	status.Warnings = warnings
	return status
}

// managedDisplayName is how the module names itself in status.managed.
const managedDisplayName = "AI Gateway"

// importEditable is what Agent Control Plane may still change on an imported proxy.
var importEditable = []string{"description"}

// withManaged is status with status.managed set from the mark of an artifact a gateway created, or status as it is
// when mark is nil. A managed artifact always has a status.
func withManaged(status *apiv1.ResourceStatus, mark *gwmodels.ImportedArtifact, editable []string) *apiv1.ResourceStatus {
	if mark == nil {
		return status
	}
	if status == nil {
		status = &apiv1.ResourceStatus{}
	}
	status.Managed = &apiv1.ManagedStatus{
		Manager: gwperm.Module, ManagerDisplayName: managedDisplayName, ManagerActive: true,
		SourceLabel: mark.SourceLabel, EditableFields: slices.Clone(editable),
	}
	return status
}

// ErrDocument is the sentinel for a document the server will not accept; the handler maps it to
// 400. Nothing validates a body against the OpenAPI schema at runtime, so the message names the
// field itself.
var ErrDocument = errors.New("invalid document")

// ErrMalformedBody is a body that is not JSON at all. It is separate from ErrDocument because
// there is no field to name: the handler answers it with v1's "Invalid request body".
var ErrMalformedBody = errors.New("invalid request body")

// rawSpecOf pulls the spec object out of the posted document, undecoded. The struct decode matches keys without
// regard to case and merges repeats, so a document that names spec twice (or as "Spec") would validate one object and
// convert another; it is refused instead.
func rawSpecOf(body []byte) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	if token, err := decoder.Token(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDocument, err)
	} else if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return nil, fmt.Errorf("%w: the document must be an object", ErrDocument)
	}
	var spec json.RawMessage
	found := 0
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrDocument, err)
		}
		key, _ := token.(string)
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrDocument, err)
		}
		if strings.EqualFold(key, "spec") {
			found++
			spec = value
		}
	}
	if found > 1 {
		return nil, fmt.Errorf("%w: spec must appear once", ErrDocument)
	}
	if len(spec) == 0 {
		return nil, fmt.Errorf("%w: spec is required", ErrDocument)
	}
	return spec, nil
}

// declares reports whether the JSON object carries the key at all, sent null included.
func declares(raw []byte, key string) bool {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		return false
	}
	// The decoder matches keys without regard to case, so this must too: a key it fills must count as declared.
	for k := range keys {
		if strings.EqualFold(k, key) {
			return true
		}
	}
	return false
}
