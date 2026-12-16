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
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"log/slog"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// ListGatewayDeployments is the gateway's startup sync list: what it should hold, as it stored it. It only reads.
func (s *GatewayInternalAPIService) ListGatewayDeployments(ctx context.Context, ouID, gatewayID string) ([]gwmodels.ControlPlaneDeployment, error) {
	rows, err := s.deploymentRepo.ListForGatewaySync(ctx, ouID, gatewayID)
	if err != nil {
		return nil, err
	}
	deployments := make([]gwmodels.ControlPlaneDeployment, 0, len(rows))
	for _, row := range rows {
		kind, artifactID, ok := s.artifacts.GatewayArtifact(row.ArtifactRef)
		if !ok {
			slog.Warn("GatewayInternalAPIService: skipping a gateway deployment of a kind the gateway doesn't sync",
				"artifactUUID", row.ArtifactUUID, "kind", row.Kind, "gatewayID", gatewayID)
			continue
		}
		deployedAt := row.DeployedAt.UTC()
		deployments = append(deployments, gwmodels.ControlPlaneDeployment{
			ArtifactID:   artifactID,
			DeploymentID: row.DeploymentID,
			Kind:         kind,
			State:        row.State,
			DeployedAt:   deployedAt,
			Etag:         syncEtag(artifactID, row.DeploymentID, deployedAt),
		})
	}
	return deployments, nil
}

// syncEtag is a deterministic UUIDv7: deployedAt's milliseconds, then bits hashed from the artifact and deployment
// ids. The gateway uses it as the correlation id of what it applies, which is also its own event id, deduplicated
// per gateway. Hashing the artifact id too keeps undeployed entries, which all list an empty deployment id, apart.
func syncEtag(artifactID, deploymentID string, deployedAt time.Time) string {
	hash := sha256.Sum256([]byte(artifactID + "/" + deploymentID))
	var b [16]byte
	ms := uint64(deployedAt.UnixMilli())
	binary.BigEndian.PutUint16(b[0:2], uint16(ms>>32))
	binary.BigEndian.PutUint32(b[2:6], uint32(ms))
	copy(b[6:], hash[:10])
	b[6] = (b[6] & 0x0F) | 0x70 // version 7
	b[8] = (b[8] & 0x3F) | 0x80 // RFC 9562 variant
	return uuid.UUID(b).String()
}

