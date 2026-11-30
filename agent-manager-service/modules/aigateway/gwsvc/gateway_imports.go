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

package gwsvc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// GatewayImports reads the records of the artifacts and templates gateways created. The gateway owns the runtime of
// each one, so AMP's own writes refuse to change it. A nil GatewayImports treats everything as AMP's own.
type GatewayImports struct {
	db          *gorm.DB
	imports     gwrepo.GatewayImportRepository
	gateways    gwrepo.GatewayRepository
	deployments gwrepo.DeploymentRepository
}

// NewGatewayImports creates the reader of gateway import records.
func NewGatewayImports(
	db *gorm.DB, imports gwrepo.GatewayImportRepository, gateways gwrepo.GatewayRepository,
	deployments gwrepo.DeploymentRepository,
) *GatewayImports {
	return &GatewayImports{db: db, imports: imports, gateways: gateways, deployments: deployments}
}

// errStillDeployed stops Forget's transaction when the gateway still runs the import.
var errStillDeployed = errors.New("the gateway still runs the import")

// Imported reports whether a gateway created id, an artifact or template, or the artifact deploying one.
func (g *GatewayImports) Imported(ctx context.Context, ouID string, id uuid.UUID) (bool, error) {
	if g == nil {
		return false, nil
	}
	rec, err := g.imports.GetByArtifact(ctx, ouID, id)
	if err != nil {
		return false, fmt.Errorf("failed to read the gateway import of %s: %w", id, err)
	}
	return rec != nil, nil
}

// RefuseIfImported returns gwerr.ErrManagedByGateway, naming the gateway, when a gateway created id. A gateway that
// no longer exists is named by its id.
func (g *GatewayImports) RefuseIfImported(ctx context.Context, ouID string, id uuid.UUID) error {
	if g == nil {
		return nil
	}
	rec, err := g.imports.GetByArtifact(ctx, ouID, id)
	if err != nil {
		return fmt.Errorf("failed to read the gateway import of %s: %w", id, err)
	}
	if rec == nil {
		return nil
	}
	return g.refusal(ctx, ouID, id, rec)
}

// refusal is gwerr.ErrManagedByGateway naming the gateway rec names, by its id when it no longer exists.
func (g *GatewayImports) refusal(ctx context.Context, ouID string, id uuid.UUID, rec *gwmodels.GatewayImport) error {
	if rec == nil {
		return gwerr.ErrManagedByGateway
	}
	name, found, err := g.gatewayName(ouID, rec.GatewayID)
	if err != nil {
		// The refusal stands either way; only the gateway's name is missing.
		logger.GetLogger(ctx).Warn("Failed to read the gateway that created an artifact", "ouID", ouID,
			"artifactID", id, "gatewayID", rec.GatewayID, "error", err)
	}
	if !found {
		name = rec.GatewayID.String()
	}
	return fmt.Errorf("%w (gateway %s)", gwerr.ErrManagedByGateway, name)
}

// RefuseWhileRunning refuses with gwerr.ErrManagedByGateway while the gateway runs the import of id, as Forget
// does, so a delete that checks more first still names the gateway. Forget checks again in its transaction.
func (g *GatewayImports) RefuseWhileRunning(ctx context.Context, ouID string, id uuid.UUID, artifacts []uuid.UUID) error {
	if g == nil {
		return nil
	}
	rec, err := g.imports.GetByArtifact(ctx, ouID, id)
	if err != nil {
		return fmt.Errorf("failed to read the gateway import of %s: %w", id, err)
	}
	running, err := g.running(ctx, g.db.WithContext(ctx), false, ouID, id, rec, artifacts)
	if err != nil || !running {
		return err
	}
	return g.refusal(ctx, ouID, id, rec)
}

