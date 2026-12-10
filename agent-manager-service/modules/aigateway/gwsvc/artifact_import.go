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
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// kindLLMProviderTemplate is the gateway kind of an LLM provider template.
const kindLLMProviderTemplate = "LlmProviderTemplate"

const (
	// importFailedMessage is the error the gateway gets when the cause is only logged.
	importFailedMessage = "import failed"
	// importRevisionProperty is the item property holding the gateway's revision of its deployment.
	importRevisionProperty = "deploymentRevision"
	// importedBy is the creator recorded on what an import creates.
	importedBy = "gateway"
)

// importKindOrder imports a batch's templates first, then providers, model endpoints, Models, proxies and MCP proxies,
// so whatever an item refers to is imported before it: an endpoint's transformers and a Model's targets name
// providers, and a Model names its endpoints.
var importKindOrder = map[string]int{
	kindLLMProviderTemplate: 0, kindLLMProvider: 1, kindModelEndpoint: 2, kindModel: 3, kindLLMProxy: 4, kindMCPProxy: 5,
}

// metadataWriteMode is what a push may write to AMP's working copy of an artifact.
type metadataWriteMode int

const (
	// writeFullMetadata writes the pushed configuration: the artifact is new, or an import pushed newer.
	writeFullMetadata metadataWriteMode = iota
	// skipWorkingCopy leaves the working copy alone, because a deployment as new or newer defines it.
	skipWorkingCopy
)

// decideMetadataWrite chooses what a push may write, by API Platform's rule that the newest deployment wins.
func decideMetadataWrite(isNew bool, origin string, current, incoming *time.Time) metadataWriteMode {
	switch {
	case isNew:
		return writeFullMetadata
	case origin == gwmodels.OriginGatewayAPI && newerDeployment(incoming, current):
		return writeFullMetadata
	default:
		return skipWorkingCopy
	}
}

// newerDeployment reports whether incoming is after current. An undated push is never newer, and any push is newer
// than no deployment. Times compare at microseconds, as the database keeps them.
func newerDeployment(incoming, current *time.Time) bool {
	if incoming == nil {
		return false
	}
	if current == nil {
		return true
	}
	return incoming.Truncate(time.Microsecond).After(current.Truncate(time.Microsecond))
}

// importDeploymentStatus is the status row a pushed status records; false for undeployed and anything unknown.
func importDeploymentStatus(pushed string) (gwmodels.DeploymentStatus, bool) {
	switch pushed {
	case ImportStatusDeployed:
		return gwmodels.DeploymentStatusDeployed, true
	case ImportStatusPending:
		return gwmodels.DeploymentStatusPending, true
	case ImportStatusFailed:
		return gwmodels.DeploymentStatusFailed, true
	default:
		return "", false
	}
}

// importRevision is the gateway's revision of the item's deployment, else its deployedAt in UTC, else "". A revision
// that is not a JSON string counts as absent.
func importRevision(req ImportArtifactRequest) string {
	var rev string
	if raw, ok := req.Properties[importRevisionProperty]; ok && json.Unmarshal(raw, &rev) == nil && rev != "" {
		return rev
	}
	if req.DeployedAt != nil {
		return req.DeployedAt.UTC().Format(time.RFC3339Nano)
	}
	return ""
}

// kindImporter writes one gateway kind into the module's tables, inside the item's transaction.
type kindImporter interface {
	// artifactKind is the artifacts.kind of what it keeps; "" for templates, which are not artifacts.
	artifactKind() string
	// apply creates or updates what the item names, as far as in.Mode allows.
	apply(ctx context.Context, tx *gorm.DB, in importInput) (importOutput, error)
	// deployed is the artifact whose status row on the gateway stands for in.Existing; false when there is none.
	deployed(ctx context.Context, tx *gorm.DB, in importInput) (gwmodels.ArtifactRef, bool, error)
}

// importInput is one pushed item as an importer sees it. Existing is the artifact the handle names, or nil.
type importInput struct {
	OUID          string
	Gateway       *gwmodels.Gateway
	EnvironmentID uuid.UUID
	Handle        string
	Config        json.RawMessage
	DeployedAt    *time.Time
	Existing      *gwmodels.Artifact
	Mode          metadataWriteMode
}

// importOutput is what an importer wrote. Deployed is recorded on the gateway with Content; when it is zero, as for
// a template, ResultID is the item's id. AfterCommit, when set, runs once the write is committed.
type importOutput struct {
	Deployed    gwmodels.ArtifactRef
	Content     []byte
	ResultID    string
	AfterCommit func(ctx context.Context)
}

