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
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

const (
	// mcpImportEndpointHandle is the handle of the one endpoint an imported MCP proxy has.
	mcpImportEndpointHandle = "default"
	// importedMCPCreator is the creator recorded on an imported MCP proxy.
	importedMCPCreator = "gateway-import"
	// msgMCPProxyNameTaken is the failure for a name and version another MCP proxy of the organization holds.
	msgMCPProxyNameTaken = "an MCP proxy named %q version %q already exists in Agent Control Plane"
)

// errMCPProxyHandleTaken says an MCP proxy of the handle exists that the import does not own.
var errMCPProxyHandleTaken = errors.New("mcp proxy handle taken")

// importedMCPConfig is what an import keeps of a pushed MCP proxy.
type importedMCPConfig struct {
	Handle       string
	DisplayName  string
	Version      string
	Context      *string
	Vhost        *string
	URL          string
	Auth         *gwmodels.UpstreamAuth
	Resilience   *gwmodels.Resilience
	Policies     []gwmodels.MCPPolicy
	Security     *gwmodels.SecurityConfig
	SpecVersions []string
}

// importedOrgProxy saves, in tx, the organization MCP proxy that fronts the core server serverID, and returns it and
// its binding to env. A proxy of the handle that this import does not own returns errMCPProxyHandleTaken. Only a
// refresh rewrites an existing proxy; otherwise only the binding to env is added.
func (s *MCPProxyService) importedOrgProxy(
	ctx context.Context, tx *gorm.DB, imports gwrepo.GatewayImportRepository, ouID, serverID string,
	cfg importedMCPConfig, env uuid.UUID, refresh bool,
) (proxyID, bindingArtifactID uuid.UUID, err error) {
	return s.writeImportedProxy(ctx, tx, imports, ouID, nil, &serverID, uuid.Nil, cfg, env, refresh)
}

// importedProjectProxy saves, in tx, the MCP proxy of project that has its own upstream, and returns it and its
// binding to env. A proxy of another project fails the item; one the import does not own returns
// errMCPProxyHandleTaken.
func (s *MCPProxyService) importedProjectProxy(
	ctx context.Context, tx *gorm.DB, imports gwrepo.GatewayImportRepository, ouID string, project modkit.Project,
	newID uuid.UUID, cfg importedMCPConfig, env uuid.UUID, refresh bool,
) (proxyID, bindingArtifactID uuid.UUID, err error) {
	return s.writeImportedProxy(ctx, tx, imports, ouID, &project, nil, newID, cfg, env, refresh)
}

// writeImportedProxy is the writer both importedOrgProxy and importedProjectProxy share. It writes only on tx,
// reads before it writes, and opens no savepoint, so it runs inside a managed unit. A new proxy gets the id newID,
// or a fresh one when it is uuid.Nil.
func (s *MCPProxyService) writeImportedProxy(
	ctx context.Context, tx *gorm.DB, imports gwrepo.GatewayImportRepository, ouID string, project *modkit.Project,
	serverID *string, newID uuid.UUID, cfg importedMCPConfig, env uuid.UUID, refresh bool,
) (uuid.UUID, uuid.UUID, error) {
	proxy, err := s.importedProxyRow(ctx, tx, ouID, cfg.Handle)
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	var projectID, projectName *string
	if project != nil {
		projectID, projectName = &project.ID, &project.Name
	}
	if proxy != nil {
		if err := s.checkImportedOwner(ctx, tx, imports, ouID, proxy, project, serverID, cfg.Handle); err != nil {
			return uuid.Nil, uuid.Nil, err
		}
	}

	config := gwmodels.MCPProxyConfig{Name: cfg.DisplayName, Version: cfg.Version, Context: cfg.Context, Vhost: cfg.Vhost}
	name := gwmodels.MCPProxyArtifactName(projectName, cfg.Handle, cfg.DisplayName)
	switch {
	case proxy == nil:
		if err := s.checkNameVersionFree(ctx, tx, ouID, name, cfg.Version, nil); err != nil {
			return uuid.Nil, uuid.Nil, err
		}
		proxy = &gwmodels.MCPProxy{
			UUID: newID, CreatedBy: importedMCPCreator, Status: gwmodels.StatusCreated, MCPServerID: serverID, Configuration: config,
		}
		if err := s.repo.Create(ctx, tx, proxy, cfg.Handle, name, cfg.Version, ouID, projectID, projectName); err != nil {
			return uuid.Nil, uuid.Nil, fmt.Errorf("failed to create the imported MCP proxy: %w", err)
		}
		refresh = true
	case refresh:
		if err := s.checkNameVersionFree(ctx, tx, ouID, name, cfg.Version, &proxy.UUID); err != nil {
			return uuid.Nil, uuid.Nil, err
		}
		// The description and the plans offered are the Agent Control Plane's, so they stay.
		config.SubscriptionPlans = proxy.Configuration.SubscriptionPlans
		proxy.Configuration, proxy.ProjectName = config, projectName
		if err := s.repo.Update(ctx, tx, proxy, ouID); err != nil {
			return uuid.Nil, uuid.Nil, fmt.Errorf("failed to update the imported MCP proxy: %w", err)
		}
	}

	endpoint, err := s.importedEndpoint(ctx, tx, ouID, proxy, project != nil, cfg, refresh)
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	binding, err := s.importedBindingArtifact(ctx, tx, ouID, proxy, endpoint, cfg, env)
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	return proxy.UUID, binding, nil
}

