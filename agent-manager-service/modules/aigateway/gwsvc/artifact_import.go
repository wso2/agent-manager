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
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// Gateway kinds a push may carry. The LLM provider and proxy kinds are declared with their deployments.
const kindLLMProviderTemplate = "LlmProviderTemplate"

const (
	msgUnsupportedKind = "kind %q is not supported by Agent Control Plane"
	// msgImportFailed is what the gateway gets for any error that is not an item error; the error is logged.
	msgImportFailed = "import failed"
	// bindingRepairTimeout bounds one proxy's binding repair, as a console edit's does.
	bindingRepairTimeout = 2 * time.Minute
	// importProbeBudget is how long one push may spend probing MCP servers, well inside the internal server's
	// write timeout.
	importProbeBudget = 30 * time.Second
)

// importKindOrder imports templates first, then providers, LLM proxies and MCP, so what an item refers to is
// imported before it. Budgets refer to nothing Agent Control Plane checks, so they go last.
var importKindOrder = map[string]int{
	kindLLMProviderTemplate: 0, kindLLMProvider: 1, kindModelEndpoint: 2, kindModel: 3, kindLLMProxy: 2, kindMCPProxy: 3,
	kindBudget: 4,
}

// snapshotCoreKinds are the core kinds the pre-read lists, without the version suffix.
var snapshotCoreKinds = []string{
	string(managedv1.LLMProviderTemplate), string(managedv1.LLMProvider), string(managedv1.MCPServer),
	string(managedv1.ModelEndpoint), string(managedv1.Model),
}

// pushedCoreKind is the core kind whose snapshot row stands for a pushed kind; "" when the kind has no core row.
var pushedCoreKind = map[string]string{
	kindLLMProviderTemplate: coreKindName(string(managedv1.LLMProviderTemplate)),
	kindLLMProvider:         coreKindName(string(managedv1.LLMProvider)),
	kindMCPProxy:            coreKindName(string(managedv1.MCPServer)),
	kindModelEndpoint:       coreKindName(string(managedv1.ModelEndpoint)),
	kindModel:               coreKindName(string(managedv1.Model)),
}

// coreKindName is a managed kind without its "/v<n>" suffix.
func coreKindName(kind string) string {
	name, _, _ := strings.Cut(kind, "/")
	return name
}

// itemError is an item's failure whose text goes to the gateway as it is. Any other error is logged and reported as
// msgImportFailed.
type itemError struct{ msg string }

func (e *itemError) Error() string { return e.msg }

func newItemError(format string, a ...any) error { return &itemError{msg: fmt.Sprintf(format, a...)} }

// importInput is one pushed item as a kind importer sees it.
type importInput struct {
	OUID          string
	Gateway       *gwmodels.Gateway
	DPID          string
	EnvironmentID uuid.UUID
	Handle        string
	Config        json.RawMessage
	Status        gwmodels.DeploymentStatus
	Revision      int64
	SourceLabel   string
	UpdatedAt     time.Time
	Snapshot      *importSnapshot
	// ProbeUntil is when the push stops asking MCP servers what they offer.
	ProbeUntil time.Time
}

// importOutcome is what an importer did with an item: the id the gateway records for it, or the error.
type importOutcome struct {
	ID  string
	Err error
	// SyncProxies asks for the proxies over the provider with this ID to take its API-key settings.
	SyncProxies bool
	// RepairBindings asks for the agents already promoted into the environments of the MCP proxy to be bound to it.
	RepairBindings bool
}

// kindImporter imports one pushed kind.
type kindImporter interface {
	// kind is the pushed kind: "LlmProviderTemplate", "LlmProvider", "LlmProxy" or "Mcp".
	kind() string
	// unchanged reports that the pre-read already holds this revision for this gateway, with the id the item reports.
	unchanged(ctx context.Context, in importInput) (id string, ok bool)
	// apply imports a deployed, pending or failed item.
	apply(ctx context.Context, in importInput) importOutcome
	// remove records an undeployed item.
	remove(ctx context.Context, in importInput) importOutcome
}