// errStalePush rolls back the working copy a push wrote when its deployment was not recorded. The item still
// succeeds: the gateway already reported something newer.
var errStalePush = errors.New("push is older than the deployment's recorded state")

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
	artifacts   gwrepo.ArtifactRepository
	deployments gwrepo.DeploymentRepository
	gateways    gwrepo.GatewayRepository
	gatewayIDs  GatewayArtifacts
	importers   map[string]kindImporter // by gateway kind
}

// NewArtifactImportService creates the import service. templates, providers, proxies, mcp and core are what the
// kind importers write through; providerService, proxyService and proxyDeployments sync the proxies over a provider.
func NewArtifactImportService(
	db *gorm.DB,
	artifacts gwrepo.ArtifactRepository,
	deployments gwrepo.DeploymentRepository,
	gateways gwrepo.GatewayRepository,
	gatewayIDs GatewayArtifacts,
	templates *LLMProviderTemplateService,
	providers gwrepo.LLMProviderRepository,
	proxies gwrepo.LLMProxyRepository,
	mcp *MCPProxyService,
	core modkit.CoreAPI,
	providerService *LLMProviderService,
	proxyService *LLMProxyService,
	proxyDeployments *LLMProxyDeploymentService,
) *ArtifactImportService {
	return &ArtifactImportService{
		db: db, artifacts: artifacts, deployments: deployments, gateways: gateways, gatewayIDs: gatewayIDs,
		importers: map[string]kindImporter{
			kindLLMProviderTemplate: &templateImporter{templates: templates},
			kindLLMProvider: &providerImporter{
				providers: providers, templates: templates, artifacts: artifacts,
				dependents: providerDependents{providers: providerService, proxies: proxyService, deployments: proxyDeployments},
			},
			kindLLMProxy:      &proxyImporter{proxies: proxies, providers: providers, artifacts: artifacts, core: core},
			kindMCPProxy:      &mcpImporter{mcp: mcp, core: core},
			kindModelEndpoint: &modelEndpointImporter{artifacts: artifacts},
			kindModel:         &modelImporter{artifacts: artifacts},
		},
	}
}

// pushedItem is an item with the kind and handle its configuration names.
type pushedItem struct {
	ImportArtifactRequest
	kind, handle string
}

// Import imports the items a gateway of the organization pushed, each in its own transaction, so one item's failure
// never undoes another's. Every item gets a result under its dpid.
func (s *ArtifactImportService) Import(
	ctx context.Context, ouID, gatewayID string, items []ImportArtifactRequest,
) ImportArtifactsResponse {
	// A gateway that stops waiting can't resume the batch, so the push runs to the end, as API Platform's import does.
	ctx = context.WithoutCancel(ctx)
	resp := ImportArtifactsResponse{Total: len(items), Artifacts: make(map[string]ImportArtifactResult, len(items))}
	report := func(p pushedItem, id, errMsg string) {
		res := ImportArtifactResult{ID: id, Status: p.Status, Origin: gwmodels.OriginGatewayAPI, Error: errMsg}
		if errMsg == "" {
			resp.Success++
		} else {
			res.Status = ImportStatusFailed
			resp.Failed++
		}
		resp.Artifacts[p.DPID] = res
	}

	pushed := make([]pushedItem, 0, len(items))
	for _, item := range items {
		p, err := s.read(item)
		if err != nil {
			report(p, "", itemFailure(ctx, gatewayID, p, err))
			continue
		}
		pushed = append(pushed, p)
	}
	if len(pushed) == 0 {
		return resp
	}
	slices.SortStableFunc(pushed, func(a, b pushedItem) int { return importKindOrder[a.kind] - importKindOrder[b.kind] })

	gw, envID, err := s.pushingGateway(ouID, gatewayID)
	if err != nil {
		logger.GetLogger(ctx).Error("Failed to load the gateway pushing artifacts", "ouID", ouID, "gatewayID", gatewayID,
			"error", err)
		for _, p := range pushed {
			report(p, "", importFailedMessage)
		}
		return resp
	}
	for _, p := range pushed {
		id, err := s.importItem(ctx, ouID, gw, envID, p)
		if err != nil {
			report(p, "", itemFailure(ctx, gatewayID, p, err))
			continue
		}
		report(p, id, "")
	}
	return resp
}

