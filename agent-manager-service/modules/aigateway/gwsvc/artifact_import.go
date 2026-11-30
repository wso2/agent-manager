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
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// kindLLMProviderTemplate is the gateway kind of an LLM provider template.
const kindLLMProviderTemplate = "LlmProviderTemplate"

const (
	// importStatusFailed is the status of an item that was not imported.
	importStatusFailed = "failed"
	// importFailedMessage is the error the gateway gets when the cause is only logged.
	importFailedMessage = "import failed"
	// importedBy is the creator recorded on the rows an import writes.
	importedBy = gwmodels.OriginGateway
)

// importKindOrder imports a batch's templates first, then providers, proxies and MCP proxies, so whatever an item
// refers to is imported before it.
var importKindOrder = map[string]int{kindLLMProviderTemplate: 0, kindLLMProvider: 1, kindLLMProxy: 2, kindMCPProxy: 3}

// kindImporter writes one gateway kind into the module's tables, inside the item's transaction.
type kindImporter interface {
	// apply creates or updates the object the item names.
	apply(ctx context.Context, tx *gorm.DB, in importInput) (importOutput, error)
	// remove handles the gateway's removal of an object the gateway created.
	remove(ctx context.Context, tx *gorm.DB, in importInput) error
	// artifactKind is the artifacts.kind of the object it keeps; "" when the object is not an artifact.
	artifactKind() string
}

// importInput is one pushed item as an importer sees it. Record is nil until the gateway's object is imported.
type importInput struct {
	OUID          string
	Gateway       *gwmodels.Gateway
	EnvironmentID uuid.UUID
	Handle        string
	Config        json.RawMessage
	Record        *gwmodels.GatewayImport
}

// importOutput is what an importer wrote.
type importOutput struct {
	ArtifactID, DeployedArtifactID, TemplateID *uuid.UUID
	DeployedKind, DeployedHandle               string // the artifact whose status row lives on the gateway
	Content                                    []byte // deployment content, credentials already sealed
	Builtin                                    bool   // a built-in template: nothing written, nothing recorded
}

// itemError is an item's failure whose text is sent to the gateway as it is. Any other error is reported as
// importFailedMessage and logged.
type itemError struct{ msg string }

func (e *itemError) Error() string { return e.msg }

func newItemError(format string, args ...any) *itemError {
	return &itemError{msg: fmt.Sprintf(format, args...)}
}

// ArtifactImportService imports the artifacts a gateway created itself. Each stays the gateway's: it is recorded as
// deployed there and is never rendered, placed or sent back.
type ArtifactImportService struct {
	db          *gorm.DB
	imports     gwrepo.GatewayImportRepository
	deployments gwrepo.DeploymentRepository
	artifacts   gwrepo.ArtifactRepository
	gateways    gwrepo.GatewayRepository
	gatewayIDs  GatewayArtifacts
	templates   *LLMProviderTemplateService
	importers   map[string]kindImporter
	secrets     *gwsecret.Store
	core        modkit.CoreAPI
}

// NewArtifactImportService creates the import service with an importer for each gateway kind it accepts.
func NewArtifactImportService(
	db *gorm.DB,
	imports gwrepo.GatewayImportRepository,
	deployments gwrepo.DeploymentRepository,
	artifacts gwrepo.ArtifactRepository,
	gateways gwrepo.GatewayRepository,
	gatewayIDs GatewayArtifacts,
	templates *LLMProviderTemplateService,
	providers gwrepo.LLMProviderRepository,
	proxies gwrepo.LLMProxyRepository,
	mcp *MCPProxyService,
	core modkit.CoreAPI,
	secrets *gwsecret.Store,
) *ArtifactImportService {
	return &ArtifactImportService{
		db: db, imports: imports, deployments: deployments, artifacts: artifacts, gateways: gateways,
		gatewayIDs: gatewayIDs, templates: templates, secrets: secrets, core: core,
		importers: map[string]kindImporter{
			kindLLMProviderTemplate: newTemplateImporter(templates, imports),
			kindLLMProvider:         newProviderImporter(providers, templates, artifacts),
			kindLLMProxy:            newProxyImporter(proxies, providers, artifacts, core),
			kindMCPProxy:            newMCPImporter(mcp),
		},
	}
}