// Forget deletes, in one transaction and sending nothing, what AMP keeps of an import the gateway no longer runs:
// remove deletes its rows and secrets, then the record goes. While the gateway runs it, it refuses as RefuseWhileRunning.
func (g *GatewayImports) Forget(
	ctx context.Context, ouID string, id uuid.UUID, artifacts []uuid.UUID, remove func(tx *gorm.DB) error,
) error {
	var rec *gwmodels.GatewayImport
	err := g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		if rec, err = g.imports.WithTx(tx).GetByArtifact(ctx, ouID, id); err != nil {
			return err
		}
		// Locked, so a push recording a deployment waits for the forget, or the forget sees its row.
		running, err := g.running(ctx, tx, true, ouID, id, rec, artifacts)
		if err != nil {
			return err
		}
		if running {
			return errStillDeployed
		}
		if err := remove(tx); err != nil {
			return err
		}
		if rec == nil {
			return nil
		}
		return g.imports.WithTx(tx).Delete(ctx, ouID, rec.TargetID)
	})
	if errors.Is(err, errStillDeployed) {
		return g.refusal(ctx, ouID, id, rec)
	}
	return err
}

// running reports whether a status row of id, rec's deployed artifact or artifacts is DEPLOYED, now or desired,
// reading through db and, with lock, locking the rows first.
func (g *GatewayImports) running(
	ctx context.Context, db *gorm.DB, lock bool, ouID string, id uuid.UUID, rec *gwmodels.GatewayImport,
	artifacts []uuid.UUID,
) (bool, error) {
	ids := append([]uuid.UUID{id}, artifacts...)
	if rec != nil && rec.DeployedArtifactID != nil {
		ids = append(ids, *rec.DeployedArtifactID)
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	ids = slices.Compact(ids)
	deployments := g.deployments.WithTx(db)
	if lock {
		if err := deployments.LockStatusRows(ctx, db, ouID, ids); err != nil {
			return false, err
		}
	}
	rows, err := deployments.StatusRecordsFor(ctx, ouID, ids)
	if err != nil {
		return false, err
	}
	for _, row := range rows {
		if row.Status == gwmodels.DeploymentStatusDeployed || row.StatusDesired == gwmodels.DeploymentStatusDeployed {
			return true, nil
		}
	}
	return false, nil
}

// Origins is where each of ids was created: by the control plane when no record names it, else by the gateway the
// record names, whose name is empty when the gateway no longer exists.
func (g *GatewayImports) Origins(ctx context.Context, ouID string, ids []uuid.UUID) (map[uuid.UUID]gwmodels.ImportOrigin, error) {
	out := make(map[uuid.UUID]gwmodels.ImportOrigin, len(ids))
	for _, id := range ids {
		out[id] = gwmodels.ImportOrigin{Origin: gwmodels.OriginControlPlane}
	}
	if g == nil || len(ids) == 0 {
		return out, nil
	}
	recs, err := g.imports.ListByArtifacts(ctx, ouID, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to list gateway imports: %w", err)
	}
	names := map[uuid.UUID]string{}
	for id, rec := range recs {
		name, seen := names[rec.GatewayID]
		if !seen {
			if name, _, err = g.gatewayName(ouID, rec.GatewayID); err != nil {
				return nil, err
			}
			names[rec.GatewayID] = name
		}
		out[id] = gwmodels.ImportOrigin{
			Origin: gwmodels.OriginGateway, SourceGatewayID: rec.GatewayID.String(), SourceGatewayName: name,
		}
	}
	return out, nil
}

// gatewayName is the display name of the organization's gateway id, or its name when it has none. found is false
// when the organization has no such gateway.
func (g *GatewayImports) gatewayName(ouID string, id uuid.UUID) (name string, found bool, err error) {
	gw, err := g.gateways.GetByUUID(id.String())
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && (gw == nil || gw.OUID != ouID)) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("failed to get gateway %s: %w", id, err)
	}
	if gw.DisplayName != "" {
		return gw.DisplayName, true, nil
	}
	return gw.Name, true, nil
}