// importSnapshot is what the module holds before a push, read once so each item compares against it.
type importSnapshot struct {
	// Managed is the module's core rows by core kind without "/v1", then by handle.
	Managed map[string]map[string]modkit.ManagedRow
	// Placed is this gateway's import placement of each artifact.
	Placed map[uuid.UUID]gwmodels.ImportPlacement
}

// ArtifactImportService imports the artifacts a gateway created itself.
type ArtifactImportService struct {
	db              *gorm.DB
	managed         modkit.ManagedResources
	deployments     gwrepo.DeploymentRepository
	imports         gwrepo.GatewayImportRepository
	templateConfigs gwrepo.LLMProviderTemplateConfigRepository
	providers       gwrepo.LLMProviderRepository
	llmProxies      gwrepo.LLMProxyRepository
	budgets         gwrepo.BudgetRepository
	gateways        *PlatformGatewayService
	mcp             *MCPProxyService
	core            modkit.CoreAPI
	secrets         modkit.Secrets
	logger          *slog.Logger
	importers       map[string]kindImporter // by pushed kind
	// proxySync brings the proxies provisioned over a provider in line with its API-key settings; nil skips it.
	proxySync func(ctx context.Context, providerID uuid.UUID, ouID string)
	// bindingRepair binds the agents already promoted into an MCP proxy's environments to it; nil skips it.
	bindingRepair func(ctx context.Context, ouID, proxyHandle string)
	// probe asks an imported organization MCP server what it offers; nil probes nothing.
	probe *MCPProbe
	// background runs a push's follow-up work; nil runs it in a goroutine of its own.
	background func(func())
}

// NewArtifactImportService creates the import service. Each kind importer registers itself in importers.
func NewArtifactImportService(
	db *gorm.DB,
	managed modkit.ManagedResources,
	deployments gwrepo.DeploymentRepository,
	imports gwrepo.GatewayImportRepository,
	templateConfigs gwrepo.LLMProviderTemplateConfigRepository,
	providers gwrepo.LLMProviderRepository,
	llmProxies gwrepo.LLMProxyRepository,
	budgets gwrepo.BudgetRepository,
	gateways *PlatformGatewayService,
	mcp *MCPProxyService,
	core modkit.CoreAPI,
	secrets modkit.Secrets,
	logger *slog.Logger,
) *ArtifactImportService {
	s := &ArtifactImportService{
		db: db, managed: managed, deployments: deployments, imports: imports, templateConfigs: templateConfigs,
		providers: providers, llmProxies: llmProxies, budgets: budgets, gateways: gateways, mcp: mcp, core: core,
		secrets: secrets, logger: logger, importers: map[string]kindImporter{},
	}
	s.register(&templateImporter{svc: s})
	s.register(&providerImporter{svc: s})
	s.register(newModelEndpointImporter(s))
	s.register(newModelImporter(s))
	s.register(&llmProxyImporter{svc: s})
	s.register(&mcpImporter{svc: s})
	s.register(&budgetImporter{svc: s})
	return s
}

// WithMCPProbe has an organization MCP import store what its server offers, as the console's register flow does.
func (s *ArtifactImportService) WithMCPProbe(probe *MCPProbe) *ArtifactImportService {
	s.probe = probe
	return s
}

// WithBindingRepair has an MCP import bind the agents already promoted into the environments its proxy reaches, as a
// console edit of the proxy does.
func (s *ArtifactImportService) WithBindingRepair(agents AgentConfigurationService) *ArtifactImportService {
	s.bindingRepair = func(ctx context.Context, ouID, proxyHandle string) {
		ctx, cancel := context.WithTimeout(ctx, bindingRepairTimeout)
		defer cancel()
		if err := agents.ReconcileMCPBindingsForProxy(ctx, ouID, proxyHandle); err != nil {
			s.logger.WarnContext(ctx, "Failed to bind agents to an imported MCP proxy",
				"ouID", ouID, "proxy", proxyHandle, "error", err)
		}
	}
	return s
}