// pushedItem is an item whose kind and handle were read.
type pushedItem struct {
	ImportArtifactRequest
	kind, handle string
	hash         string // keyed hash of the configuration, set once the organization's key is known
}

// Import imports the items a gateway of the organization pushed, each in its own transaction, so one item's failure
// never undoes another's. Every item gets a result under its dpid.
func (s *ArtifactImportService) Import(
	ctx context.Context, ouID, gatewayID string, items []ImportArtifactRequest,
) ImportArtifactsResponse {
	resp := ImportArtifactsResponse{Total: len(items), Artifacts: make(map[string]ImportArtifactResult, len(items))}
	report := func(dpid string, res ImportArtifactResult) {
		resp.Artifacts[dpid] = res
		if res.Error == "" {
			resp.Success++
		} else {
			resp.Failed++
		}
	}

	pushed := make([]pushedItem, 0, len(items))
	for _, item := range items {
		p, err := s.read(item)
		if err != nil {
			report(item.DPID, itemFailure(ctx, gatewayID, pushedItem{ImportArtifactRequest: item}, err))
			continue
		}
		pushed = append(pushed, p)
	}
	slices.SortStableFunc(pushed, func(a, b pushedItem) int { return importKindOrder[a.kind] - importKindOrder[b.kind] })
	if len(pushed) == 0 {
		return resp
	}

	gw, envID, err := s.resolveGateway(ctx, ouID, gatewayID)
	if err != nil {
		logger.GetLogger(ctx).Error("Failed to resolve the gateway pushing artifacts", "ouID", ouID, "gatewayID", gatewayID,
			"error", err)
		for _, p := range pushed {
			report(p.DPID, ImportArtifactResult{Status: importStatusFailed, Error: importFailedMessage})
		}
		return resp
	}
	key, err := s.hashKey(ctx, ouID)
	if err != nil {
		logger.GetLogger(ctx).Error("Failed to get the import hash key", "ouID", ouID, "error", err)
		for _, p := range pushed {
			report(p.DPID, ImportArtifactResult{Status: importStatusFailed, Error: importFailedMessage})
		}
		return resp
	}
	for _, p := range pushed {
		if p.hash, err = ConfigHash(key, p.Configuration); err != nil {
			report(p.DPID, itemFailure(ctx, gatewayID, p, err))
			continue
		}
		id, err := s.importPushed(ctx, ouID, gw, envID, p)
		if err != nil {
			report(p.DPID, itemFailure(ctx, gatewayID, p, err))
			continue
		}
		report(p.DPID, ImportArtifactResult{ID: id, Status: p.Status})
	}
	return resp
}

// hashKey returns the organization's key for configuration hashes, creating it on first use. A concurrent first
// request may store its own key, so the stored value is read back and used.
func (s *ArtifactImportService) hashKey(ctx context.Context, ouID string) ([]byte, error) {
	stored, err := s.secrets.Get(ctx, ouID, gwsecret.ImportHashKey())
	if errors.Is(err, modkit.ErrNotFound) {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return nil, fmt.Errorf("generate the hash key: %w", err)
		}
		if err := s.secrets.Put(ctx, ouID, gwsecret.ImportHashKey(), base64.StdEncoding.EncodeToString(raw)); err != nil {
			return nil, fmt.Errorf("store the hash key: %w", err)
		}
		stored, err = s.secrets.Get(ctx, ouID, gwsecret.ImportHashKey())
	}
	if err != nil {
		return nil, fmt.Errorf("get the hash key: %w", err)
	}
	key, err := base64.StdEncoding.DecodeString(stored)
	if err != nil || len(key) == 0 {
		return nil, errors.New("the stored hash key is invalid")
	}
	return key, nil
}

// read checks what an item is before anything is written.
func (s *ArtifactImportService) read(item ImportArtifactRequest) (pushedItem, error) {
	kind, handle, err := importKindAndHandle(item.Configuration)
	if err != nil {
		// Its text names what is missing and carries nothing of the configuration.
		return pushedItem{}, &itemError{msg: err.Error()}
	}
	if _, ok := s.importers[kind]; !ok {
		return pushedItem{}, newItemError("kind %q is not supported by Agent Manager", kind)
	}
	if item.Status != ImportStatusDeployed && item.Status != ImportStatusUndeployed {
		return pushedItem{}, newItemError("status %q is not deployed or undeployed", item.Status)
	}
	return pushedItem{ImportArtifactRequest: item, kind: kind, handle: handle}, nil
}

