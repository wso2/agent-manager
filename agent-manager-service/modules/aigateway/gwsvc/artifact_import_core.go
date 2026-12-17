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
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// coreImport is what the Model and model endpoint importers share: the pushed item is a core row the module
// manages, mirrored by a module artifact, claimed by handle and placed on each gateway that pushed it.
type coreImport struct {
	svc *ArtifactImportService
	// coreKind is the mark's and claim's kind (gwmodels.CoreKind…); managedKind the managed kind with its version.
	coreKind, managedKind string
	// artifactKind is the module artifact's kind; noun names the kind in errors.
	artifactKind, noun string
}

// asItemError keeps an item error as it is, and turns a wrapped one into an item error carrying the wrapping text,
// so the gateway reads which field failed. Any other error is returned unchanged, to be logged.
func asItemError(err error) error {
	var ie *itemError
	if errors.As(err, &ie) {
		return newItemError("%s", err.Error())
	}
	return err
}

// unchanged is true when the module's row and this gateway's placement already hold this revision and status, with
// the core row's id, which the item reports.
func (c coreImport) unchanged(_ context.Context, in importInput) (string, bool) {
	row, ok := in.Snapshot.Managed[coreKindName(c.managedKind)][in.Handle]
	if !ok || row.Revision != in.Revision {
		return "", false
	}
	id, err := uuid.Parse(row.ID)
	if err != nil {
		return "", false
	}
	placed, ok := in.Snapshot.Placed[id]
	if !ok || placed.Revision != in.Revision || placed.Status != in.Status {
		return "", false
	}
	return row.ID, true
}

func (c coreImport) placement(in importInput, artifactID uuid.UUID) gwmodels.Placement {
	return gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: in.OUID, ArtifactUUID: artifactID, Kind: c.artifactKind, Handle: in.Handle},
		GatewayUUID: in.Gateway.UUID,
	}
}

// run applies the item in one managed unit: the core row by applyFn, then, unless the push is stale, the module's
// own rows by save, the mark and claim, and this gateway's placement holding content. The core refusing the item,
// for a clash or a field it rejects, is the item's error.
func (c coreImport) run(
	ctx context.Context, in importInput, content []byte,
	applyFn func(u modkit.ManagedTx) (modkit.ApplyResult, error),
	save func(ctx context.Context, tx *gorm.DB, id uuid.UUID) error,
) importOutcome {
	var id string
	var itemErr error
	err := c.svc.managed.Do(ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		// The core reruns the function on a retry, so nothing carries over from an earlier run.
		id, itemErr = "", nil
		// A push made before this gateway removed the item is stale: it changes nothing, the core row included.
		removedID, err := c.removedSince(ctx, u.Tx(), in)
		if err != nil || removedID != "" {
			id = removedID
			return err
		}
		res, err := applyFn(u)
		var clash *modkit.ClashError
		if errors.As(err, &clash) {
			return c.refused(ctx, u, in, clash, &itemErr)
		}
		if ve := httpx.IsValidationError(err); ve != nil {
			// The core undid the apply; the reason names the field, never a credential.
			itemErr = newItemError("%s", ve.Error())
			return nil
		}
		if err != nil {
			return fmt.Errorf("failed to apply %s %q: %w", c.noun, in.Handle, err)
		}
		id = res.ID
		return c.record(ctx, u.Tx(), in, res, content, save)
	})
	if errors.Is(err, gwrepo.ErrImportRemoved) {
		// The gateway removed the item while this older push ran, so the unit rolled back: it changed nothing.
		return importOutcome{ID: id}
	}
	if err != nil {
		return importOutcome{Err: err}
	}
	return importOutcome{ID: id, Err: itemErr}
}

// removedSince is the row's id when this gateway removed its import after the pushed revision, and "" otherwise.
func (c coreImport) removedSince(ctx context.Context, tx *gorm.DB, in importInput) (string, error) {
	claim, err := c.svc.imports.Claim(ctx, tx, in.OUID, c.coreKind, in.Handle)
	if err != nil {
		return "", fmt.Errorf("failed to read the claim on %s %q: %w", c.noun, in.Handle, err)
	}
	if claim == nil || claim.Detached {
		return "", nil
	}
	artifactID, err := uuid.Parse(claim.CoreID)
	if err != nil {
		return "", fmt.Errorf("the claim on %s %q names an id that is not a UUID: %w", c.noun, in.Handle, err)
	}
	removed, err := c.svc.deployments.ImportRemovedAfter(ctx, tx, c.placement(in, artifactID), in.Revision)
	if err != nil {
		return "", fmt.Errorf("failed to read the placement of %s %q: %w", c.noun, in.Handle, err)
	}
	if !removed {
		return "", nil
	}
	return claim.CoreID, nil
}