// WithProxySync has a provider import that wins bring the proxies provisioned over the provider in line with its
// API-key settings, as a console edit of the provider does.
func (s *ArtifactImportService) WithProxySync(
	providers *LLMProviderService, proxies *LLMProxyService, deployments *LLMProxyDeploymentService,
) *ArtifactImportService {
	s.proxySync = func(ctx context.Context, providerID uuid.UUID, ouID string) {
		err := providers.SyncDependentProxyAuthHeaders(ctx, &gwmodels.LLMProvider{UUID: providerID}, ouID, proxies, deployments)
		if err != nil {
			s.logger.ErrorContext(ctx, "Failed to sync the proxies over an imported provider",
				"ouID", ouID, "providerID", providerID, "error", err)
		}
	}
	return s
}

// register adds a kind importer under the kind it imports.
func (s *ArtifactImportService) register(imp kindImporter) { s.importers[imp.kind()] = imp }

// pushedItem is an item with the kind and handle its configuration names.
type pushedItem struct {
	ImportArtifactRequest
	kind, handle string
	status       gwmodels.DeploymentStatus
	removal      bool
}

// Import imports the items a gateway of the organization pushed. The context carries the organization. Each item
// is imported on its own, so one item's failure never undoes another's, and every item gets a result under its dpid.
func (s *ArtifactImportService) Import(
	ctx context.Context, ouID, gatewayID string, items []ImportArtifactRequest,
) ImportArtifactsResponse {
	resp := ImportArtifactsResponse{Total: len(items), Artifacts: make(map[string]ImportArtifactResult, len(items))}
	report := func(p pushedItem, id string, err error) {
		res := ImportArtifactResult{ID: id, Status: p.Status, Origin: ImportOrigin}
		if err == nil {
			resp.Success++
		} else {
			res.ID, res.Status, res.Error = "", ImportStatusFailed, s.itemFailure(ctx, gatewayID, p, err)
			resp.Failed++
		}
		resp.Artifacts[p.DPID] = res
	}
	failAll := func(cause string, err error) {
		s.logger.ErrorContext(ctx, cause, "ouID", ouID, "gatewayID", gatewayID, "error", err)
		for _, item := range items {
			report(pushedItem{ImportArtifactRequest: item}, "", errors.New(msgImportFailed))
		}
	}

	gw, envID, err := s.pushingGateway(ouID, gatewayID)
	if err != nil {
		failAll("Failed to load the gateway pushing artifacts", err)
		return resp
	}
	snapshot, err := s.snapshot(ctx, ouID, gw.UUID)
	if err != nil {
		failAll("Failed to read the gateway's imports", err)
		return resp
	}

	pushed := make([]pushedItem, 0, len(items))
	for _, item := range items {
		p, err := s.read(item)
		if err != nil {
			report(p, "", err)
			continue
		}
		pushed = append(pushed, p)
	}
	slices.SortStableFunc(pushed, func(a, b pushedItem) int { return importKindOrder[a.kind] - importKindOrder[b.kind] })

	// The snapshot predates the push, so it can't vouch for a handle an earlier item of the push wrote.
	written := map[[2]string]bool{}
	probeUntil := time.Now().Add(importProbeBudget)
	var resync []uuid.UUID
	var repair []string
	for _, p := range pushed {
		imp := s.importers[p.kind]
		in := importInput{
			OUID: ouID, Gateway: gw, DPID: p.DPID, EnvironmentID: envID, Handle: p.handle, Config: p.Configuration,
			Status: p.status, Revision: importRevision(p.ImportArtifactRequest, p.kind, time.Now()),
			SourceLabel: importSourceLabel(gw.Name), UpdatedAt: p.UpdatedAt, Snapshot: snapshot, ProbeUntil: probeUntil,
		}
		key := [2]string{p.kind, p.handle}
		if !p.removal && !written[key] {
			if id, same := imp.unchanged(ctx, in); same {
				report(p, id, nil)
				continue
			}
		}
		written[key] = true
		var out importOutcome
		if p.removal {
			out = imp.remove(ctx, in)
		} else {
			out = imp.apply(ctx, in)
		}
		report(p, out.ID, out.Err)
		if out.SyncProxies {
			resync = append(resync, uuid.MustParse(out.ID))
		}
		if out.RepairBindings && out.Err == nil {
			repair = append(repair, p.handle)
		}
	}
	if s.proxySync == nil {
		resync = nil
	}
	if s.bindingRepair == nil {
		repair = nil
	}
	if len(resync) > 0 || len(repair) > 0 {
		// Detached and best-effort, as a console edit's follow-up runs, and one artifact at a time so that a large
		// push does not start one per artifact at once.
		detached := context.WithoutCancel(ctx)
		work := func() {
			for _, id := range resync {
				s.proxySync(detached, id, ouID)
			}
			for _, handle := range repair {
				s.bindingRepair(detached, ouID, handle)
			}
		}
		if s.background != nil {
			s.background(work)
		} else {
			go work()
		}
	}
	return resp
}