// itemFailure is the result of an item that failed with err. Only an itemError's text reaches the gateway; any other
// error is logged, never with the item's configuration.
func itemFailure(ctx context.Context, gatewayID string, p pushedItem, err error) ImportArtifactResult {
	var ie *itemError
	if errors.As(err, &ie) {
		return ImportArtifactResult{Status: importStatusFailed, Error: ie.msg}
	}
	logger.GetLogger(ctx).Error("Failed to import a gateway artifact", "gatewayID", gatewayID, "dpid", p.DPID,
		"kind", p.kind, "handle", p.handle, "error", err)
	return ImportArtifactResult{Status: importStatusFailed, Error: importFailedMessage}
}

// resolveGateway loads the pushing gateway, which must belong to the organization, and the environment it serves.
func (s *ArtifactImportService) resolveGateway(ctx context.Context, ouID, gatewayID string) (*gwmodels.Gateway, uuid.UUID, error) {
	gw, err := s.gateways.GetByUUID(gatewayID)
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("failed to get gateway: %w", err)
	}
	if gw.OUID != ouID {
		return nil, uuid.Nil, fmt.Errorf("gateway %s is not in organization %s", gatewayID, ouID)
	}
	// Every gateway of an organization is placed in its one environment, the default.
	env, err := LookupEnvironment(ctx, s.core, ouID, gwmodels.DefaultEnvironmentName)
	if errors.Is(err, gwerr.ErrEnvironmentNotFound) {
		return gw, uuid.Nil, nil
	}
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("failed to get the organization's environment: %w", err)
	}
	envID, err := uuid.Parse(env.ID)
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("environment id %q is not a UUID: %w", env.ID, err)
	}
	return gw, envID, nil
}

// importPushed imports one item and returns the id the gateway records for it. A duplicate key means a concurrent push
// created the same object first, so the item runs once more and finds it.
func (s *ArtifactImportService) importPushed(
	ctx context.Context, ouID string, gw *gwmodels.Gateway, envID uuid.UUID, p pushedItem,
) (string, error) {
	id, err := s.attempt(ctx, ouID, gw, envID, p)
	if dberr.IsDuplicateKey(err) {
		id, err = s.attempt(ctx, ouID, gw, envID, p)
	}
	return id, err
}

func (s *ArtifactImportService) attempt(
	ctx context.Context, ouID string, gw *gwmodels.Gateway, envID uuid.UUID, p pushedItem,
) (string, error) {
	var id string
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		in := importInput{OUID: ouID, Gateway: gw, EnvironmentID: envID, Handle: p.handle, Config: p.Configuration}
		targetID, targetKind, found, err := s.existing(tx, ouID, p.kind, p.handle)
		if err != nil {
			return err
		}
		if found {
			// A handle names one artifact of any kind in the organization, so another kind holding it is never matched.
			if targetKind != s.importers[p.kind].artifactKind() {
				return newItemError("an artifact named %q of kind %q already exists in Agent Manager", p.handle, targetKind)
			}
			if in.Record, err = s.imports.WithTx(tx).GetByArtifact(ctx, ouID, targetID); err != nil {
				return err
			}
			// No record means AMP created the object, and a gateway never takes it over.
			if in.Record == nil && p.Status == ImportStatusDeployed {
				return newItemError("an artifact named %q already exists in Agent Manager and was not created on this gateway",
					p.handle)
			}
			if in.Record != nil && in.Record.GatewayID != gw.UUID {
				var adopted bool
				if adopted, err = s.adopt(ctx, tx, ouID, gw, in.Record); err != nil {
					return err
				}
				if !adopted {
					id, err = otherGatewayPush(p, in.Record)
					return err
				}
			}
		}
		switch {
		case in.Record == nil && p.Status == ImportStatusUndeployed:
			id = untrackedID(p)
			return nil
		case p.Status == ImportStatusUndeployed:
			id, err = s.remove(ctx, tx, p, in)
		default:
			id, err = s.deploy(ctx, tx, p, in)
		}
		return err
	})
	return id, err
}

