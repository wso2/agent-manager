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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
)

const (
	msgMCPProxyTaken = "an MCP proxy named %q was created in Agent Control Plane; rename the gateway's MCP server to import it"
	// msgMCPImportedForOrg and msgMCPImportedInProject refuse a push of a handle imported at the other level.
	msgMCPImportedForOrg    = "an MCP server named %q is already imported for the whole organization; push it without a project, or rename it"
	msgMCPImportedInProject = "an MCP server named %q is already imported into a project; push it with that project, or rename it"
)

// decodeImportedMCP reads a pushed Mcp: what the import keeps of it, and its metadata, which may name a project.
func decodeImportedMCP(cfg json.RawMessage) (importedMCPConfig, importMetadata, error) {
	var doc struct {
		Metadata importMetadata `json:"metadata"`
		Spec     struct {
			DisplayName  string               `json:"displayName"`
			Version      string               `json:"version"`
			Context      string               `json:"context"`
			Vhost        string               `json:"vhost"`
			SpecVersion  string               `json:"specVersion"`
			SpecVersions []string             `json:"specVersions"`
			Resilience   *gwmodels.Resilience `json:"resilience"`
			Policies     []gwmodels.MCPPolicy `json:"policies"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(cfg, &doc); err != nil {
		return importedMCPConfig{}, importMetadata{}, newItemError("configuration is not a valid %s", kindMCPProxy)
	}
	spec := doc.Spec
	if spec.DisplayName == "" || spec.Version == "" {
		return importedMCPConfig{}, importMetadata{}, newItemError("%s needs a displayName and a version", kindMCPProxy)
	}
	resolved, auth, err := importUpstreamAndAuth(cfg)
	if err != nil {
		return importedMCPConfig{}, importMetadata{}, err
	}
	dropEmptyAuthValue(auth)
	out := importedMCPConfig{
		Handle: doc.Metadata.Name, DisplayName: spec.DisplayName, Version: spec.Version, URL: resolved.URL, Auth: auth,
		Resilience: spec.Resilience, SpecVersions: spec.SpecVersions,
	}
	if len(out.SpecVersions) == 0 && spec.SpecVersion != "" {
		out.SpecVersions = []string{spec.SpecVersion}
	}
	if spec.Context != "" {
		out.Context = &spec.Context
	}
	if spec.Vhost != "" {
		out.Vhost = &spec.Vhost
	}
	out.Security, out.Policies = importedMCPSecurity(spec.Policies)
	return out, doc.Metadata, nil
}

// mcpImporter keeps a gateway's MCP proxies. One that names no project becomes a core MCP server the module
// manages, fronted by an imported organization proxy; one that names a project becomes a module proxy of the
// project and nothing in the core. Either way, the gateway's own copy is a placement on the proxy's binding to the
// gateway's environment, so the Agent Control Plane never renders it.
type mcpImporter struct {
	svc *ArtifactImportService
}

func (i *mcpImporter) kind() string { return kindMCPProxy }

// importedProxy is a proxy this import owns that is bound to the gateway's environment.
type importedProxy struct {
	proxy   *gwmodels.MCPProxy
	binding uuid.UUID
	mark    *gwmodels.ImportedArtifact
}

// imported finds the proxy of the item's handle, when an import marked it and it is bound to the gateway's
// environment. It reads outside any unit, and a project that has gone away does not hide the proxy.
func (i *mcpImporter) imported(ctx context.Context, in importInput) (*importedProxy, error) {
	s := i.svc
	if in.EnvironmentID == uuid.Nil {
		//nolint:nilnil // a gateway with no environment has no binding
		return nil, nil
	}
	proxy, err := s.mcp.repo.GetByHandle(gwmodels.LoadingToDelete(ctx), in.Handle, in.OUID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		//nolint:nilnil // no proxy of the handle is a valid answer
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read MCP proxy %q: %w", in.Handle, err)
	}
	mark, err := s.imports.Mark(ctx, nil, in.OUID, proxy.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to read the mark of MCP proxy %q: %w", in.Handle, err)
	}
	binding, bound := mcpBindingArtifact(proxy, in.EnvironmentID)
	if mark == nil || !bound {
		//nolint:nilnil // an unmarked or unbound proxy is not this gateway's import
		return nil, nil
	}
	return &importedProxy{proxy: proxy, binding: binding, mark: mark}, nil
}

// id is what the gateway records for the import: the core server's id, or the proxy's for a project proxy, which
// has no core row.
func (p *importedProxy) id() string {
	if p.mark.CoreID != nil {
		return *p.mark.CoreID
	}
	return p.proxy.UUID.String()
}

// unchanged is true when the proxy's placement for this gateway already holds this revision and status and, for an
// organization proxy, the core server is the one it imported.
func (i *mcpImporter) unchanged(ctx context.Context, in importInput) (string, bool) {
	found, err := i.imported(ctx, in)
	if err != nil || found == nil {
		return "", false
	}
	placed, ok := in.Snapshot.Placed[found.binding]
	if !ok || placed.Revision != in.Revision || placed.Status != in.Status {
		return "", false
	}
	_, meta, err := decodeImportedMCP(in.Config)
	if err != nil {
		return "", false
	}
	ref := importProjectRef(meta)
	if found.proxy.ProjectUUID == nil {
		// The core row keeps the newest revision any gateway pushed, so only this gateway's placement dates the push.
		row, ok := in.Snapshot.Managed[coreKindName(string(managedv1.MCPServer))][in.Handle]
		if ref != "" || !ok || row.ID != found.id() {
			return "", false
		}
		return row.ID, true
	}
	if ref == "" {
		return "", false
	}
	project, err := findImportProject(ctx, i.svc.core, in.OUID, ref)
	if err != nil || project.ID != *found.proxy.ProjectUUID {
		return "", false
	}
	return found.id(), true
}

// apply imports the proxy at the level its metadata names.
func (i *mcpImporter) apply(ctx context.Context, in importInput) importOutcome {
	cfg, meta, err := decodeImportedMCP(in.Config)
	if err != nil {
		return importOutcome{Err: err}
	}
	cfg.Handle = in.Handle
	if ref := importProjectRef(meta); ref != "" {
		return i.applyProject(ctx, in, cfg, ref)
	}
	return i.applyOrg(ctx, in, cfg)
}

// applyOrg writes the core server, the fronting proxy and this gateway's placement in one managed unit.
func (i *mcpImporter) applyOrg(ctx context.Context, in importInput, cfg importedMCPConfig) importOutcome {
	if in.EnvironmentID == uuid.Nil {
		return importOutcome{Err: newItemError(msgNoEnvironment)}
	}
	endpoint, err := importEndpoint(in.Config)
	if err != nil {
		return importOutcome{Err: err}
	}
	content, err := withoutUpstreamAuthValues(in.Config)
	if err != nil {
		return importOutcome{Err: fmt.Errorf("failed to encode the content of MCP proxy %q: %w", in.Handle, err)}
	}
	item := managedv1.Item[managedv1.Server]{
		Spec: managedv1.Server{
			Handle: in.Handle, DisplayName: cfg.DisplayName, Upstream: *endpoint, SpecVersions: cfg.SpecVersions,
		},
		Revision: in.Revision, SourceLabel: in.SourceLabel,
	}
	item.Spec.Tools, item.Spec.Prompts, item.Spec.Resources = i.offers(ctx, in, endpoint)
	s := i.svc
	var id string
	var itemErr error
	var recorded bool
	err = s.managed.Do(ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		// The core reruns the function on a retry, so nothing carries over from an earlier run.
		id, itemErr, recorded = "", nil, false
		// A push made before this gateway removed the server is stale: it changes nothing, the core row included.
		removedID, err := i.removedSince(ctx, u.Tx(), in)
		if err != nil || removedID != "" {
			id = removedID
			return err
		}
		res, err := managedv1.Apply(u, managedv1.MCPServer, item)
		var clash *modkit.ClashError
		if errors.As(err, &clash) {
			return i.svc.refusedClash(ctx, u, in, gwmodels.CoreKindMCPServer, clash, &itemErr)
		}
		if err != nil {
			return applyError("MCP server", in.Handle, err)
		}
		id = res.ID
		if err := i.recordOrg(ctx, u.Tx(), in, cfg, res, content); err != nil {
			return err
		}
		recorded = true
		return nil
	})
	if errors.Is(err, gwrepo.ErrImportRemoved) {
		// The gateway removed the server while this older push ran, so the unit rolled back: it changed nothing.
		return importOutcome{ID: id}
	}
	if errors.Is(err, errMCPProxyHandleTaken) {
		return importOutcome{Err: newItemError(msgMCPProxyTaken, in.Handle)}
	}
	if err != nil {
		return importOutcome{Err: err}
	}
	return importOutcome{ID: id, Err: itemErr, RepairBindings: recorded}
}

// offers is what the organization server at endpoint offers, probed when the push may change its core row. A list
// it has no answer for is nil, which keeps what the row holds (an upstream that isn't public is never probed).
func (i *mcpImporter) offers(
	ctx context.Context, in importInput, endpoint *managedv1.Endpoint,
) (tools, prompts, resources json.RawMessage) {
	s := i.svc
	row, known := in.Snapshot.Managed[coreKindName(string(managedv1.MCPServer))][in.Handle]
	if (!known || row.Revision < in.Revision) && time.Now().Before(in.ProbeUntil) {
		header, value := endpoint.AuthHeader, ""
		// A credential the gateway resolves, such as {{ env "NAME" }}, can't be sent as it is.
		if endpoint.Credential != nil && !strings.Contains(*endpoint.Credential, "{{") {
			value = *endpoint.Credential
		}
		if value == "" {
			header = ""
		}
		probeCtx, cancel := context.WithDeadline(ctx, in.ProbeUntil)
		got, ok, err := s.probe.Probe(probeCtx, in.OUID, endpoint.URL, header, value)
		cancel()
		if ok && err == nil {
			return got.Tools, got.Prompts, got.Resources
		}
		if err != nil {
			s.logger.InfoContext(ctx, "Kept the stored offers of an imported MCP server; probing it failed",
				"ouID", in.OUID, "handle", in.Handle, "error", err)
		}
	}
	return nil, nil, nil
}

// removedSince is the core id of the organization server when this gateway removed it after the push's revision, and
// "" otherwise.
func (i *mcpImporter) removedSince(ctx context.Context, tx *gorm.DB, in importInput) (string, error) {
	claim, err := i.svc.imports.Claim(ctx, tx, in.OUID, gwmodels.CoreKindMCPServer, in.Handle)
	if err != nil {
		return "", fmt.Errorf("failed to read the claim on MCP server %q: %w", in.Handle, err)
	}
	if claim == nil || claim.Detached {
		return "", nil
	}
	proxy, err := i.svc.mcp.readImportedProxyRow(ctx, tx, in.OUID, in.Handle)
	if err != nil || proxy == nil {
		return "", err
	}
	binding, bound := mcpBindingArtifact(proxy, in.EnvironmentID)
	if !bound {
		return "", nil
	}
	removed, err := i.svc.deployments.ImportRemovedAfter(ctx, tx, i.placement(in, binding), in.Revision)
	if err != nil {
		return "", fmt.Errorf("failed to read the placement of MCP proxy %q: %w", in.Handle, err)
	}
	if !removed {
		return "", nil
	}
	return claim.CoreID, nil
}

// recordOrg writes what the module keeps of an applied server. A stale push leaves the proxy's own settings alone.
func (i *mcpImporter) recordOrg(
	ctx context.Context, tx *gorm.DB, in importInput, cfg importedMCPConfig, res modkit.ApplyResult, content []byte,
) error {
	s := i.svc
	refresh := res.Outcome != modkit.OutcomeStale
	proxyID, binding, err := s.mcp.importedOrgProxy(ctx, tx, s.imports, in.OUID, res.ID, cfg, in.EnvironmentID, refresh)
	if err != nil {
		return err
	}
	kind := gwmodels.CoreKindMCPServer
	for _, artifact := range []uuid.UUID{proxyID, binding} {
		if err := i.mark(ctx, tx, in, artifact, &kind, &res.ID, refresh); err != nil {
			return err
		}
	}
	if err := s.imports.PutClaim(ctx, tx, gwmodels.ImportClaim{
		OUID: in.OUID, Kind: gwmodels.CoreKindMCPServer, Handle: in.Handle, CoreID: res.ID,
	}); err != nil {
		return fmt.Errorf("failed to claim MCP server %q: %w", in.Handle, err)
	}
	return i.place(ctx, tx, in, binding, content)
}

// mark marks the artifact imported. An artifact already marked keeps its label unless the push refreshes it.
func (i *mcpImporter) mark(
	ctx context.Context, tx *gorm.DB, in importInput, artifact uuid.UUID, coreKind, coreID *string, refresh bool,
) error {
	s := i.svc
	existing, err := s.imports.Mark(ctx, tx, in.OUID, artifact)
	if err != nil {
		return fmt.Errorf("failed to read the mark of MCP proxy %q: %w", in.Handle, err)
	}
	if existing != nil && !refresh {
		return nil
	}
	if err := s.imports.MarkImported(ctx, tx, gwmodels.ImportedArtifact{
		ArtifactUUID: artifact, OUID: in.OUID, CoreKind: coreKind, CoreID: coreID, SourceLabel: in.SourceLabel,
	}); err != nil {
		return fmt.Errorf("failed to mark MCP proxy %q imported: %w", in.Handle, err)
	}
	return nil
}

// place records the gateway's copy as a placement on the binding artifact.
func (i *mcpImporter) place(ctx context.Context, tx *gorm.DB, in importInput, binding uuid.UUID, content []byte) error {
	_, err := i.svc.deployments.RecordImported(ctx, tx, i.placement(in, binding), &gwmodels.Deployment{Content: content},
		in.Status, in.Revision)
	if err != nil {
		return fmt.Errorf("failed to record the placement of MCP proxy %q: %w", in.Handle, err)
	}
	return nil
}

func (i *mcpImporter) placement(in importInput, binding uuid.UUID) gwmodels.Placement {
	return gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{
			OUID: in.OUID, ArtifactUUID: binding, Kind: gwmodels.KindMCPMapping,
			Handle: mcpProxyEnvArtifactHandle(in.Handle, mcpImportEndpointHandle, in.EnvironmentID.String()),
		},
		GatewayUUID: in.Gateway.UUID,
	}
}

// applyProject writes the project's module proxy and this gateway's placement in one ordinary transaction; the core
// knows nothing of it.
func (i *mcpImporter) applyProject(ctx context.Context, in importInput, cfg importedMCPConfig, ref string) importOutcome {
	s := i.svc
	project, err := findImportProject(ctx, s.core, in.OUID, ref)
	if err != nil {
		return importOutcome{Err: err}
	}
	if in.EnvironmentID == uuid.Nil {
		return importOutcome{Err: newItemError(msgNoEnvironment)}
	}
	content, err := withoutUpstreamAuthValues(in.Config)
	if err != nil {
		return importOutcome{Err: fmt.Errorf("failed to encode the content of MCP proxy %q: %w", in.Handle, err)}
	}
	// An external vault stages the credential and reruns the transaction, which must then write the same path.
	newID := uuid.Must(uuid.NewV7())
	var id string
	err = modkit.WithSecretTransaction(ctx, s.db, s.secrets, func(ctx context.Context, tx *gorm.DB) error {
		refresh, err := i.projectRefresh(ctx, tx, in)
		if err != nil {
			return err
		}
		proxyID, binding, err := s.mcp.importedProjectProxy(ctx, tx, s.imports, in.OUID, project, newID, cfg,
			in.EnvironmentID, refresh)
		if err != nil {
			return err
		}
		for _, artifact := range []uuid.UUID{proxyID, binding} {
			if err := i.mark(ctx, tx, in, artifact, nil, nil, refresh); err != nil {
				return err
			}
		}
		// Only a refresh sealed this push's credential, so only it may name where the credential is kept.
		placed := content
		if refresh {
			if placed, err = withSealedRef(content, gwsecret.MCPEndpoint(proxyID, mcpImportEndpointHandle), cfg.Auth); err != nil {
				return err
			}
		}
		id = proxyID.String()
		return i.place(ctx, tx, in, binding, placed)
	})
	if errors.Is(err, gwrepo.ErrImportRemoved) {
		// The gateway removed the proxy while this older push ran, so the transaction rolled back.
		return importOutcome{ID: id}
	}
	if errors.Is(err, errMCPProxyHandleTaken) {
		return importOutcome{Err: newItemError(msgMCPProxyTaken, in.Handle)}
	}
	if err != nil {
		return importOutcome{Err: err}
	}
	return importOutcome{ID: id, RepairBindings: true}
}

// projectRefresh is true only for a push newer than any revision a gateway pushed of the proxy and not dated before
// this gateway removed it, so any other push leaves the proxy's settings alone.
func (i *mcpImporter) projectRefresh(ctx context.Context, tx *gorm.DB, in importInput) (bool, error) {
	// Locked, so imports from every gateway and a delete take turns on the proxy.
	proxy, err := i.svc.mcp.importedProxyRow(ctx, tx, in.OUID, in.Handle)
	if err != nil || proxy == nil {
		return true, err
	}
	newest, err := i.svc.deployments.NewestImportRevision(ctx, tx, in.OUID, mcpBindingArtifacts(proxy)...)
	if err != nil {
		return false, fmt.Errorf("failed to read the revisions of MCP proxy %q: %w", in.Handle, err)
	}
	if newest >= in.Revision {
		return false, nil
	}
	binding, bound := mcpBindingArtifact(proxy, in.EnvironmentID)
	if !bound {
		return true, nil
	}
	removed, err := i.svc.deployments.ImportRemovedAfter(ctx, tx, i.placement(in, binding), in.Revision)
	if err != nil {
		return false, fmt.Errorf("failed to read the placement of MCP proxy %q: %w", in.Handle, err)
	}
	return !removed, nil
}

// withSealedRef is content with the secret reference in place of the credential a project proxy's upstream auth
// held, so the placement shows where the value lives, never the value.
func withSealedRef(content []byte, ref string, auth *gwmodels.UpstreamAuth) ([]byte, error) {
	if auth == nil || auth.Value == nil || *auth.Value == "" {
		return content, nil
	}
	dec := json.NewDecoder(bytes.NewReader(content))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("failed to decode the content of an MCP proxy: %w", err)
	}
	for _, spec := range membersNamed(doc, "spec") {
		specMap, _ := spec.(map[string]any)
		for _, upstream := range membersNamed(specMap, "upstream") {
			upstreamMap, _ := upstream.(map[string]any)
			for _, auth := range membersNamed(upstreamMap, "auth") {
				if pushed, ok := auth.(map[string]any); ok {
					pushed["secretRef"] = ref
				}
			}
		}
	}
	return json.Marshal(doc)
}

// remove records that this gateway no longer runs the proxy. The core row and the module's rows stay.
func (i *mcpImporter) remove(ctx context.Context, in importInput) importOutcome {
	s := i.svc
	found, err := i.imported(ctx, in)
	if err != nil {
		return importOutcome{Err: err}
	}
	if found == nil {
		return importOutcome{}
	}
	at := in.UpdatedAt
	if at.IsZero() {
		at = time.Now()
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_, err := s.deployments.RecordImportRemoved(ctx, tx, i.placement(in, found.binding), at)
		return err
	})
	if err != nil {
		return importOutcome{Err: fmt.Errorf("failed to record the removal of MCP proxy %q: %w", in.Handle, err)}
	}
	return importOutcome{ID: found.id()}
}