// FetchDeploymentBatch returns the gateway's deployments among deploymentIDs, with secrets resolved as the single pull
// resolves them. An id that isn't one of this gateway's deployments is skipped, and so is a deployment whose secrets
// can't be resolved, so one bad deployment doesn't fail the gateway's whole batch.
func (s *GatewayInternalAPIService) FetchDeploymentBatch(
	ctx context.Context, ouID, gatewayID string, deploymentIDs []string,
) ([]gwutil.BatchDeployment, error) {
	ids := make([]uuid.UUID, 0, len(deploymentIDs))
	for _, id := range deploymentIDs {
		if parsed, err := uuid.Parse(id); err == nil {
			ids = append(ids, parsed)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	contents, err := s.deploymentRepo.ListContentForGateway(ctx, ouID, gatewayID, ids)
	if err != nil {
		return nil, err
	}
	replace := s.secretReplacerFor(ctx, ouID, gatewayID)
	batch := make([]gwutil.BatchDeployment, 0, len(contents))
	for _, c := range contents {
		kind, artifactID, ok := s.artifacts.GatewayArtifact(c.ArtifactRef)
		if !ok {
			continue
		}
		resolved, err := s.resolveSecretsFor(ctx, ouID, kind, c.ArtifactUUID, string(c.Content), replace)
		if err != nil {
			slog.Error("GatewayInternalAPIService: leaving a deployment out of the gateway's batch: its secrets can't be resolved",
				"deploymentID", c.DeploymentID, "artifactUUID", c.ArtifactUUID, "gatewayID", gatewayID, "error", err)
			continue
		}
		batch = append(batch, gwutil.BatchDeployment{
			DeploymentID: c.DeploymentID.String(), Kind: kind, ArtifactID: artifactID, Content: []byte(resolved),
		})
	}
	return batch, nil
}

// resolveSecretsFor reads the organization's secrets a deployment's YAML refers to, by the kind the gateway knows
// the artifact as. An LLM provider's deployment holds its gateway config only: it gets the provider's current
// upstream, with its credential, from the core.
func (s *GatewayInternalAPIService) resolveSecretsFor(
	ctx context.Context, ouID, gatewayKind string, artifactUUID uuid.UUID, content string, replace secretReplacer,
) (string, error) {
	switch gatewayKind {
	case gwmodels.KindLLMProvider:
		return s.completeLLMProvider(ctx, ouID, artifactUUID, content, replace)
	case gwmodels.KindLLMProxy:
		return resolveSecretsInYAML(content, "provider.auth", replace)
	case kindMCPProxy:
		return s.completeMCPProxy(ctx, ouID, artifactUUID, content, replace)
	default:
		return resolveAllSecretsInYAML(content, replace)
	}
}

// completeMCPProxy fills the deployment of an MCP proxy that fronts an MCP server with the server's current
// upstream and credential, read from the core; the core records the credential read. A project proxy's binding
// fronts no server: its deployment carries its own upstream.
func (s *GatewayInternalAPIService) completeMCPProxy(ctx context.Context, ouID string, artifactUUID uuid.UUID, content string, replace secretReplacer) (string, error) {
	serverID, err := gwrepo.MCPServerOfArtifact(ctx, s.db, ouID, artifactUUID)
	if err != nil {
		return "", fmt.Errorf("failed to find the MCP server of MCP proxy artifact %s: %w", artifactUUID, err)
	}
	if serverID == "" {
		return resolveAllSecretsInYAML(content, replace)
	}
	server, err := s.infraResourceMgr.GetMCPServerByID(ctx, ouID, serverID)
	if err != nil {
		return "", fmt.Errorf("failed to read MCP server %s: %w", serverID, err)
	}
	credential := ""
	if !server.Upstream.Credential.IsZero() {
		if credential, err = replace(coreSecret(server.Upstream.Credential)); err != nil {
			return "", fmt.Errorf("failed to read the credential of MCP server %s: %w", serverID, err)
		}
	}
	return completeMCPProxyDeployment(content, server, credential)
}

// completeLLMProvider fills an LLM provider's deployment with the provider's current upstream and credential, read
// from the core; the core records the credential read.
func (s *GatewayInternalAPIService) completeLLMProvider(ctx context.Context, ouID string, providerID uuid.UUID, content string, replace secretReplacer) (string, error) {
	cp, err := s.infraResourceMgr.GetLLMProviderByID(ctx, ouID, providerID.String())
	if err != nil {
		return "", fmt.Errorf("failed to read LLM provider %s: %w", providerID, err)
	}
	credential := ""
	if cp.Main != nil && !cp.Main.Credential.IsZero() {
		if credential, err = replace(coreSecret(cp.Main.Credential)); err != nil {
			return "", fmt.Errorf("failed to read the credential of LLM provider %s: %w", providerID, err)
		}
	}
	return completeLLMProviderDeployment(content, cp, credential)
}

// CheckArtifactsExist answers, for each id the gateway asks about, whether the artifact still exists in the org,
// whatever it is deployed to. An id may be an artifact UUID or an LLM proxy handle. The gateway keeps an artifact
// that exists, so an artifact with no deployment keeps its keys there.
func (s *GatewayInternalAPIService) CheckArtifactsExist(ctx context.Context, ouID string, artifactIDs []string) ([]gwmodels.ArtifactExistence, error) {
	var uuids []uuid.UUID
	for _, id := range artifactIDs {
		if parsed, err := uuid.Parse(id); err == nil {
			uuids = append(uuids, parsed)
		}
	}
	existing, err := s.artifactRepo.ListExisting(ctx, ouID, uuids, artifactIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to check artifacts: %w", err)
	}
	byUUID := make(map[uuid.UUID]bool, len(existing))
	byProxyHandle := make(map[string]bool, len(existing))
	for _, ref := range existing {
		byUUID[ref.ArtifactUUID] = true
		if ref.Kind == gwmodels.KindLLMProxy {
			byProxyHandle[ref.Handle] = true
		}
	}
	answers := make([]gwmodels.ArtifactExistence, 0, len(artifactIDs))
	for _, id := range artifactIDs {
		parsed, err := uuid.Parse(id)
		exists := byProxyHandle[id] || (err == nil && byUUID[parsed])
		answers = append(answers, gwmodels.ArtifactExistence{ArtifactID: id, Exists: exists})
	}
	return answers, nil
}