// rowID is the id of the core row the pushed kind and handle name in the snapshot, or "".
func (sn *importSnapshot) rowID(kind, handle string) string {
	return sn.Managed[pushedCoreKind[kind]][handle].ID
}

// snapshot reads the module's core rows and the gateway's import placements once.
func (s *ArtifactImportService) snapshot(ctx context.Context, ouID string, gatewayID uuid.UUID) (*importSnapshot, error) {
	sn := &importSnapshot{Managed: map[string]map[string]modkit.ManagedRow{}}
	for _, kind := range snapshotCoreKinds {
		rows, err := s.managed.List(ctx, kind)
		if err != nil {
			return nil, fmt.Errorf("failed to list %s: %w", kind, err)
		}
		byHandle := make(map[string]modkit.ManagedRow, len(rows))
		for _, row := range rows {
			byHandle[row.Handle] = row
		}
		sn.Managed[coreKindName(kind)] = byHandle
	}
	placed, err := s.deployments.ImportPlacements(ctx, ouID, gatewayID)
	if err != nil {
		return nil, fmt.Errorf("failed to list import placements: %w", err)
	}
	sn.Placed = placed
	return sn, nil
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
		return p, newItemError(msgUnsupportedKind, kind)
	}
	if item.Status == ImportStatusUndeployed {
		p.removal = true
		return p, nil
	}
	status, ok := importDeploymentStatus(item.Status)
	if !ok {
		return p, newItemError("status %q is not deployed, pending, failed or undeployed", item.Status)
	}
	p.status = status
	return p, nil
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

// itemFailure is the error text the gateway gets for an item that failed with err. Only an item error's text is
// sent; any other error is logged, never with the item's configuration, which may carry credentials.
func (s *ArtifactImportService) itemFailure(ctx context.Context, gatewayID string, p pushedItem, err error) string {
	var ie *itemError
	if errors.As(err, &ie) {
		return ie.msg
	}
	s.logger.ErrorContext(ctx, "Failed to import a gateway artifact", "gatewayID", gatewayID, "dpid", p.DPID,
		"kind", p.kind, "handle", p.handle, "error", err)
	return msgImportFailed
}

// pushingGateway loads the gateway, which must belong to the organization, and the environment it serves: its first
// mapping, or none.
func (s *ArtifactImportService) pushingGateway(ouID, gatewayID string) (*gwmodels.Gateway, uuid.UUID, error) {
	gw, err := s.gateways.orgGateway(gatewayID, ouID)
	if err != nil {
		return nil, uuid.Nil, err
	}
	mappings, err := s.gateways.GetGatewayEnvironmentMappings(gw.UUID.String())
	if err != nil {
		return nil, uuid.Nil, err
	}
	if len(mappings) == 0 {
		return gw, uuid.Nil, nil
	}
	return gw, mappings[0].EnvironmentUUID, nil
}