// read checks what an item is before anything is written.
func (s *ArtifactImportService) read(item ImportArtifactRequest) (pushedItem, error) {
	p := pushedItem{ImportArtifactRequest: item}
	kind, handle, err := importKindAndHandle(item.Configuration)
	if err != nil {
		// Its text names what is missing and carries nothing of the configuration.
		return p, &itemError{msg: err.Error()}
	}
	p.kind, p.handle = kind, handle
	if p.Configuration, err = withoutSecretRefs(item.Configuration); err != nil {
		return p, newItemError("configuration is not a JSON object")
	}
	if _, ok := s.importers[kind]; !ok {
		return p, newItemError("kind %q is not supported by Agent Manager", kind)
	}
	if _, ok := importDeploymentStatus(item.Status); !ok && item.Status != ImportStatusUndeployed {
		return p, newItemError("status %q is not deployed, pending, failed or undeployed", item.Status)
	}
	return p, nil
}

// itemFailure is the error the gateway gets for an item that failed with err. Only an itemError's text is sent; any
// other error is logged, never with the item's configuration, which may carry credentials.
func itemFailure(ctx context.Context, gatewayID string, p pushedItem, err error) string {
	var ie *itemError
	if errors.As(err, &ie) {
		return ie.msg
	}
	logger.GetLogger(ctx).Error("Failed to import a gateway artifact", "gatewayID", gatewayID, "dpid", p.DPID,
		"kind", p.kind, "handle", p.handle, "error", err)
	return importFailedMessage
}

// pushingGateway loads the gateway, which must belong to the organization, and the environment it serves: its first
// mapping, or none.
func (s *ArtifactImportService) pushingGateway(ouID, gatewayID string) (*gwmodels.Gateway, uuid.UUID, error) {
	gw, err := s.gateways.GetByUUID(gatewayID)
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("failed to get gateway: %w", err)
	}
	if gw == nil || gw.OUID != ouID {
		return nil, uuid.Nil, fmt.Errorf("gateway %s is not in organization %s", gatewayID, ouID)
	}
	mappings, err := s.gateways.GetEnvironmentMappingsByGatewayID(gatewayID)
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("failed to get the gateway's environments: %w", err)
	}
	if len(mappings) == 0 {
		return gw, uuid.Nil, nil
	}
	return gw, mappings[0].EnvironmentUUID, nil
}

// importItem imports one item and returns the id the gateway records for it. A duplicate key means a concurrent
// push wrote the same row first, so the item runs once more and finds it.
func (s *ArtifactImportService) importItem(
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
	imp := s.importers[p.kind]
	in := importInput{
		OUID: ouID, Gateway: gw, EnvironmentID: envID, Handle: p.handle, Config: p.Configuration, DeployedAt: p.DeployedAt,
	}
	var (
		id          string
		afterCommit func(context.Context)
	)
	removal := p.Status == ImportStatusUndeployed
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.findExisting(tx, imp.artifactKind(), removal, &in); err != nil {
			return err
		}
		var err error
		if removal {
			id, err = s.remove(ctx, tx, imp, in, p.UpdatedAt)
		} else {
			id, afterCommit, err = s.deploy(ctx, tx, imp, in, p.ImportArtifactRequest)
		}
		return err
	})
	if errors.Is(err, errStalePush) {
		return id, nil // rolled back, with nothing to run after it
	}
	if err == nil && afterCommit != nil {
		// Detached and best-effort: the item is already imported. It may outlive the push, whose audit record it
		// must not write to.
		go afterCommit(modkit.WithAuditScope(context.WithoutCancel(ctx), nil))
	}
	return id, err
}

// findExisting sets in.Existing to the import the handle names in the organization, if any. A template is not an
// artifact, so nothing is looked up for kind "". A handle AMP created is refused, unless the item is a removal.
func (s *ArtifactImportService) findExisting(tx *gorm.DB, kind string, removal bool, in *importInput) error {
	if kind == "" {
		return nil
	}
	// The default model endpoint's name is reserved for it; there is nothing else of that name to remove.
	if in.Handle == gwmodels.DefaultModelEndpointHandle && kind != gwmodels.KindModelEndpoint {
		if removal {
			return nil
		}
		return newItemError("the name %q is reserved for the default model endpoint in Agent Manager; rename the "+
			"gateway's artifact to import it", in.Handle)
	}
	art, err := s.artifacts.WithTx(tx).GetByHandle(in.Handle, in.OUID)
	if errors.Is(err, gwerr.ErrArtifactNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to get artifact: %w", err)
	}
	// AMP's artifact is never the gateway's, so its removal changes nothing, as for a handle AMP lacks: a refused
	// removal would be pushed again for good.
	if removal && !art.Imported() {
		return nil
	}
	// A handle names one artifact of any kind in the organization, so another kind's is never taken over.
	if art.Kind != kind {
		return newItemError("an artifact named %q of kind %q already exists in Agent Manager", in.Handle, art.Kind)
	}
	if !art.Imported() {
		return newItemError("an artifact named %q was created in Agent Manager; rename the gateway's artifact to import it",
			in.Handle)
	}
	in.Existing = art
	return nil
}