// existing finds the object the handle names in the organization and its artifacts.kind: an organization template
// (kind "") for a template, and an artifact of any kind otherwise.
func (s *ArtifactImportService) existing(tx *gorm.DB, ouID, kind, handle string) (uuid.UUID, string, bool, error) {
	if kind == kindLLMProviderTemplate {
		tpl, err := s.templates.templateRepo.WithTx(tx).GetByHandle(handle, ouID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return uuid.Nil, "", false, nil
		}
		if err != nil {
			return uuid.Nil, "", false, fmt.Errorf("failed to get template: %w", err)
		}
		return tpl.UUID, "", true, nil
	}
	art, err := s.artifacts.WithTx(tx).GetByHandle(handle, ouID)
	if errors.Is(err, gwerr.ErrArtifactNotFound) {
		return uuid.Nil, "", false, nil
	}
	if err != nil {
		return uuid.Nil, "", false, fmt.Errorf("failed to get artifact: %w", err)
	}
	return art.UUID, art.Kind, true, nil
}

// adopt passes rec to gw, which then owns the object, when the gateway rec names is no longer in the organization,
// and reports whether it did. A deleted gateway's objects would otherwise fail every push of its replacement.
func (s *ArtifactImportService) adopt(
	ctx context.Context, tx *gorm.DB, ouID string, gw *gwmodels.Gateway, rec *gwmodels.GatewayImport,
) (bool, error) {
	owner, err := s.gateways.WithTx(tx).GetByUUID(rec.GatewayID.String())
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, fmt.Errorf("failed to get the gateway that created %s: %w", rec.TargetID, err)
	}
	if err == nil && owner != nil && owner.OUID == ouID {
		return false, nil
	}
	rec.GatewayID = gw.UUID
	if err := s.imports.WithTx(tx).Save(ctx, rec); err != nil {
		return false, err
	}
	return true, nil
}

// otherGatewayPush answers a push for an object another gateway of the organization created, writing nothing: that
// gateway still runs it, and its record keeps naming that gateway.
func otherGatewayPush(p pushedItem, rec *gwmodels.GatewayImport) (string, error) {
	if p.Status == ImportStatusUndeployed {
		return untrackedID(p), nil
	}
	if rec.TargetKind != gwmodels.ImportTargetTemplate {
		return "", newItemError("an artifact named %q was created on another gateway", p.handle)
	}
	if p.hash != rec.ConfigHash {
		return "", newItemError("template %q was created on another gateway", p.handle)
	}
	return p.handle, nil
}

// remove takes down what the gateway removed and marks its status row UNDEPLOYED, keeping the row's history.
func (s *ArtifactImportService) remove(ctx context.Context, tx *gorm.DB, p pushedItem, in importInput) (string, error) {
	rec := in.Record
	if err := s.importers[p.kind].remove(ctx, tx, in); err != nil {
		return "", err
	}
	if rec.DeployedArtifactID != nil {
		placement := gwmodels.Placement{
			ArtifactRef: gwmodels.ArtifactRef{OUID: in.OUID, ArtifactUUID: *rec.DeployedArtifactID}, GatewayUUID: in.Gateway.UUID,
		}
		// The gateway's updatedAt is when it removed the artifact.
		if err := s.deployments.RecordImportRemoved(ctx, tx, placement, p.UpdatedAt); err != nil {
			return "", err
		}
		// An artifact deployed apart from the target was deleted by the importer, so the record lets go of it.
		if *rec.DeployedArtifactID != rec.TargetID {
			rec.DeployedArtifactID = nil
			if err := s.imports.WithTx(tx).Save(ctx, rec); err != nil {
				return "", err
			}
		}
	}
	return s.recordedID(tx, in.OUID, p.handle, rec)
}