// importedProxyRow is the MCP proxy of the handle, read and locked through tx, or nil. It reads without hooks, since
// a project proxy's hook reads its project through the core, a second connection while tx holds one.
func (s *MCPProxyService) importedProxyRow(
	ctx context.Context, tx *gorm.DB, ouID, handle string,
) (*gwmodels.MCPProxy, error) {
	conn := tx.WithContext(ctx)
	if _, err := dbx.LockRows(conn, "mod_ai_gateway_mcp_proxies", "status",
		"id IN (?)", tx.Session(&gorm.Session{NewDB: true}).Model(&gwmodels.Artifact{}).Select("id").
			Where("handle = ? AND org_id = ? AND kind = ?", handle, ouID, gwmodels.KindMCPProxy)); err != nil {
		return nil, fmt.Errorf("failed to lock the MCP proxy %q: %w", handle, err)
	}
	return s.readImportedProxyRow(ctx, tx, ouID, handle)
}

// readImportedProxyRow is importedProxyRow without the lock, for a read that must not write before the core's Apply.
func (s *MCPProxyService) readImportedProxyRow(
	ctx context.Context, tx *gorm.DB, ouID, handle string,
) (*gwmodels.MCPProxy, error) {
	var proxy gwmodels.MCPProxy
	err := tx.WithContext(ctx).Session(&gorm.Session{SkipHooks: true}).
		Preload("Artifact").Preload("Endpoints").Preload("Endpoints.Environments").
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_mcp_proxies.id = a.id").
		Where("a.handle = ? AND a.org_id = ? AND a.kind = ?", handle, ouID, gwmodels.KindMCPProxy).
		First(&proxy).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		//nolint:nilnil // no proxy of the handle is a valid answer
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read the MCP proxy %q: %w", handle, err)
	}
	return &proxy, nil
}

// checkImportedOwner refuses a proxy the import does not own: one that is in another project, or that no import
// marked for this server (organization level) or for no core row (project level).
func (s *MCPProxyService) checkImportedOwner(
	ctx context.Context, tx *gorm.DB, imports gwrepo.GatewayImportRepository, ouID string, proxy *gwmodels.MCPProxy,
	project *modkit.Project, serverID *string, handle string,
) error {
	mark, err := imports.Mark(ctx, tx, ouID, proxy.UUID)
	if err != nil {
		return fmt.Errorf("failed to read the mark of MCP proxy %q: %w", handle, err)
	}
	// A push of the handle at the other level than the one it was imported at.
	if mark != nil && (project == nil) != (proxy.ProjectUUID == nil) {
		if proxy.ProjectUUID == nil {
			return newItemError(msgMCPImportedForOrg, handle)
		}
		return newItemError(msgMCPImportedInProject, handle)
	}
	if project == nil && proxy.ProjectUUID != nil {
		return newItemError(msgOtherProject, "MCP proxy", handle)
	}
	if project != nil && proxy.ProjectUUID == nil {
		return errMCPProxyHandleTaken
	}
	if project != nil && !strings.EqualFold(*proxy.ProjectUUID, project.ID) {
		return newItemError(msgOtherProject, "MCP proxy", handle)
	}
	switch {
	case mark == nil:
		return errMCPProxyHandleTaken
	case project != nil && mark.CoreKind != nil:
		return errMCPProxyHandleTaken
	case project == nil && (mark.CoreID == nil || *mark.CoreID != *serverID):
		return errMCPProxyHandleTaken
	}
	return nil
}

// checkNameVersionFree refuses a name and version another MCP proxy of the organization holds, which the artifacts
// table's unique key (organization, kind, name, version) would otherwise reject.
func (s *MCPProxyService) checkNameVersionFree(
	ctx context.Context, tx *gorm.DB, ouID, name, version string, self *uuid.UUID,
) error {
	q := tx.WithContext(ctx).Model(&gwmodels.Artifact{}).Where("org_id = ? AND kind = ? AND name = ? AND version = ?", ouID, gwmodels.KindMCPProxy, name, version)
	if self != nil {
		q = q.Where("id <> ?", *self)
	}
	var n int64
	if err := q.Count(&n).Error; err != nil {
		return fmt.Errorf("failed to check the name of the imported MCP proxy: %w", err)
	}
	if n > 0 {
		return newItemError(msgMCPProxyNameTaken, name, version)
	}
	return nil
}