// lockDeployed finds the artifact whose status row on the gateway stands for in.Existing, and locks its status rows
// (the existing artifact's when there is none) so that concurrent pushes of it serialise.
func (s *ArtifactImportService) lockDeployed(
	ctx context.Context, tx *gorm.DB, imp kindImporter, in importInput,
) (gwmodels.ArtifactRef, bool, error) {
	ref, ok, err := imp.deployed(ctx, tx, in)
	if err != nil {
		return gwmodels.ArtifactRef{}, false, err
	}
	locked := in.Existing.UUID
	if ok {
		locked = ref.ArtifactUUID
	}
	if err := s.deployments.LockStatusRows(ctx, tx, in.OUID, []uuid.UUID{locked}); err != nil {
		return gwmodels.ArtifactRef{}, false, err
	}
	return ref, ok, nil
}

// remove records that the gateway removed the item at removedAt (now when unset): its status row there becomes
// UNDEPLOYED, and nothing is deleted.
func (s *ArtifactImportService) remove(
	ctx context.Context, tx *gorm.DB, imp kindImporter, in importInput, removedAt time.Time,
) (string, error) {
	if in.Existing == nil {
		return "", nil
	}
	ref, ok, err := s.lockDeployed(ctx, tx, imp, in)
	if err != nil || !ok {
		return "", err
	}
	if removedAt.IsZero() {
		removedAt = time.Now().UTC()
	}
	placement := gwmodels.Placement{ArtifactRef: ref, GatewayUUID: in.Gateway.UUID}
	if err := s.deployments.RecordImportRemoved(ctx, tx, placement, removedAt); err != nil {
		return "", err
	}
	return s.gatewayArtifactID(ref)
}

// deploy applies a deployed, pending or failed item, as far as its write mode allows, and records its deployment
// and status on the gateway. It returns what to run once that is committed, if anything.
func (s *ArtifactImportService) deploy(
	ctx context.Context, tx *gorm.DB, imp kindImporter, in importInput, req ImportArtifactRequest,
) (string, func(context.Context), error) {
	var current *time.Time
	origin := ""
	if in.Existing != nil {
		origin = in.Existing.Origin
		ref, ok, err := s.lockDeployed(ctx, tx, imp, in)
		if err != nil {
			return "", nil, err
		}
		if ok {
			if current, err = s.deployments.LatestDeploymentTime(ctx, tx, in.OUID, ref.ArtifactUUID); err != nil {
				return "", nil, err
			}
		}
	}
	in.Mode = decideMetadataWrite(in.Existing == nil, origin, current, in.DeployedAt)

	out, err := imp.apply(ctx, tx, in)
	if err != nil {
		return "", nil, err
	}
	if out.Deployed.ArtifactUUID == uuid.Nil {
		return out.ResultID, out.AfterCommit, nil
	}
	status, _ := importDeploymentStatus(req.Status) // read admits no other status here
	deployment := &gwmodels.Deployment{Content: out.Content, CreatedAt: dbx.Now()}
	if in.DeployedAt != nil {
		deployment.CreatedAt = in.DeployedAt.UTC()
	}
	placement := gwmodels.Placement{ArtifactRef: out.Deployed, GatewayUUID: in.Gateway.UUID}
	recorded, err := s.deployments.RecordImported(ctx, tx, placement, deployment, status, importRevision(req))
	if err != nil {
		return "", nil, err
	}
	id, err := s.gatewayArtifactID(out.Deployed)
	if err != nil {
		return "", nil, err
	}
	// A full write whose deployment is not recorded is stale, as a push made before a removal is, so it is undone.
	if !recorded && in.Mode == writeFullMetadata {
		return id, nil, errStalePush
	}
	return id, out.AfterCommit, nil
}

// gatewayArtifactID is the id the gateway stores the artifact under, which AMP's own events for it use.
func (s *ArtifactImportService) gatewayArtifactID(ref gwmodels.ArtifactRef) (string, error) {
	_, id, ok := s.gatewayIDs.GatewayArtifact(ref)
	if !ok {
		return "", fmt.Errorf("no gateway kind deploys artifact kind %q", ref.Kind)
	}
	return id, nil
}