// deploy applies a deployed item, unless its record already holds this push or a newer one.
func (s *ArtifactImportService) deploy(ctx context.Context, tx *gorm.DB, p pushedItem, in importInput) (string, error) {
	hash := p.hash
	if in.Record != nil {
		held, err := s.holdsPush(ctx, tx, in, hash, p.DeployedAt)
		if err != nil {
			return "", err
		}
		if held {
			return s.recordedID(tx, in.OUID, p.handle, in.Record)
		}
	}

	out, err := s.importers[p.kind].apply(ctx, tx, in)
	if err != nil {
		return "", err
	}
	if out.Builtin {
		return p.handle, nil
	}
	rec := &gwmodels.GatewayImport{
		OrgID: in.OUID, TargetKind: gwmodels.ImportTargetArtifact, DeployedArtifactID: out.DeployedArtifactID,
		GatewayID: in.Gateway.UUID, ConfigHash: hash,
	}
	switch {
	case out.TemplateID != nil:
		rec.TargetKind, rec.TargetID = gwmodels.ImportTargetTemplate, *out.TemplateID
	case out.ArtifactID != nil:
		rec.TargetID = *out.ArtifactID
	default:
		return "", fmt.Errorf("the %s importer reported no template or artifact", p.kind)
	}
	if in.Record != nil {
		rec.ID = in.Record.ID
	}

	var deployed gwmodels.ArtifactRef
	if out.DeployedArtifactID != nil {
		deployed = gwmodels.ArtifactRef{
			OUID: in.OUID, ArtifactUUID: *out.DeployedArtifactID, Kind: out.DeployedKind, Handle: out.DeployedHandle,
		}
		var deployedAt time.Time // zero records now
		if p.DeployedAt != nil {
			deployedAt = *p.DeployedAt
		}
		placement := gwmodels.Placement{ArtifactRef: deployed, GatewayUUID: in.Gateway.UUID}
		deployment := &gwmodels.Deployment{Content: out.Content}
		if err := s.deployments.RecordImported(ctx, tx, placement, deployment, deployedAt); err != nil {
			return "", err
		}
	}
	if err := s.imports.WithTx(tx).Save(ctx, rec); err != nil {
		return "", err
	}
	if rec.TargetKind == gwmodels.ImportTargetTemplate || out.DeployedArtifactID == nil {
		return p.handle, nil
	}
	return s.gatewayArtifactID(deployed)
}

// holdsPush reports whether the record already holds this push or a newer one: a template with the same hash, or
// an artifact whose status row is DEPLOYED with the same hash or started after the push's deployedAt.
func (s *ArtifactImportService) holdsPush(
	ctx context.Context, tx *gorm.DB, in importInput, hash string, deployedAt *time.Time,
) (bool, error) {
	rec := in.Record
	if rec.TargetKind == gwmodels.ImportTargetTemplate {
		return rec.ConfigHash == hash, nil
	}
	// With its deployment removed there is no status row, and the push deploys it again.
	if rec.DeployedArtifactID == nil {
		return false, nil
	}
	row, err := s.deployments.WithTx(tx).GetStatusRecord(ctx, gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: in.OUID, ArtifactUUID: *rec.DeployedArtifactID}, GatewayUUID: in.Gateway.UUID,
	})
	if err != nil || row == nil {
		return false, err
	}
	if row.Status == gwmodels.DeploymentStatusDeployed && rec.ConfigHash == hash {
		return true, nil
	}
	return deployedAt != nil && row.PerformedAt.After(*deployedAt), nil
}

// untrackedID is the id reported for an item nothing was imported for: a template's handle, else none.
func untrackedID(p pushedItem) string {
	if p.kind == kindLLMProviderTemplate {
		return p.handle
	}
	return ""
}

// recordedID is the id the gateway records for an imported item: a template's handle, the id the gateway stores the
// deployed artifact under, or the target's id while its deployment is removed.
func (s *ArtifactImportService) recordedID(
	tx *gorm.DB, ouID, handle string, rec *gwmodels.GatewayImport,
) (string, error) {
	if rec.TargetKind == gwmodels.ImportTargetTemplate {
		return handle, nil
	}
	// The gateway's existence check knows artifact ids, so a removed deployment is answered with the target's.
	if rec.DeployedArtifactID == nil {
		return rec.TargetID.String(), nil
	}
	art, err := s.artifacts.WithTx(tx).GetByUUID(rec.DeployedArtifactID.String(), ouID)
	if err != nil {
		return "", fmt.Errorf("failed to get deployed artifact: %w", err)
	}
	return s.gatewayArtifactID(gwmodels.ArtifactRef{OUID: ouID, ArtifactUUID: art.UUID, Kind: art.Kind, Handle: art.Handle})
}

func (s *ArtifactImportService) gatewayArtifactID(ref gwmodels.ArtifactRef) (string, error) {
	_, id, ok := s.gatewayIDs.GatewayArtifact(ref)
	if !ok {
		return "", fmt.Errorf("no gateway kind deploys artifact kind %q", ref.Kind)
	}
	return id, nil
}