// importedEndpoint is the proxy's endpoint named "default", created, or rewritten on a refresh. A project proxy's
// endpoint holds the upstream, with its credential sealed in the secret store; an organization proxy's upstream is
// the core server's.
func (s *MCPProxyService) importedEndpoint(
	ctx context.Context, tx *gorm.DB, ouID string, proxy *gwmodels.MCPProxy, withUpstream bool, cfg importedMCPConfig,
	refresh bool,
) (*gwmodels.MCPProxyEndpoint, error) {
	var endpoint *gwmodels.MCPProxyEndpoint
	for i := range proxy.Endpoints {
		if proxy.Endpoints[i].Handle == mcpImportEndpointHandle {
			endpoint = &proxy.Endpoints[i]
		}
	}
	if endpoint != nil && !refresh {
		return endpoint, nil
	}
	config := gwmodels.MCPEndpointConfig{Resilience: cfg.Resilience, Policies: copyMCPPolicies(cfg.Policies), Security: cfg.Security}
	if withUpstream {
		upstream := &gwmodels.UpstreamEndpoint{URL: cfg.URL}
		if cfg.Auth != nil {
			auth := *cfg.Auth
			upstream.Auth = &auth
		}
		// The pushed document stays as it was: only the copy is sealed.
		if err := gwsecret.Seal(ctx, s.secrets.In(tx), ouID, gwsecret.MCPEndpoint(proxy.UUID, mcpImportEndpointHandle),
			upstream.Auth); err != nil {
			return nil, fmt.Errorf("failed to seal the upstream credential of MCP proxy %q: %w", cfg.Handle, err)
		}
		config.Upstream = upstream
	}
	if endpoint == nil {
		row := &gwmodels.MCPProxyEndpoint{
			UUID: uuid.New(), MCPProxyUUID: proxy.UUID, Handle: mcpImportEndpointHandle, Status: gwmodels.StatusCreated,
			Configuration: config,
		}
		if err := s.endpointRepo.CreateEndpoint(ctx, tx, row); err != nil {
			return nil, err
		}
		proxy.Endpoints = append(proxy.Endpoints, *row)
		return &proxy.Endpoints[len(proxy.Endpoints)-1], nil
	}
	endpoint.Configuration = config
	if err := s.endpointRepo.UpdateEndpoint(ctx, tx, endpoint); err != nil {
		return nil, err
	}
	return endpoint, nil
}

// importedBindingArtifact is the artifact of the proxy's endpoint bound to env, created with its binding when the
// proxy has none there. Every gateway of the environment runs that one artifact.
func (s *MCPProxyService) importedBindingArtifact(
	ctx context.Context, tx *gorm.DB, ouID string, proxy *gwmodels.MCPProxy, endpoint *gwmodels.MCPProxyEndpoint,
	cfg importedMCPConfig, env uuid.UUID,
) (uuid.UUID, error) {
	if id, ok := mcpBindingArtifact(proxy, env); ok {
		return id, nil
	}
	artifactID := uuid.New()
	handle := mcpProxyEnvArtifactHandle(cfg.Handle, endpoint.Handle, env.String())
	if err := s.artifactRepo.Create(tx.WithContext(ctx), &gwmodels.Artifact{
		UUID: artifactID, Handle: handle, Name: handle, Version: cfg.Version, Kind: gwmodels.KindMCPMapping, OUID: ouID,
	}); err != nil {
		return uuid.Nil, fmt.Errorf("failed to create the artifact of MCP proxy %q: %w", cfg.Handle, err)
	}
	if err := s.endpointRepo.AddEndpointEnvironment(ctx, tx, &gwmodels.MCPProxyEndpointEnvironment{
		MCPProxyUUID: proxy.UUID, EndpointUUID: endpoint.UUID, EnvironmentUUID: env, ArtifactUUID: artifactID,
		Status: gwmodels.StatusCreated,
	}); err != nil {
		return uuid.Nil, err
	}
	endpoint.Environments = append(endpoint.Environments, gwmodels.MCPProxyEndpointEnvironment{
		EndpointUUID: endpoint.UUID, EnvironmentUUID: env, ArtifactUUID: artifactID,
	})
	return artifactID, nil
}

// mcpBindingArtifact is the artifact of the proxy's endpoint bound to env; false when none is.
func mcpBindingArtifact(proxy *gwmodels.MCPProxy, env uuid.UUID) (uuid.UUID, bool) {
	for _, endpoint := range proxy.Endpoints {
		for _, ee := range endpoint.Environments {
			if ee.EnvironmentUUID == env && ee.ArtifactUUID != uuid.Nil {
				return ee.ArtifactUUID, true
			}
		}
	}
	return uuid.Nil, false
}