// record writes what the module keeps of an applied row. Its own rows follow the winning revision, so a stale push
// from a second gateway leaves them alone; its placement records that gateway's copy either way.
func (c coreImport) record(
	ctx context.Context, tx *gorm.DB, in importInput, res modkit.ApplyResult, content []byte,
	save func(ctx context.Context, tx *gorm.DB, id uuid.UUID) error,
) error {
	s := c.svc
	artifactID, err := uuid.Parse(res.ID)
	if err != nil {
		return fmt.Errorf("the core gave %s %q an id that is not a UUID: %w", c.noun, in.Handle, err)
	}
	mark, err := s.imports.Mark(ctx, tx, in.OUID, artifactID)
	if err != nil {
		return fmt.Errorf("failed to read the mark of %s %q: %w", c.noun, in.Handle, err)
	}
	// A mark means the artifact and the module's rows exist, so a stale push leaves them alone.
	if res.Outcome != modkit.OutcomeStale || mark == nil {
		if err := save(ctx, tx, artifactID); err != nil {
			return fmt.Errorf("failed to store the gateway config of %s %q: %w", c.noun, in.Handle, err)
		}
		kind := c.coreKind
		if err := s.imports.MarkImported(ctx, tx, gwmodels.ImportedArtifact{
			ArtifactUUID: artifactID, OUID: in.OUID, CoreKind: &kind, CoreID: &res.ID, SourceLabel: in.SourceLabel,
		}); err != nil {
			return fmt.Errorf("failed to mark %s %q imported: %w", c.noun, in.Handle, err)
		}
	}
	if err := s.imports.PutClaim(ctx, tx, gwmodels.ImportClaim{
		OUID: in.OUID, Kind: c.coreKind, Handle: in.Handle, CoreID: res.ID,
	}); err != nil {
		return fmt.Errorf("failed to claim %s %q: %w", c.noun, in.Handle, err)
	}
	_, err = s.deployments.RecordImported(ctx, tx, c.placement(in, artifactID), &gwmodels.Deployment{Content: content},
		in.Status, in.Revision)
	if err != nil {
		return fmt.Errorf("failed to record the placement of %s %q: %w", c.noun, in.Handle, err)
	}
	return nil
}

// refused handles a handle the core would not give the module. It returns nil after a detach, so that clean-up
// commits and the item's error is reported once the unit is done.
func (c coreImport) refused(
	ctx context.Context, u modkit.ManagedTx, in importInput, clash *modkit.ClashError, itemErr *error,
) error {
	s := c.svc
	tx := u.Tx()
	verdict, err := s.classifyClash(ctx, tx, in.OUID, c.coreKind, in.Handle, clash)
	if err != nil {
		return err
	}
	if verdict == clashDetached {
		if err := dropDetachedImport(ctx, tx, s.imports, s.deployments, in.OUID, c.coreKind, clash.ID); err != nil {
			return err
		}
	}
	*itemErr = clashError(verdict, c.coreKind, in.Handle, clash.Owner)
	return nil
}

// remove records that this gateway no longer runs the item. The core row and the module's rows stay.
func (c coreImport) remove(ctx context.Context, in importInput) importOutcome {
	s := c.svc
	claim, err := s.imports.Claim(ctx, nil, in.OUID, c.coreKind, in.Handle)
	if err != nil {
		return importOutcome{Err: fmt.Errorf("failed to read the claim on %s %q: %w", c.noun, in.Handle, err)}
	}
	if claim == nil || claim.Detached {
		return importOutcome{}
	}
	artifactID, err := uuid.Parse(claim.CoreID)
	if err != nil {
		return importOutcome{Err: fmt.Errorf("the claim on %s %q names an id that is not a UUID: %w", c.noun, in.Handle, err)}
	}
	now := time.Now()
	at := in.UpdatedAt
	if at.IsZero() {
		at = now
	}
	at = clampImportTime(at, now)
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_, err := s.deployments.RecordImportRemoved(ctx, tx, c.placement(in, artifactID), at)
		return err
	})
	if err != nil {
		return importOutcome{Err: fmt.Errorf("failed to record the removal of %s %q: %w", c.noun, in.Handle, err)}
	}
	return importOutcome{ID: claim.CoreID}
}

// providerID resolves a provider handle the gateway names to the core provider's id; an unknown one fails the item.
func (c coreImport) providerID(ctx context.Context, ouID string) func(string) (string, error) {
	return func(handle string) (string, error) {
		if handle == "" {
			return "", newItemError("names no provider")
		}
		p, err := c.svc.providers.GetByHandle(ctx, handle, ouID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", newItemError("LLM provider %q does not exist in Agent Control Plane", handle)
		}
		if err != nil {
			return "", fmt.Errorf("failed to read LLM provider %q: %w", handle, err)
		}
		return p.UUID.String(), nil
	}
}
