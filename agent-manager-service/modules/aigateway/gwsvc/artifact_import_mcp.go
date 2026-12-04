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
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// mcpImportDoc is a pushed MCP proxy; unlike MCPProxyDeploymentYAML its metadata carries the project.
type mcpImportDoc struct {
	ApiVersion string                 `json:"apiVersion"`
	Kind       string                 `json:"kind"`
	Metadata   importMetadata         `json:"metadata"`
	Spec       MCPProxyDeploymentSpec `json:"spec"`
}

// mcpImporter keeps a gateway's MCP proxies in the project the push names, or the organization's when it names
// none, each with one endpoint bound to the gateway's environment. That binding's artifact is what the gateway runs,
// so it is recorded as deployed there and AMP never renders it.
type mcpImporter struct {
	mcp  *MCPProxyService
	core modkit.CoreAPI
}

func (i *mcpImporter) artifactKind() string { return gwmodels.KindMCPProxy }

// deployed is the proxy's binding in the gateway's environment. Every gateway there runs that one artifact, so its
// status rows on all of them date the working copy.
func (i *mcpImporter) deployed(ctx context.Context, tx *gorm.DB, in importInput) (gwmodels.ArtifactRef, bool, error) {
	if in.Existing == nil || in.EnvironmentID == uuid.Nil {
		return gwmodels.ArtifactRef{}, false, nil
	}
	return i.mcp.importedBinding(ctx, tx, in.OUID, in.Existing.UUID, in.EnvironmentID)
}

// apply creates the proxy, or updates an import a newer push describes. Otherwise it writes nothing, and only the
// gateway's deployment of the binding is recorded.
func (i *mcpImporter) apply(ctx context.Context, tx *gorm.DB, in importInput) (importOutput, error) {
	if in.EnvironmentID == uuid.Nil {
		return importOutput{}, newItemError("the gateway serves no environment in Agent Manager")
	}
	var doc mcpImportDoc
	if err := json.Unmarshal(in.Config, &doc); err != nil {
		return importOutput{}, newItemError("configuration is not a valid %s", kindMCPProxy)
	}
	if doc.Spec.DisplayName == "" || doc.Spec.Version == "" {
		return importOutput{}, newItemError("%s needs a displayName and a version", kindMCPProxy)
	}
	var project *modkit.Project
	if ref := importProjectRef(doc.Metadata); ref != "" {
		found, err := findImportProject(ctx, i.core, in.OUID, ref)
		if err != nil {
			return importOutput{}, err
		}
		project = &found
	}

	var existing *gwmodels.MCPProxy
	if in.Existing != nil {
		var err error
		if existing, err = i.mcp.repo.GetByHandleForUpdate(ctx, tx, in.Handle, in.OUID); err != nil {
			return importOutput{}, fmt.Errorf("failed to get MCP proxy: %w", err)
		}
	}
	if in.Mode == writeFullMetadata {
		var self *uuid.UUID
		if in.Existing != nil {
			self = &in.Existing.UUID
		}
		name := gwmodels.MCPProxyArtifactName(importProjectName(project), in.Handle, doc.Spec.DisplayName)
		if err := i.checkNameVersion(tx, in.OUID, name, doc.Spec.Version, self); err != nil {
			return importOutput{}, err
		}
	}
	binding, err := i.mcp.importFromGateway(ctx, tx, in.OUID, in.EnvironmentID, in.Handle, doc.Spec, project, existing, in.Mode)
	if err != nil {
		return importOutput{}, err
	}

	stored := existing
	if in.Mode == writeFullMetadata {
		if stored, err = i.mcp.repo.GetByHandleForUpdate(ctx, tx, in.Handle, in.OUID); err != nil {
			return importOutput{}, fmt.Errorf("failed to read the imported MCP proxy: %w", err)
		}
	}
	// The stored credential is sealed, so the deployment holds its reference, never the pushed value.
	content, err := withSealedAuth(in.Config, mcpBindingAuth(stored, binding.ArtifactUUID), "spec", "upstream", "auth")
	if err != nil {
		return importOutput{}, fmt.Errorf("failed to encode MCP proxy content: %w", err)
	}
	return importOutput{Deployed: binding, Content: content}, nil
}

// checkNameVersion refuses an artifact name and version no other artifact of the organization may hold, which the
// artifacts table's unique key would otherwise reject.
func (i *mcpImporter) checkNameVersion(tx *gorm.DB, ouID, name, version string, self *uuid.UUID) error {
	taken, err := i.mcp.artifactRepo.WithTx(tx).NameVersionTaken(ouID, name, version, self)
	if err != nil {
		return err
	}
	if taken {
		return newItemError("an artifact named %q version %q already exists in Agent Manager", name, version)
	}
	return nil
}

// importProjectName is the name of project, or nil at org level.
func importProjectName(project *modkit.Project) *string {
	if project == nil {
		return nil
	}
	return &project.Name
}

// mcpBindingAuth is the stored upstream auth of the proxy's endpoint whose binding is artifact, or nil.
func mcpBindingAuth(proxy *gwmodels.MCPProxy, artifact uuid.UUID) *gwmodels.UpstreamAuth {
	for _, endpoint := range proxy.Endpoints {
		for _, ee := range endpoint.Environments {
			if ee.ArtifactUUID == artifact && endpoint.Configuration.Upstream != nil {
				return endpoint.Configuration.Upstream.Auth
			}
		}
	}
	return nil
}
