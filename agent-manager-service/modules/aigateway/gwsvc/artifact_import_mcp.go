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
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// mcpImportEndpointHandle is the handle of the one endpoint an imported MCP proxy has.
const mcpImportEndpointHandle = "default"

// mcpImporter keeps a gateway's MCP proxies as organization proxies, each with one endpoint bound to the gateway's
// environment. The binding's artifact is recorded as deployed on the gateway, and AMP never renders it.
type mcpImporter struct {
	mcp *MCPProxyService
}

func newMCPImporter(mcp *MCPProxyService) kindImporter {
	return &mcpImporter{mcp: mcp}
}

func (i *mcpImporter) artifactKind() string { return gwmodels.KindMCPProxy }

func (i *mcpImporter) apply(ctx context.Context, tx *gorm.DB, in importInput) (importOutput, error) {
	var doc MCPProxyDeploymentYAML
	if err := json.Unmarshal(in.Config, &doc); err != nil {
		return importOutput{}, newItemError("configuration is not a valid %s", kindMCPProxy)
	}
	spec := doc.Spec
	if spec.DisplayName == "" || spec.Version == "" {
		return importOutput{}, newItemError("%s needs a displayName and a version", kindMCPProxy)
	}
	if in.EnvironmentID == uuid.Nil {
		return importOutput{}, newItemError("the organization has no environment in Agent Manager")
	}
	if err := checkNameVersion(i.mcp.artifactRepo.WithTx(tx), in, spec.DisplayName, spec.Version); err != nil {
		return importOutput{}, err
	}

	proxyID, mappingID, mappingHandle, err := i.mcp.importFromGateway(ctx, tx, in.OUID, in.EnvironmentID, doc, in.Record)
	if err != nil {
		return importOutput{}, err
	}
	// Storing the endpoint sealed the credential in place, so the content carries only its reference.
	content, err := json.Marshal(doc)
	if err != nil {
		return importOutput{}, fmt.Errorf("failed to encode MCP proxy content: %w", err)
	}
	return importOutput{
		ArtifactID: &proxyID, DeployedArtifactID: &mappingID, DeployedKind: gwmodels.KindMCPMapping,
		DeployedHandle: mappingHandle, Content: content,
	}, nil
}

// remove deletes the binding's artifact the gateway removed; the proxy, its endpoint and its record stay.
func (i *mcpImporter) remove(ctx context.Context, tx *gorm.DB, in importInput) error {
	if in.Record.DeployedArtifactID == nil {
		return nil
	}
	return i.mcp.removeImportedDeployment(ctx, tx, in.OUID, *in.Record.DeployedArtifactID)
}
