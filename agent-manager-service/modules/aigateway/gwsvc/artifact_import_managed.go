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
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

const (
	msgDetached         = "detached in Agent Control Plane; no longer imported"
	msgUserTwin         = "an artifact named %q was created in Agent Control Plane; rename the gateway's artifact to import it"
	msgUserTwinTemplate = "a template named %q was created in Agent Control Plane; rename the gateway's template to import it"
	msgOtherModule      = "an artifact named %q is managed by %s in Agent Control Plane"
	// msgUpstreamUndefined names a ref that upstreamDefinitions does not define.
	msgUpstreamUndefined = "upstream %q is not defined in upstreamDefinitions"
)

const (
	// importFutureSlack is how far past now a pushed revision may reach.
	importFutureSlack = 5 * time.Minute
	// maxSourceLabelRunes is the width of the core's source label.
	maxSourceLabelRunes = 255
)

// importRevision orders an item's versions: deployedAt, else updatedAt, else createdAt, in Unix microseconds, never
// past now plus five minutes. A template has no deployment, so it starts at updatedAt.
func importRevision(it ImportArtifactRequest, kind string, now time.Time) int64 {
	var at time.Time
	candidates := []time.Time{it.UpdatedAt, it.CreatedAt}
	if kind != kindLLMProviderTemplate && it.DeployedAt != nil {
		candidates = append([]time.Time{*it.DeployedAt}, candidates...)
	}
	for _, c := range candidates {
		if !c.IsZero() {
			at = c
			break
		}
	}
	if at.IsZero() {
		return 0
	}
	return clampImportTime(at, now).UnixMicro()
}

// clampImportTime caps a gateway-sent time at now plus the allowed slack.
func clampImportTime(at, now time.Time) time.Time {
	if limit := now.Add(importFutureSlack); at.After(limit) {
		return limit
	}
	return at
}

// importSourceLabel is the gateway's name cut to the width of the core's source label.
func importSourceLabel(gatewayName string) string {
	if utf8.RuneCountInString(gatewayName) <= maxSourceLabelRunes {
		return gatewayName
	}
	return string([]rune(gatewayName)[:maxSourceLabelRunes])
}

// clashVerdict says why the core refused a handle.
type clashVerdict int

const (
	clashBuiltin clashVerdict = iota
	clashDetached
	clashUserTwin
	clashOtherModule
)

// classifyClash decides what a refused Apply means. A user's row is detached when the module's claim names it, or
// when the claim says it was detached; any other user's row is a twin the gateway must rename away from.
func (s *ArtifactImportService) classifyClash(
	ctx context.Context, tx *gorm.DB, ouID, coreKind, handle string, c *modkit.ClashError,
) (clashVerdict, error) {
	switch {
	case c.Owner == "builtin":
		return clashBuiltin, nil
	case strings.HasPrefix(c.Owner, "module:"):
		return clashOtherModule, nil
	}
	claim, err := s.imports.Claim(ctx, tx, ouID, coreKind, handle)
	if err != nil {
		return clashUserTwin, fmt.Errorf("failed to read the claim on %s %q: %w", coreKind, handle, err)
	}
	if claim != nil && (claim.CoreID == c.ID || claim.Detached) {
		return clashDetached, nil
	}
	return clashUserTwin, nil
}

// applyError is the error of a core Apply the module did not handle. A row the core refused as invalid becomes an
// item error with the core's reason, as the REST API reports it, so the gateway can fix the artifact.
func applyError(what, handle string, err error) error {
	if ve := httpx.IsValidationError(err); ve != nil {
		if ve.Reason == "" {
			return newItemError("%s", ve.Message)
		}
		return newItemError("%s: %s", ve.Message, ve.Reason)
	}
	return fmt.Errorf("failed to apply %s %q: %w", what, handle, err)
}

// clashError is the item error the gateway gets for a verdict. A built-in row is reported as a user's twin, since
// the gateway must rename either.
func clashError(v clashVerdict, coreKind, handle, owner string) error {
	switch v {
	case clashDetached:
		return newItemError(msgDetached)
	case clashOtherModule:
		return newItemError(msgOtherModule, handle, strings.TrimPrefix(owner, "module:"))
	default:
		if coreKind == gwmodels.CoreKindTemplate {
			return newItemError(msgUserTwinTemplate, handle)
		}
		return newItemError(msgUserTwin, handle)
	}
}

// dropDetachedImport records that a core row was detached: the claim keeps answering "detached", and the import
// placements and marks of the row go. It writes only through tx, since a unit has no savepoints.
func dropDetachedImport(
	ctx context.Context, tx *gorm.DB, imports gwrepo.GatewayImportRepository,
	deployments gwrepo.DeploymentRepository, ouID, coreKind, coreID string,
) error {
	marks, err := imports.MarksOfCore(ctx, tx, ouID, coreKind, coreID)
	if err != nil {
		return fmt.Errorf("failed to list the marks of %s %s: %w", coreKind, coreID, err)
	}
	if len(marks) > 0 {
		ids := make([]uuid.UUID, 0, len(marks))
		for _, m := range marks {
			ids = append(ids, m.ArtifactUUID)
		}
		if err := deployments.DropImportPlacements(ctx, tx, ouID, ids); err != nil {
			return err
		}
	}
	if err := imports.DetachCore(ctx, tx, ouID, coreKind, coreID); err != nil {
		return fmt.Errorf("failed to detach the import of %s %s: %w", coreKind, coreID, err)
	}
	return nil
}

// refusedClash handles a handle the core would not give the module. It returns nil after a detach, so that
// clean-up commits and the item's error is reported once the unit is done.
func (s *ArtifactImportService) refusedClash(
	ctx context.Context, u modkit.ManagedTx, in importInput, coreKind string, clash *modkit.ClashError, itemErr *error,
) error {
	tx := u.Tx()
	verdict, err := s.classifyClash(ctx, tx, in.OUID, coreKind, in.Handle, clash)
	if err != nil {
		return err
	}
	if verdict == clashDetached {
		if err := dropDetachedImport(ctx, tx, s.imports, s.deployments, in.OUID, coreKind, clash.ID); err != nil {
			return err
		}
	}
	*itemErr = clashError(verdict, coreKind, in.Handle, clash.Owner)
	return nil
}
