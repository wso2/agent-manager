// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package services

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/client"
	"github.com/wso2/agent-manager/agent-manager-service/clients/secretmanagersvc"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/logger"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// SystemManagedConfigRef identifies one agent configuration that injects
// system-managed env vars into an environment. ListSystemManagedEnvVarKeys
// flattens every configuration into a single set of variable names, which is
// all its callers need but leaves an error message unable to say what kind of
// configuration those names came from; this keeps the identity instead.
type SystemManagedConfigRef struct {
	Name   string
	TypeID uint
}

// AgentConfigurationService interface defines agent configuration business logic
type AgentConfigurationService interface {
	Create(ctx context.Context, ouID, projectName, agentID string,
		req models.CreateAgentModelConfigRequest, createdBy string) (*models.AgentModelConfigResponse, error)
	ValidateProvidersInCatalog(ctx context.Context, ouID string, providerHandles []string) error
	// ListOrgAgentLLMProviders returns the LLM providers every agent in the organization is
	// configured with, per environment.
	ListOrgAgentLLMProviders(ctx context.Context, ouID string) ([]repositories.AgentEnvironmentResource, error)
	// ListOrgAgentMCPServers returns the MCP proxies every agent in the organization is
	// configured with, per environment.
	ListOrgAgentMCPServers(ctx context.Context, ouID string) ([]repositories.AgentEnvironmentResource, error)
	// ListAgentEnvironmentResources returns, keyed by environment UUID, the LLM configurations
	// (each with its provider and guardrails) and MCP servers (with their tools) of one agent.
	// The caller matches the keys to the environments it already read.
	ListAgentEnvironmentResources(ctx context.Context, ouID, projectName, agentName string) (map[string]*models.AgentEnvironmentResources, error)
	// ProviderEnvironments returns, in org order, the environments where the agent can use the LLM
	// provider: those where the provider is placed on a gateway this kind of agent may use. It is the
	// check Create makes per environment, so a create mapped to these environments passes it.
	ProviderEnvironments(ctx context.Context, ouID, projectName, agentID, providerHandle string) ([]string, error)
	ValidateMCPProxiesInCatalog(ctx context.Context, ouID, projectName string, proxyHandles []string) error
	Get(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string) (*models.AgentModelConfigResponse, error)
	GetMCP(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string) (*models.AgentModelConfigResponse, error)
	GetByAgent(ctx context.Context, agentID, ouID string) (*models.AgentModelConfigResponse, error)
	List(ctx context.Context, ouID, projectName, agentName string, limit, offset int) (*models.AgentModelConfigListResponse, error)
	ListByType(ctx context.Context, ouID, projectName, agentName string, typeID uint, limit, offset int) (*models.AgentModelConfigListResponse, error)
	ListMCP(ctx context.Context, ouID, projectName, agentName string, limit, offset int) (*models.AgentModelConfigListResponse, error)
	Update(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string,
		req models.UpdateAgentModelConfigRequest) (*models.AgentModelConfigResponse, error)
	UpdateMCP(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string,
		req models.UpdateAgentModelConfigRequest) (*models.AgentModelConfigResponse, error)
	Delete(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string) error
	DeleteMCP(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string) error
	// DeleteForAgentDeletion removes all external proxy resources for a single LLM config during
	// agent deletion. It skips OC Component/Workload/ReleaseBinding env-var patching and
	// SecretReference CR deletion because the component itself is being torn down. isExternalAgent
	// must be resolved once by the caller to avoid a GetComponent call per config.
	DeleteForAgentDeletion(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string, isExternalAgent bool) error
	// ListAgentLLMConfigSecretReferences returns the set of SecretReference names persisted in the
	// DB for all LLM configurations of this agent in the given environment. Used during deploy to
	// identify which component env var secretRefs are system-managed (LLM config) vs user-provided.
	ListAgentLLMConfigSecretReferences(ctx context.Context, agentID, ouID, environmentName string) (map[string]struct{}, error)
	// ListSystemManagedEnvVarKeys returns the set of env var keys that are system-managed
	// (i.e. injected by agent LLM/MCP configurations) for the given agent and environment.
	// Used during promote to strip these keys from inherited workload overrides.
	ListSystemManagedEnvVarKeys(ctx context.Context, agentID, ouID, projectName, environmentName string) (map[string]bool, error)
	// ListSystemManagedConfigs returns the agent's configurations that have system-managed
	// env vars in the given environment, by name and type. Promote calls it only once it has
	// already decided to refuse, to say which configurations the target environment is
	// missing rather than describing them all as LLM configuration.
	ListSystemManagedConfigs(ctx context.Context, agentID, ouID, projectName, environmentName string) ([]SystemManagedConfigRef, error)
	// BuildSystemManagedEnvVarsFromConfig constructs system-managed env vars for a given
	// agent and environment from all DB configs. Used during promotion when the target
	// environment's ReleaseBinding doesn't have these vars yet.
	BuildSystemManagedEnvVarsFromConfig(ctx context.Context, agentID, ouID, projectName, environmentName string) ([]client.EnvVar, error)

	// ReconcileMCPBindingsForProxy binds agents to this MCP proxy in environments that
	// have become deployable since their connection was configured — an agent promoted
	// into an environment before the proxy had an endpoint there has its MCP env vars
	// injected but empty, and nothing else ever revisits that binding. Called after an
	// MCP proxy update, whose endpoint changes are what make an environment deployable.
	ReconcileMCPBindingsForProxy(ctx context.Context, ouID, proxyHandle string) error

	// ReconcileMCPBindingsForEnvironment reconciles every MCP proxy with an endpoint bound
	// to this environment. Deployability also flips on gateway topology — mapping the first
	// egress gateway to an environment makes every proxy bound there deployable — and that
	// path has no proxy update to hang a reconcile off.
	ReconcileMCPBindingsForEnvironment(ctx context.Context, ouID string, envUUID uuid.UUID) error

	// ReconcileMCPBindingsForAgentEnvironment binds every MCP connection of one agent in
	// one environment. For callers that know the agent and environment but not the proxy —
	// promotion, which self-heals a target environment before judging it.
	ReconcileMCPBindingsForAgentEnvironment(ctx context.Context, agentID, ouID, projectName, environmentName string) error

	// ListUnresolvedMCPBindings returns the names of the agent's MCP connections that are
	// configured for this environment but resolve to no proxy URL, so their injected
	// URL/API-key variables are empty. Used by promote to refuse a promotion that would
	// silently carry a working connection into an environment where it is dead.
	ListUnresolvedMCPBindings(ctx context.Context, agentID, ouID, projectName, environmentName string) (map[string]struct{}, error)

	// CleanupEnvironmentMCPArtifacts tears down all MCP-proxy data tied to a deleted
	// environment: every agent-scoped mapping/deployment/artifact/secret/key/env-var row
	// for that env, plus the environment's block in every org-level MCP proxy blueprint.
	// Best-effort: aggregates errors, never rolls back the environment deletion.
	CleanupEnvironmentMCPArtifacts(ctx context.Context, ouID string, envUUID uuid.UUID, envName string) error

	// MCP config API keys — the per-config, per-environment API key an external
	// agent uses to call its MCP server through the gateway. Keyed by the env
	// mapping artifact (not the shared source MCP proxy). Only one key is managed
	// per mapping from the console.
	ListMCPConfigAPIKeys(ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string) (*models.ListAPIKeysResponse, error)
	CreateMCPConfigAPIKey(ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string, req *models.CreateAPIKeyRequest) (*models.CreateAPIKeyResponse, error)
	RotateMCPConfigAPIKey(ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName, keyName string, req *models.RotateAPIKeyRequest) (*models.CreateAPIKeyResponse, error)
	RevokeMCPConfigAPIKey(ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName, keyName string) error

	// LLM config API keys — the per-config, per-environment API key an external
	// agent uses to call its LLM provider through the gateway. Resolved from the
	// config + environment to the backing LLM proxy server-side (the frontend
	// does not need to know the proxy handle).
	ListLLMConfigAPIKeys(ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string) (*models.ListAPIKeysResponse, error)
	CreateLLMConfigAPIKey(ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string, req *models.CreateAPIKeyRequest) (*models.CreateAPIKeyResponse, error)
	RotateLLMConfigAPIKey(ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName, keyName string, req *models.RotateAPIKeyRequest) (*models.CreateAPIKeyResponse, error)
	RevokeLLMConfigAPIKey(ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName, keyName string) error
}

type EnvConfigTemplate struct {
	Key             string `json:"key"`
	Name            string `json:"name"`
	IsSecret        bool   `json:"isSecret"`
	Value           string `json:"value"`
	SecretReference string `json:"secretReference"`
}

type agentConfigurationService struct {
	db                        *gorm.DB
	agentConfigRepo           repositories.AgentConfigurationRepository
	envMappingRepo            repositories.EnvAgentModelMappingRepository
	envMCPMappingRepo         repositories.EnvAgentMCPMappingRepository
	envVariableRepo           repositories.AgentEnvConfigVariableRepository
	llmProviderRepo           repositories.LLMProviderRepository
	mcpProxyRepo              repositories.MCPProxyRepository
	gatewayRepo               repositories.GatewayRepository
	llmProxyService           *LLMProxyService
	mcpProxyService           *MCPProxyService
	llmProxyDeploymentService *LLMProxyDeploymentService
	llmProxyAPIKeyService     *LLMProxyAPIKeyService
	apiKeyBroadcaster         *apiKeyBroadcaster
	llmProviderAPIKeyService  *LLMProviderAPIKeyService
	aiApplicationService      *AIApplicationService
	infraResourceManager      InfraResourceManager
	ocClient                  client.OpenChoreoClient
	agentIdentityInjection    AgentIdentityInjectionService
	logger                    *slog.Logger
	secretClient              secretmanagersvc.SecretManagementClient
	encryptionKey             []byte
}

// rollbackResource tracks a proxy, its deployment, and API keys for cleanup
type rollbackResource struct {
	proxyHandle       string
	deploymentID      uuid.UUID
	proxyAPIKeyID     string                           // API key created for the proxy
	providerAPIKeyID  string                           // API key name created for the provider
	providerUUID      string                           // UUID of the provider (needed to revoke the provider API key)
	mappingID         uint                             // ID of the env mapping to revert (HIGH-4, Scenario A only)
	oldProxyUUID      uuid.UUID                        // old proxy UUID to restore in the mapping on rollback (HIGH-4, Scenario A only)
	providerSecretLoc *secretmanagersvc.SecretLocation // Location for provider API key secret
	proxySecretLoc    *secretmanagersvc.SecretLocation // Location for proxy API key secret
	secretRefName     string                           // Name of the SecretReference CR to delete on rollback (internal agents only)
	gatewayID         string                           // Gateway hosting deploymentID — required to undeploy before delete
	// AI application rollback fields — only set when EnsureAndBind created a new app.
	createdNewApp  bool
	appAgentID     string
	appProjectName string
	appEnvName     string
	appEnvUUID     uuid.UUID
	// Set only by processEnvProxyUpdate (Scenario B): the proxy already existed
	// before this operation, so a later failure must restore its prior
	// configuration instead of deleting it outright.
	priorProxyConfig *models.LLMProxy
	// restoreDeploymentID is the deployment the proxy was on before a Scenario-B
	// redeploy (Scenario B only). The redeploy pointed the deployment_status row
	// at the new deployment, and the rollback points it back.
	restoreDeploymentID uuid.UUID
	// supersededDeploymentID is the deployment a Scenario-B redeploy created; the
	// rollback deletes it once restoreDeploymentID is current again.
	supersededDeploymentID uuid.UUID
}

// pendingAppBinding captures the arguments for a deferred AIApplication
// EnsureAndBind call. Binding is deferred until every environment in a
// create/update request has otherwise succeeded — see flushPendingAppBindings —
// so a later environment's failure never needs to restore a gateway-side
// key binding that an earlier, now-rolled-back environment already changed.
type pendingAppBinding struct {
	ouID, projectName, agentID, envName string
	envUUID                             uuid.UUID
	appHandle, appName                  string
}

// flushPendingAppBindings executes deferred EnsureAndBind calls once every
// environment in the request has otherwise succeeded. If a bind fails partway
// through, the AI applications newly created by the binds that already
// succeeded are appended to rollbackResources so the caller's rollback also
// tears them down alongside everything else created by this request.
func (s *agentConfigurationService) flushPendingAppBindings(
	ctx context.Context, pending []pendingAppBinding, rollbackResources *[]rollbackResource,
) error {
	for _, p := range pending {
		_, created, err := s.aiApplicationService.EnsureAndBind(
			ctx, p.ouID, p.projectName, p.agentID, p.envName, p.appHandle, p.appName,
		)
		// Checked before err: a failed bind can still have created the application.
		if created {
			*rollbackResources = append(*rollbackResources, rollbackResource{
				createdNewApp:  true,
				appAgentID:     p.agentID,
				appProjectName: p.projectName,
				appEnvName:     p.envName,
				appEnvUUID:     p.envUUID,
			})
		}
		if err != nil {
			return fmt.Errorf("failed to bind API keys for environment %s: %w", p.envName, err)
		}
	}
	return nil
}

// nonK8sNameChar matches any character not valid in a Kubernetes resource name segment.
var nonK8sNameChar = regexp.MustCompile(`[^a-z0-9-]`)

// multiHyphenRe matches two or more consecutive hyphens.
var multiHyphenRe = regexp.MustCompile(`-{2,}`)

// sanitizeForK8sName converts a string to a valid Kubernetes resource name segment.
// It lowercases the input, replaces spaces and underscores with hyphens, strips
// remaining invalid characters, collapses consecutive hyphens, trims leading/trailing
// hyphens, and caps the result at 63 characters.
func sanitizeForK8sName(s string) string {
	s = strings.ToLower(s)
	s = strings.NewReplacer(" ", "-", "_", "-").Replace(s)
	s = nonK8sNameChar.ReplaceAllString(s, "")
	s = multiHyphenRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 63 {
		s = strings.TrimRight(s[:63], "-")
	}
	return s
}

const proxyNamePrefixMaxLen = 10

// agentConfigListAll disables the row cap on the per-agent configuration listing used when
// rebuilding or auditing an agent's system-managed env vars: a truncated listing there
// silently drops bindings from promotion and from the unresolved-binding audit. GORM omits
// the LIMIT clause for a negative value.
const agentConfigListAll = -1

// agentAppIdentifier builds a stable, collision-resistant handle for the per-agent-per-env
// AIApplication. Format: "<agentPrefix>-<16-hex-chars>".
func agentAppIdentifier(projectName, agentID, envName string) string {
	raw := fmt.Sprintf("%s/%s/%s", projectName, agentID, envName)
	hash := sha256.Sum256([]byte(raw))
	hashSuffix := hex.EncodeToString(hash[:8])
	prefix := sanitizeForK8sName(agentID)
	if len(prefix) > proxyNamePrefixMaxLen {
		prefix = prefix[:proxyNamePrefixMaxLen]
	}
	return fmt.Sprintf("%s-%s", prefix, hashSuffix)
}

// scopedProxyIdentifier builds a deterministic, collision-resistant identifier
// from the config name and a hash of all scoping segments (project, agent, config, env).
// Format: "<configPrefix>-<16-hex-chars>" where configPrefix is the first 10 chars
// of the sanitized config name.
func scopedProxyIdentifier(projectName, agentName, configName, envName string) string {
	return hashSuffixedName(configName, fmt.Sprintf("%s/%s/%s/%s", projectName, agentName, configName, envName))
}

// mcpMappingProxyName builds the artifact handle/name and deployed proxy name for an
// agent-scoped MCP proxy mapping. It mirrors the LLM proxy naming scheme exactly:
// "<scopedID>-proxy", where scopedID is scopedProxyIdentifier(project, agent, config, env).
// Handle and name are identical, matching how LLM proxies derive both from the same value.
func mcpMappingProxyName(projectName, agentID, configName, envName string) string {
	return fmt.Sprintf("%s-proxy", scopedProxyIdentifier(projectName, agentID, configName, envName))
}

// ensureExternalAgentForAPIKey gates the user-managed API key flows
// (create/rotate/revoke) for a config-scoped proxy. These keys are only
// user-managed for external agents (see placementPolicy.apiKeyPurpose); managed/internal
// agents have the platform inject console-managed keys, so user-driven actions must
// not proceed. When the agent backing the config is not external it returns
// utils.ErrAgentConfigNotExternal, which the controller maps to a 403. The check
// fails closed: if the agent type cannot be resolved the underlying error is
// returned and the action is rejected.
func (s *agentConfigurationService) ensureExternalAgentForAPIKey(ctx context.Context, ouID, projectName, agentName string) error {
	agent, err := s.ocClient.GetComponent(ctx, ouID, projectName, agentName)
	if err != nil {
		if errors.Is(err, utils.ErrAgentNotFound) {
			return utils.ErrAgentConfigNotFound
		}
		return fmt.Errorf("failed to determine agent type: %w", err)
	}
	if agent.Provisioning.Type != string(utils.ExternalAgent) {
		return utils.ErrAgentConfigNotExternal
	}
	return nil
}

// ensureURLScheme returns the host as an absolute URL, defaulting scheme-less
// hosts to https. Gateways may be registered with bare vhosts.
func ensureURLScheme(host string) string {
	if strings.Contains(host, "://") {
		return host
	}
	return "https://" + host
}

// buildPublicProxyURL constructs the proxy base URL from the gateway's public vhost and
// an optional context path. This is the address for callers outside the cluster, and for
// MCP, whose URL doubles as the identity resource identifier. Platform-hosted agents get
// buildInternalProxyURL instead — they reach the gateway in-cluster.
func buildPublicProxyURL(gateway *models.Gateway, contextPath *string) string {
	base := ensureURLScheme(gateway.Vhost)
	if contextPath != nil {
		return fmt.Sprintf("%s%s", base, *contextPath)
	}
	return base
}

// errGatewayRuntimeURLUnregistered means the gateway has no in-cluster address recorded, so
// no internal caller can reach it. Falling back to the public vhost would hairpin the caller
// out through an ingress its NetworkPolicy denies, so this fails closed unless the deployment
// opts into the fallback (config.GatewayPublicVhostFallback).
var errGatewayRuntimeURLUnregistered = errors.New("gateway has no runtimeUrl registered")

// buildInternalProxyURL constructs the proxy base URL from the gateway's in-cluster runtime
// address, for callers that run inside the cluster.
//
// A gateway with no runtimeUrl fails closed by default. When the deployment enables
// config.GatewayPublicVhostFallback (its gateways register a vhost only, as WSO2 Cloud's do),
// it falls back to the public vhost instead — the address the agent's MCP proxies already use.
func buildInternalProxyURL(gateway *models.Gateway, contextPath *string) (string, error) {
	base := strings.TrimSpace(gateway.RuntimeURL)
	if base == "" {
		if config.GetConfig().GatewayPublicVhostFallback {
			return buildPublicProxyURL(gateway, contextPath), nil
		}
		return "", fmt.Errorf("%w: %s", errGatewayRuntimeURLUnregistered, gateway.UUID)
	}
	if contextPath != nil {
		return fmt.Sprintf("%s%s", base, *contextPath), nil
	}
	return base, nil
}

// buildLLMEnvVars constructs the LLM env vars from the env config templates: the URL, the
// API key and, when the config has a "provider" template and the handle is known, the LLM
// provider's template handle (for example "openai" or "anthropic"). A config created before
// the provider variable existed has no such template, so it gets none.
func buildLLMEnvVars(templates []EnvConfigTemplate, proxyURL, secretRefName, providerHandle string) []client.EnvVar {
	var urlTemplate, apiKeyTemplate, providerTemplate EnvConfigTemplate
	for _, t := range templates {
		switch t.Key {
		case "url":
			urlTemplate = t
		case "apikey":
			apiKeyTemplate = t
		case "provider":
			providerTemplate = t
		}
	}
	envVars := []client.EnvVar{
		{Key: urlTemplate.Name, Value: proxyURL},
		{
			Key: apiKeyTemplate.Name,
			ValueFrom: &client.EnvVarValueFrom{
				SecretKeyRef: &client.SecretKeyRef{
					Name: secretRefName,
					Key:  secretmanagersvc.SecretKeyAPIKey,
				},
			},
		},
	}
	if providerTemplate.Name != "" && providerHandle != "" {
		envVars = append(envVars, client.EnvVar{Key: providerTemplate.Name, Value: providerHandle})
	}
	return envVars
}

// providerTemplateHandle returns the template handle (openai, anthropic, ...) of the LLM provider
// with the given UUID. Best-effort: the handle only feeds an informational env var, so a failed
// lookup is logged and yields "" (the variable is then left out) rather than failing the config
// operation that is already under way.
func (s *agentConfigurationService) providerTemplateHandle(providerUUID, ouID string) string {
	handle, err := s.lookupProviderTemplateHandle(providerUUID, ouID)
	if err != nil {
		s.logger.Warn("failed to resolve LLM provider template handle; omitting the provider env var",
			"providerUUID", providerUUID, "err", err)
		return ""
	}
	return handle
}

// lookupProviderTemplateHandle is providerTemplateHandle for a caller that must not drop the
// provider env var on a transient failure: a lookup error is returned, and only a provider that
// no longer exists yields "".
func (s *agentConfigurationService) lookupProviderTemplateHandle(providerUUID, ouID string) (string, error) {
	if providerUUID == "" {
		return "", nil
	}
	provider, err := s.llmProviderRepo.GetByUUID(providerUUID, ouID)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && provider == nil) {
		s.logger.Warn("LLM provider not found; omitting the provider env var", "providerUUID", providerUUID)
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("failed to resolve LLM provider %s: %w", providerUUID, err)
	}
	return strings.TrimSpace(provider.TemplateHandle), nil
}

// internalLLMEnvVars builds a platform-hosted agent's LLM env vars against the gateway's
// in-cluster address, the only one its pod can route to. Every LLM injection site goes
// through here so the choice of address is made once rather than re-decided per site.
// Its sibling buildMCPEnvVars still takes a plain URL: an MCP proxy's address is
// legitimately public, since it doubles as the OAuth resource identifier.
func internalLLMEnvVars(
	templates []EnvConfigTemplate, gateway *models.Gateway, contextPath *string, secretRefName, providerHandle string,
) ([]client.EnvVar, error) {
	proxyURL, err := buildInternalProxyURL(gateway, contextPath)
	if err != nil {
		return nil, err
	}
	return buildLLMEnvVars(templates, proxyURL, secretRefName, providerHandle), nil
}

func buildMCPEnvVars(templates []EnvConfigTemplate, proxyURL, secretRefName string) []client.EnvVar {
	var envVars []client.EnvVar
	for _, t := range templates {
		switch t.Key {
		case "url":
			envVars = append(envVars, client.EnvVar{Key: t.Name, Value: proxyURL})
		case "apikey":
			if secretRefName != "" {
				envVars = append(envVars, client.EnvVar{
					Key: t.Name,
					ValueFrom: &client.EnvVarValueFrom{
						SecretKeyRef: &client.SecretKeyRef{
							Name: secretRefName,
							Key:  secretmanagersvc.SecretKeyAPIKey,
						},
					},
				})
			}
		}
	}
	return envVars
}

// buildEmptyMCPEnvVars emits every env var template (url and apikey) with an empty
// string value. It is used for an environment the MCP proxy is not configured for, so
// the agent still has the variable names defined but blank. Unlike buildMCPEnvVars it
// never uses a SecretKeyRef — there is no secret for an unconfigured environment.
func buildEmptyMCPEnvVars(templates []EnvConfigTemplate) []client.EnvVar {
	envVars := make([]client.EnvVar, 0, len(templates))
	for _, t := range templates {
		envVars = append(envVars, client.EnvVar{Key: t.Name, Value: ""})
	}
	return envVars
}

// mcpProxyServingBase is the fully normalized public base the gateway actually
// serves the proxy on: the proxy's own vhost override when set (the deployment
// spec forwards it), else the gateway's vhost. Bare hosts default to https and
// any trailing slash is dropped.
func mcpProxyServingBase(gateway *models.Gateway, override *string) string {
	base := gateway.Vhost
	if override != nil {
		if host := strings.TrimSpace(*override); host != "" {
			base = host
		}
	}
	return strings.TrimRight(ensureURLScheme(strings.TrimSpace(base)), "/")
}

// buildMCPProxyURL constructs the MCP proxy URL from the serving base and the
// proxy's optional context path, appending the "/mcp" route.
func buildMCPProxyURL(gateway *models.Gateway, cfg models.MCPProxyConfig) string {
	path := "/mcp"
	if cfg.Context != nil {
		if trimmed := strings.TrimSpace(*cfg.Context); trimmed != "" {
			path = strings.TrimRight(trimmed, "/") + "/mcp"
		}
	}
	return mcpProxyServingBase(gateway, cfg.Vhost) + path
}

// mcpProxyAPIKeySecurityEnabled reports whether the source MCP proxy requires API
// key security for the given environment. When it returns false, agent mappings
// derived from the proxy are deployed without minting a gateway key, binding an app
// key, or injecting the apikey env var — mirroring how an LLM provider with security
// disabled yields proxies with no API key wired in the gateway. Security is stored
// per-environment on the blueprint, so the environment UUID selects the block.
func mcpProxyAPIKeySecurityEnabled(proxy *models.MCPProxy, envID string) bool {
	security := mcpProxySecurityForEnv(proxy, envID)
	if security == nil || !isBoolTrue(security.Enabled) {
		return false
	}
	return security.APIKey != nil && isBoolTrue(security.APIKey.Enabled)
}

// providerProxyAPIKeySecurity returns the parameter name and location ("header" or
// "query") agents should send their credential in when calling a proxy provisioned in
// front of this provider. It follows what the provider itself is configured with, so
// the name and location an admin sets on the provider are what their agents use rather
// than a platform-only default — including when the provider reads its own key from
// the query string, which a plain header-name lookup would otherwise collapse to a
// header-based default and lose entirely.
func providerProxyAPIKeySecurity(provider *models.LLMProvider) (name, in string) {
	if provider == nil {
		return models.DefaultLLMProxyAPIKeyHeader, "header"
	}
	return provider.Configuration.Security.APIKeyNameAndLocation(models.DefaultLLMProxyAPIKeyHeader)
}

// newProxyIngressSecurity builds a proxy's ingress security from its provider: name,
// location, and whether a credential is required at all. The requirement used to be
// hardcoded on, so a provider set to None still produced a proxy demanding API-Key.
// Name and location are kept when off, so re-enabling restores what was configured.
func newProxyIngressSecurity(provider *models.LLMProvider) *models.SecurityConfig {
	var providerSecurity *models.SecurityConfig
	if provider != nil {
		providerSecurity = provider.Configuration.Security
	}
	required := providerSecurity.RequiresAPIKey()
	ingressName, ingressIn := providerProxyAPIKeySecurity(provider)
	return &models.SecurityConfig{
		Enabled: &required,
		APIKey: &models.APIKeySecurity{
			Enabled: &required,
			Key:     ingressName,
			In:      ingressIn,
		},
	}
}

// llmProxyAPIKeySecurity returns the parameter name and location ("header" or "query")
// the agent must send its credential in when calling the given LLM proxy, or ("", "")
// when the proxy doesn't actually require one — api-key auth was never configured, or
// is explicitly turned off. Unlike a plain header-name lookup, it never fabricates a
// name for a proxy that doesn't need one (an unsecured proxy must not be reported as
// requiring a credential), and it never discards a query-based proxy's real parameter
// name just because the location isn't "header". Unlike an MCP proxy, an LLM proxy
// stores its security config on the proxy itself rather than per bound environment.
func llmProxyAPIKeySecurity(proxy *models.LLMProxy) (name, in string) {
	if proxy == nil || !isAPIKeyAuthEnabled(proxy.Configuration.Security) {
		return "", ""
	}
	return proxy.Configuration.Security.APIKeyNameAndLocation(models.DefaultLLMProxyAPIKeyHeader)
}

func mcpProxyAPIKeyHeaderName(proxy *models.MCPProxy, envID string) string {
	security := mcpProxySecurityForEnv(proxy, envID)
	if security == nil || security.APIKey == nil {
		return "X-API-Key"
	}
	header := strings.TrimSpace(security.APIKey.Key)
	if header == "" {
		return "X-API-Key"
	}
	return header
}

// mcpProxySecurityForEnv returns the security config from the endpoint bound to the given
// environment, or nil when the proxy has no endpoint bound to that environment.
func mcpProxySecurityForEnv(proxy *models.MCPProxy, envID string) *models.SecurityConfig {
	endpoint, _ := resolveMCPEndpointForEnv(proxy, envID)
	if endpoint == nil {
		return nil
	}
	return endpoint.Configuration.Security
}

// mcpProxyEnvArtifactUUID returns the stable per-environment gateway artifact UUID for the
// given environment from the endpoint→environment binding, or uuid.Nil when the proxy has
// no endpoint bound to that environment. This UUID is the gateway-facing apiID that
// per-agent inbound API keys are minted against, so the gateway validates them against the
// single shared artifact the endpoint deployed for that environment.
func mcpProxyEnvArtifactUUID(proxy *models.MCPProxy, envID string) uuid.UUID {
	_, ee := resolveMCPEndpointForEnv(proxy, envID)
	if ee == nil {
		return uuid.Nil
	}
	return ee.ArtifactUUID
}

// resolveMCPMappingAPIID resolves the shared per-environment artifact UUID that a mapping's
// inbound API key must target on the gateway (the apiID). It prefers the mapping's preloaded
// source proxy and falls back to loading the proxy by UUID.
func (s *agentConfigurationService) resolveMCPMappingAPIID(ctx context.Context, mapping *models.EnvAgentMCPMapping, ouID string) uuid.UUID {
	if id := mcpProxyEnvArtifactUUID(mapping.MCPProxy, mapping.EnvironmentUUID.String()); id != uuid.Nil {
		return id
	}
	if s.mcpProxyRepo != nil && mapping.MCPProxyUUID != uuid.Nil {
		if proxy, err := s.mcpProxyRepo.GetByUUID(ctx, mapping.MCPProxyUUID.String(), ouID); err == nil {
			return mcpProxyEnvArtifactUUID(proxy, mapping.EnvironmentUUID.String())
		}
	}
	return uuid.Nil
}

// createMCPMappingAPIKey mints a per-agent inbound API key. apiID is the shared
// per-environment proxy artifact the gateway validates the key against; storageUUID is the
// per-agent key-holder artifact under which the key is persisted and later listed/revoked.
// Keeping them distinct lets many agents share one gateway artifact while retaining
// per-agent key issuance and revocation.
//
// The key is a live gateway credential, so it is audited fail-closed like an LLM proxy
// key: no intent record, no key. config and envName name the key's owner in the record.
func (s *agentConfigurationService) createMCPMappingAPIKey(ctx context.Context, ouID string, config *models.AgentConfiguration, envName string,
	apiID, storageUUID uuid.UUID, keyName string,
) (*models.CreateAPIKeyResponse, error) {
	if s.apiKeyBroadcaster == nil {
		return nil, fmt.Errorf("API key service is not configured")
	}
	if apiID == uuid.Nil {
		return nil, fmt.Errorf("MCP proxy shared artifact not found")
	}
	attempt, err := beginAPIKeyAudit(ctx, audit.ActionAPIKeyCreate, mcpMappingAPIKeyAuditTarget(ouID, config, envName, keyName))
	if err != nil {
		return nil, unrecordedMCPKeyChange(err)
	}
	resp, err := s.apiKeyBroadcaster.broadcastCreate(ctx, ouID, apiID.String(), storageUUID.String(), &models.CreateAPIKeyRequest{
		Name: keyName,
	})
	attempt.Complete(ctx, err)
	return resp, err
}

// revokeMCPMappingAPIKey revokes a per-agent inbound API key, audited fail-closed like its
// creation. When the shared artifact can no longer be resolved (apiID is uuid.Nil) no
// gateway is told and only the stored key row is deleted; that still ends the key's life in
// Agent Manager, so it is recorded too, with a gatewayCount of 0 to tell it apart.
func (s *agentConfigurationService) revokeMCPMappingAPIKey(ctx context.Context, ouID string, config *models.AgentConfiguration, envName string,
	apiID, storageUUID uuid.UUID, keyName string,
) error {
	if s.apiKeyBroadcaster == nil {
		return fmt.Errorf("API key service is not configured")
	}
	target := mcpMappingAPIKeyAuditTarget(ouID, config, envName, keyName)
	if apiID == uuid.Nil {
		if s.apiKeyBroadcaster.apiKeyRepo == nil {
			return nil
		}
		attempt, err := beginAPIKeyAudit(ctx, audit.ActionAPIKeyRevoke, target, audit.Detail("gatewayCount", 0))
		if err != nil {
			return unrecordedMCPKeyChange(err)
		}
		err = s.apiKeyBroadcaster.apiKeyRepo.Delete(storageUUID.String(), keyName)
		attempt.Complete(ctx, err)
		return err
	}
	attempt, err := beginAPIKeyAudit(ctx, audit.ActionAPIKeyRevoke, target)
	if err != nil {
		return unrecordedMCPKeyChange(err)
	}
	err = s.apiKeyBroadcaster.broadcastRevoke(ctx, ouID, apiID.String(), storageUUID.String(), keyName)
	attempt.Complete(ctx, err)
	return err
}

// unrecordedMCPKeyChange marks a refused key change with audit.ErrRecorderUnavailable, whatever
// the recorder reported, so callers can tell a refusal apart from a gateway failure.
func unrecordedMCPKeyChange(err error) error {
	if errors.Is(err, audit.ErrRecorderUnavailable) {
		return err
	}
	return fmt.Errorf("%w: %w", audit.ErrRecorderUnavailable, err)
}

// mcpMappingAPIKeyAuditTarget names a per-agent MCP key by its owning config, project and
// environment. Names and IDs only: the key value never reaches the record.
func mcpMappingAPIKeyAuditTarget(ouID string, config *models.AgentConfiguration, envName, keyName string) apiKeyAuditTarget {
	return apiKeyAuditTarget{
		OUID:        ouID,
		OwnerType:   audit.APIKeyOwnerMCPConfig,
		OwnerID:     config.UUID.String(),
		OwnerName:   config.Name,
		KeyName:     keyName,
		Project:     config.ProjectName,
		Environment: envName,
	}
}

func mcpMappingScopedID(config *models.AgentConfiguration, envName string) string {
	return scopedProxyIdentifier(config.ProjectName, config.AgentID, config.Name, envName)
}

func mcpMappingAPIKeyName(config *models.AgentConfiguration, envName string) string {
	return fmt.Sprintf("%s-key", mcpMappingScopedID(config, envName))
}

func mcpMappingSecretLocation(config *models.AgentConfiguration, ouID, envName string) secretmanagersvc.SecretLocation {
	scopedID := mcpMappingScopedID(config, envName)
	return secretmanagersvc.SecretLocation{
		OrgName:         ouID,
		ProjectName:     config.ProjectName,
		AgentName:       config.AgentID,
		EnvironmentName: envName,
		ConfigName:      config.Name,
		EntityName:      fmt.Sprintf("%s-proxy", scopedID),
		SecretKey:       secretmanagersvc.SecretKeyAPIKey,
	}
}

func (s *agentConfigurationService) mcpMappingAPIKeyExists(mappingUUID uuid.UUID, keyName string) (bool, error) {
	if s.apiKeyBroadcaster == nil || s.apiKeyBroadcaster.apiKeyRepo == nil {
		return false, nil
	}
	_, err := s.apiKeyBroadcaster.apiKeyRepo.GetByArtifactAndName(mappingUUID.String(), keyName)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return false, err
}

// errMCPMappingKeysNotListed reports that a mapping's stored keys could not be listed, so
// none of them was revoked or recorded.
var errMCPMappingKeysNotListed = errors.New("could not list the MCP mapping's API keys")

// revokeStaleMCPMappingAPIKeys revokes every key persisted under the per-agent key-holder
// artifact (storageUUID) except keepName, broadcasting revocation against the shared
// gateway artifact (apiID). storageUUID scopes the listing to this agent's keys; apiID
// tells the gateway which deployed artifact to drop the key from.
func (s *agentConfigurationService) revokeStaleMCPMappingAPIKeys(ctx context.Context, ouID string, config *models.AgentConfiguration, envName string,
	apiID, storageUUID uuid.UUID, keepName string,
) error {
	if s.apiKeyBroadcaster == nil || s.apiKeyBroadcaster.apiKeyRepo == nil {
		return nil
	}
	keys, err := s.apiKeyBroadcaster.apiKeyRepo.ListByArtifact(ctx, storageUUID.String())
	if err != nil {
		return fmt.Errorf("%w: %w", errMCPMappingKeysNotListed, err)
	}
	var errs []error
	for _, key := range keys {
		if key.Name == keepName {
			continue
		}
		if err := s.revokeMCPMappingAPIKey(ctx, ouID, config, envName, apiID, storageUUID, key.Name); err != nil {
			errs = append(errs, fmt.Errorf("key %s: %w", key.Name, err))
		}
	}
	return errors.Join(errs...)
}

func (s *agentConfigurationService) revokeAllMCPMappingAPIKeys(ctx context.Context, ouID string, config *models.AgentConfiguration, envName string,
	apiID, storageUUID uuid.UUID,
) error {
	return s.revokeStaleMCPMappingAPIKeys(ctx, ouID, config, envName, apiID, storageUUID, "")
}

// resolveConfigAndEnvUUID loads an agent configuration, validates it belongs to
// the given agent/org/project, and resolves the environment name to its UUID.
// Shared prologue for the per-config key resolvers; the returned config has its
// env mappings preloaded (see AgentConfigurationRepository.GetByUUID).
func (s *agentConfigurationService) resolveConfigAndEnvUUID(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string,
) (*models.AgentConfiguration, string, error) {
	config, err := s.agentConfigRepo.GetByUUID(ctx, configUUID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, "", utils.ErrAgentConfigNotFound
		}
		return nil, "", fmt.Errorf("failed to get agent configuration: %w", err)
	}
	if config == nil || config.AgentID != agentName || config.ProjectName != projectName {
		return nil, "", utils.ErrAgentConfigNotFound
	}

	envs, err := s.infraResourceManager.ListOrgEnvironments(ctx, ouID)
	if err != nil {
		return nil, "", fmt.Errorf("failed to list environments: %w", err)
	}
	for _, env := range envs {
		if env.Name == envName {
			return config, env.UUID, nil
		}
	}
	return nil, "", utils.ErrAgentConfigNotFound
}

// resolveMCPMappingArtifactUUID resolves the env mapping artifact UUID that backs
// an external agent's MCP configuration in the given environment. This artifact is
// the key holder for the per-config MCP API key (distinct from the shared source
// MCP proxy). It validates that the configuration belongs to the agent/org.
func (s *agentConfigurationService) resolveMCPMappingArtifactUUID(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string,
) (uuid.UUID, error) {
	config, envUUID, err := s.resolveConfigAndEnvUUID(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return uuid.Nil, err
	}
	for _, mapping := range config.EnvMCPMappings {
		if mapping.EnvironmentUUID.String() == envUUID {
			return mapping.ArtifactUUID, nil
		}
	}
	return uuid.Nil, utils.ErrAgentConfigNotFound
}

// resolveMCPMappingKeyBinding resolves both the per-agent key-holder artifact UUID
// (storageUUID, under which the key is persisted/listed) and the shared per-environment
// proxy artifact UUID (apiID, which the gateway validates the key against) for an
// external agent's MCP configuration in the given environment.
func (s *agentConfigurationService) resolveMCPMappingKeyBinding(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string,
) (storageUUID, apiID uuid.UUID, err error) {
	config, envUUID, err := s.resolveConfigAndEnvUUID(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	for i := range config.EnvMCPMappings {
		mapping := &config.EnvMCPMappings[i]
		if mapping.EnvironmentUUID.String() == envUUID {
			apiID = s.resolveMCPMappingAPIID(ctx, mapping, ouID)
			if apiID == uuid.Nil {
				return uuid.Nil, uuid.Nil, fmt.Errorf("MCP proxy shared artifact not found for environment %s", envName)
			}
			return mapping.ArtifactUUID, apiID, nil
		}
	}
	return uuid.Nil, uuid.Nil, utils.ErrAgentConfigNotFound
}

// ListMCPConfigAPIKeys returns the masked, user-managed API key(s) for an external
// agent's MCP configuration in the given environment.
func (s *agentConfigurationService) ListMCPConfigAPIKeys(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string,
) (*models.ListAPIKeysResponse, error) {
	if s.apiKeyBroadcaster == nil || s.apiKeyBroadcaster.apiKeyRepo == nil {
		return nil, fmt.Errorf("API key service is not configured")
	}
	mappingUUID, err := s.resolveMCPMappingArtifactUUID(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return nil, err
	}

	stored, err := s.apiKeyBroadcaster.apiKeyRepo.ListByArtifact(ctx, mappingUUID.String())
	if err != nil {
		return nil, fmt.Errorf("failed to list API keys: %w", err)
	}

	return &models.ListAPIKeysResponse{Keys: models.ToUserManagedAPIKeyInfos(stored)}, nil
}

// CreateMCPConfigAPIKey generates the per-config MCP API key and broadcasts it to
// the gateways. The key is returned once.
func (s *agentConfigurationService) CreateMCPConfigAPIKey(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string, req *models.CreateAPIKeyRequest,
) (*models.CreateAPIKeyResponse, error) {
	if s.apiKeyBroadcaster == nil {
		return nil, fmt.Errorf("API key service is not configured")
	}
	if err := s.ensureExternalAgentForAPIKey(ctx, ouID, projectName, agentName); err != nil {
		return nil, err
	}
	if _, err := requireEnvironmentTier(ctx, s.ocClient, s.logger, ouID, envName); err != nil {
		return nil, err
	}
	storageUUID, apiID, err := s.resolveMCPMappingKeyBinding(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return nil, err
	}
	return s.apiKeyBroadcaster.broadcastCreate(ctx, ouID, apiID.String(), storageUUID.String(), req)
}

// RotateMCPConfigAPIKey revokes the current per-config MCP API key and generates a
// new value under the same key name. The new key is returned once.
func (s *agentConfigurationService) RotateMCPConfigAPIKey(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName, keyName string, req *models.RotateAPIKeyRequest,
) (*models.CreateAPIKeyResponse, error) {
	if s.apiKeyBroadcaster == nil {
		return nil, fmt.Errorf("API key service is not configured")
	}
	if err := s.ensureExternalAgentForAPIKey(ctx, ouID, projectName, agentName); err != nil {
		return nil, err
	}
	if _, err := requireEnvironmentTier(ctx, s.ocClient, s.logger, ouID, envName); err != nil {
		return nil, err
	}
	storageUUID, apiID, err := s.resolveMCPMappingKeyBinding(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return nil, err
	}
	return s.apiKeyBroadcaster.broadcastRotate(ctx, ouID, apiID.String(), storageUUID.String(), keyName, req)
}

// RevokeMCPConfigAPIKey revokes and removes the per-config MCP API key.
func (s *agentConfigurationService) RevokeMCPConfigAPIKey(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName, keyName string,
) error {
	if s.apiKeyBroadcaster == nil {
		return fmt.Errorf("API key service is not configured")
	}
	if err := s.ensureExternalAgentForAPIKey(ctx, ouID, projectName, agentName); err != nil {
		return err
	}
	if _, err := requireEnvironmentTier(ctx, s.ocClient, s.logger, ouID, envName); err != nil {
		return err
	}
	storageUUID, apiID, err := s.resolveMCPMappingKeyBinding(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return err
	}
	return s.apiKeyBroadcaster.broadcastRevoke(ctx, ouID, apiID.String(), storageUUID.String(), keyName)
}

// resolveLLMProxyHandleForConfig resolves the LLM proxy handle backing an external
// agent's LLM configuration in the given environment. The proxy API key
// operations are keyed by this handle. Validates the config belongs to the agent/org.
func (s *agentConfigurationService) resolveLLMProxyHandleForConfig(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string,
) (string, error) {
	config, envUUID, err := s.resolveConfigAndEnvUUID(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return "", err
	}
	for _, mapping := range config.EnvMappings {
		if mapping.EnvironmentUUID.String() == envUUID && mapping.LLMProxy != nil {
			return mapping.LLMProxy.Handle, nil
		}
	}
	return "", utils.ErrAgentConfigNotFound
}

// ListLLMConfigAPIKeys returns the masked, user-managed API key(s) for an external
// agent's LLM configuration in the given environment.
func (s *agentConfigurationService) ListLLMConfigAPIKeys(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string,
) (*models.ListAPIKeysResponse, error) {
	if s.llmProxyAPIKeyService == nil {
		return nil, fmt.Errorf("API key service is not configured")
	}
	handle, err := s.resolveLLMProxyHandleForConfig(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return nil, err
	}
	return s.llmProxyAPIKeyService.ListAPIKeys(ctx, ouID, projectName, handle)
}

// CreateLLMConfigAPIKey generates the per-config LLM API key and broadcasts it. The
// key is returned once.
func (s *agentConfigurationService) CreateLLMConfigAPIKey(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string, req *models.CreateAPIKeyRequest,
) (*models.CreateAPIKeyResponse, error) {
	if s.llmProxyAPIKeyService == nil {
		return nil, fmt.Errorf("API key service is not configured")
	}
	if err := s.ensureExternalAgentForAPIKey(ctx, ouID, projectName, agentName); err != nil {
		return nil, err
	}
	if _, err := requireEnvironmentTier(ctx, s.ocClient, s.logger, ouID, envName); err != nil {
		return nil, err
	}
	handle, err := s.resolveLLMProxyHandleForConfig(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return nil, err
	}
	return s.llmProxyAPIKeyService.CreateAPIKey(ctx, ouID, handle, req)
}

// RotateLLMConfigAPIKey revokes the current per-config LLM API key and generates a
// new value under the same key name. The new key is returned once.
func (s *agentConfigurationService) RotateLLMConfigAPIKey(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName, keyName string, req *models.RotateAPIKeyRequest,
) (*models.CreateAPIKeyResponse, error) {
	if s.llmProxyAPIKeyService == nil {
		return nil, fmt.Errorf("API key service is not configured")
	}
	if err := s.ensureExternalAgentForAPIKey(ctx, ouID, projectName, agentName); err != nil {
		return nil, err
	}
	if _, err := requireEnvironmentTier(ctx, s.ocClient, s.logger, ouID, envName); err != nil {
		return nil, err
	}
	handle, err := s.resolveLLMProxyHandleForConfig(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return nil, err
	}
	return s.llmProxyAPIKeyService.RotateAPIKey(ctx, ouID, handle, keyName, req)
}

// RevokeLLMConfigAPIKey revokes and removes the per-config LLM API key.
func (s *agentConfigurationService) RevokeLLMConfigAPIKey(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName, keyName string,
) error {
	if s.llmProxyAPIKeyService == nil {
		return fmt.Errorf("API key service is not configured")
	}
	if err := s.ensureExternalAgentForAPIKey(ctx, ouID, projectName, agentName); err != nil {
		return err
	}
	if _, err := requireEnvironmentTier(ctx, s.ocClient, s.logger, ouID, envName); err != nil {
		return err
	}
	handle, err := s.resolveLLMProxyHandleForConfig(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return err
	}
	return s.llmProxyAPIKeyService.RevokeAPIKey(ctx, ouID, handle, keyName)
}

// envCredentialData tracks proxy credentials for external agents
type envCredentialData struct {
	apiKey   string
	proxyURL string
}

// NewAgentConfigurationService creates a new agent configuration service
func NewAgentConfigurationService(
	db *gorm.DB,
	agentConfigRepo repositories.AgentConfigurationRepository,
	envMappingRepo repositories.EnvAgentModelMappingRepository,
	envMCPMappingRepo repositories.EnvAgentMCPMappingRepository,
	envVariableRepo repositories.AgentEnvConfigVariableRepository,
	llmProviderRepo repositories.LLMProviderRepository,
	mcpProxyRepo repositories.MCPProxyRepository,
	gatewayRepo repositories.GatewayRepository,
	llmProxyService *LLMProxyService,
	mcpProxyService *MCPProxyService,
	llmProxyDeploymentService *LLMProxyDeploymentService,
	llmProxyAPIKeyService *LLMProxyAPIKeyService,
	gatewayService *GatewayEventsService,
	apiKeyRepo repositories.APIKeyRepository,
	infraResourceManager InfraResourceManager,
	ocClient client.OpenChoreoClient,
	llmProviderAPIKeyService *LLMProviderAPIKeyService,
	aiApplicationService *AIApplicationService,
	agentIdentityInjection AgentIdentityInjectionService,
	logger *slog.Logger,
	secretClient secretmanagersvc.SecretManagementClient,
	encryptionKey []byte,
) AgentConfigurationService {
	svc := &agentConfigurationService{
		db:                        db,
		agentConfigRepo:           agentConfigRepo,
		envMappingRepo:            envMappingRepo,
		envMCPMappingRepo:         envMCPMappingRepo,
		envVariableRepo:           envVariableRepo,
		llmProviderRepo:           llmProviderRepo,
		mcpProxyRepo:              mcpProxyRepo,
		gatewayRepo:               gatewayRepo,
		llmProxyService:           llmProxyService,
		mcpProxyService:           mcpProxyService,
		llmProxyDeploymentService: llmProxyDeploymentService,
		llmProxyAPIKeyService:     llmProxyAPIKeyService,
		apiKeyBroadcaster: &apiKeyBroadcaster{
			gatewayRepo:    gatewayRepo,
			gatewayService: gatewayService,
			apiKeyRepo:     apiKeyRepo,
		},
		aiApplicationService:     aiApplicationService,
		infraResourceManager:     infraResourceManager,
		ocClient:                 ocClient,
		llmProviderAPIKeyService: llmProviderAPIKeyService,
		agentIdentityInjection:   agentIdentityInjection,
		logger:                   logger,
		secretClient:             secretClient,
		encryptionKey:            encryptionKey,
	}
	// Register the deletion reconciler now that this service exists; MCPProxyService is
	// constructed first and calls back into here when a proxy is deleted to strip the
	// proxy's injected env vars from dependent agents.
	return svc
}

// compensatingDeleteConfig performs a best-effort DELETE of the config row committed in Phase 1,
// when a later phase fails. CASCADE on EnvMappings/EnvVariables removes any partially-written rows.
func (s *agentConfigurationService) compensatingDeleteConfig(ctx context.Context, configUUID uuid.UUID, ouID string) {
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		return s.agentConfigRepo.Delete(ctx, tx, configUUID, ouID)
	}); err != nil {
		s.logger.Error("CRITICAL: Failed to compensate config creation - orphaned config record",
			"configUUID", configUUID, "ouID", ouID, "error", err, "action", "manual cleanup required")
	} else {
		s.logger.Info("Compensating delete of config record succeeded", "configUUID", configUUID)
	}
}

func (s *agentConfigurationService) ListOrgAgentLLMProviders(ctx context.Context, ouID string) ([]repositories.AgentEnvironmentResource, error) {
	return s.envMappingRepo.ListAgentLLMProvidersByOu(ctx, ouID)
}

func (s *agentConfigurationService) ListOrgAgentMCPServers(ctx context.Context, ouID string) ([]repositories.AgentEnvironmentResource, error) {
	return s.envMCPMappingRepo.ListAgentMCPServersByOu(ctx, ouID)
}

func (s *agentConfigurationService) ListAgentEnvironmentResources(
	ctx context.Context, ouID, projectName, agentName string,
) (map[string]*models.AgentEnvironmentResources, error) {
	byEnv := make(map[string]*models.AgentEnvironmentResources)
	// resourcesIn returns the environment's entry. An environment that no longer exists gets an
	// entry too; no deployment matches it, so the caller never shows it.
	resourcesIn := func(envUUID uuid.UUID) *models.AgentEnvironmentResources {
		key := envUUID.String()
		if byEnv[key] == nil {
			byEnv[key] = &models.AgentEnvironmentResources{}
		}
		return byEnv[key]
	}

	// Step 1: read the LLM configurations (then their providers) and the MCP servers at the
	// same time; the two do not depend on each other.
	var (
		llmConfigs   []models.AgentConfiguration
		providerList []*models.LLMProvider
		mcpConfigs   []models.AgentConfiguration
	)
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		// One query for every LLM configuration, with its mappings and proxies; no cap, so none
		// is left out.
		var err error
		llmConfigs, err = s.agentConfigRepo.ListLLMConfigsByAgent(gctx, ouID, projectName, agentName)
		if err != nil {
			return fmt.Errorf("failed to list LLM configurations: %w", err)
		}
		// Every provider those configurations use, in one query.
		var providerIDs []string
		seenProvider := make(map[uuid.UUID]bool)
		for _, config := range llmConfigs {
			for _, mapping := range config.EnvMappings {
				if mapping.LLMProxy != nil && !seenProvider[mapping.LLMProxy.ProviderUUID] {
					seenProvider[mapping.LLMProxy.ProviderUUID] = true
					providerIDs = append(providerIDs, mapping.LLMProxy.ProviderUUID.String())
				}
			}
		}
		providerList, err = s.llmProviderRepo.ListByUUIDs(gctx, providerIDs, ouID)
		if err != nil {
			return fmt.Errorf("failed to list LLM providers: %w", err)
		}
		return nil
	})
	g.Go(func() error {
		// Only the relations shown here: proxy, its name, and its endpoints' tools.
		var err error
		mcpConfigs, err = s.agentConfigRepo.ListMCPServersByAgent(gctx, ouID, projectName, agentName)
		if err != nil {
			return fmt.Errorf("failed to list MCP configurations: %w", err)
		}
		return nil
	})
	if err := g.Wait(); err != nil {
		return nil, err
	}

	// Step 2: each LLM configuration, with its provider and the guardrails on the configuration
	// and on the provider.
	providers := make(map[uuid.UUID]*models.LLMProvider, len(providerList))
	for _, provider := range providerList {
		providers[provider.UUID] = provider
	}
	for _, config := range llmConfigs {
		for _, mapping := range config.EnvMappings {
			if mapping.LLMProxy == nil {
				continue
			}
			provider := providers[mapping.LLMProxy.ProviderUUID]
			if provider == nil || provider.Artifact == nil {
				continue // the provider was deleted
			}
			guardrails := []string{}
			for _, policy := range mapping.PolicyConfiguration {
				guardrails = appendUnique(guardrails, policy.Name)
			}
			for _, policy := range provider.Configuration.Policies {
				guardrails = appendUnique(guardrails, policy.Name)
			}
			resources := resourcesIn(mapping.EnvironmentUUID)
			resources.LLMConfigurations = append(resources.LLMConfigurations, models.AgentRegistryLLMConfiguration{
				Name:       config.Name,
				Provider:   models.AgentRegistryResourceRef{ID: provider.Artifact.Handle, DisplayName: provider.Artifact.Name},
				Guardrails: guardrails,
			})
		}
	}

	// Step 3: MCP servers, and the tools discovered on each.
	for _, config := range mcpConfigs {
		for _, mapping := range config.EnvMCPMappings {
			if mapping.MCPProxy == nil || mapping.MCPProxy.Artifact == nil {
				continue
			}
			resources := resourcesIn(mapping.EnvironmentUUID)
			resources.MCPServers = appendResourceRef(resources.MCPServers, models.AgentRegistryResourceRef{
				ID:          mapping.MCPProxy.Artifact.Handle,
				DisplayName: mapping.MCPProxy.Artifact.Name,
				Tools:       mcpToolNames(mapping),
			})
		}
	}
	return byEnv, nil
}

// mcpToolNames returns the names of the tools discovered on the MCP server an agent's mapping
// uses in its environment. The tools are on the server's endpoints: the endpoint deployed as the
// mapping's artifact, else every endpoint deployed in the mapping's environment (an agent's
// mapping can have its own artifact). With neither, the server's own tools.
func mcpToolNames(mapping models.EnvAgentMCPMapping) []string {
	var byArtifact, byEnvironment []*models.MCPProxyCapabilities
	for _, endpoint := range mapping.MCPProxy.Endpoints {
		if endpoint.Configuration.Capabilities == nil {
			continue
		}
		for _, env := range endpoint.Environments {
			if env.ArtifactUUID == mapping.ArtifactUUID {
				byArtifact = append(byArtifact, endpoint.Configuration.Capabilities)
			} else if env.EnvironmentUUID == mapping.EnvironmentUUID {
				byEnvironment = append(byEnvironment, endpoint.Configuration.Capabilities)
			}
		}
	}
	sources := byArtifact
	if len(sources) == 0 {
		sources = byEnvironment
	}
	if len(sources) == 0 && mapping.MCPProxy.Configuration.Capabilities != nil {
		sources = []*models.MCPProxyCapabilities{mapping.MCPProxy.Configuration.Capabilities}
	}
	names := []string{}
	for _, capabilities := range sources {
		if capabilities.Tools == nil {
			continue
		}
		for _, tool := range *capabilities.Tools {
			if name, ok := tool["name"].(string); ok {
				names = appendUnique(names, name)
			}
		}
	}
	return names
}

// appendResourceRef adds ref unless one with the same ID is already there.
func appendResourceRef(refs []models.AgentRegistryResourceRef, ref models.AgentRegistryResourceRef) []models.AgentRegistryResourceRef {
	for _, existing := range refs {
		if existing.ID == ref.ID {
			return refs
		}
	}
	return append(refs, ref)
}

// appendUnique adds value unless it is empty or already there.
func appendUnique(values []string, value string) []string {
	if value == "" || slices.Contains(values, value) {
		return values
	}
	return append(values, value)
}

// ValidateProvidersInCatalog verifies each handle resolves to an existing provider
// that is in catalog. Returns ErrLLMProviderNotFound (missing) or ErrInvalidInput
// (empty handle / not in catalog). Handles are deduped.
func (s *agentConfigurationService) ValidateProvidersInCatalog(
	_ context.Context, ouID string, providerHandles []string,
) error {
	seen := make(map[string]struct{}, len(providerHandles))
	for _, handle := range providerHandles {
		if handle == "" {
			return fmt.Errorf("%w: provider name is required", utils.ErrInvalidInput)
		}
		if _, dup := seen[handle]; dup {
			continue
		}
		seen[handle] = struct{}{}

		provider, err := s.llmProviderRepo.GetByHandle(handle, ouID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("provider %s not found: %w", handle, utils.ErrLLMProviderNotFound)
			}
			return fmt.Errorf("failed to validate provider %s: %w", handle, err)
		}
		if !provider.InCatalog {
			return fmt.Errorf("%w: provider %s must be in catalog", utils.ErrInvalidInput, handle)
		}
	}
	return nil
}

// ValidateMCPProxiesInCatalog verifies each handle resolves to an existing MCP proxy
// that is published in the catalog. Mirrors ValidateProvidersInCatalog and is used by the
// MCP auto-wiring preflight so a bad proxy fails fast before the component is created.
func (s *agentConfigurationService) ValidateMCPProxiesInCatalog(
	ctx context.Context, ouID, projectName string, proxyHandles []string,
) error {
	if s.mcpProxyRepo == nil {
		return fmt.Errorf("MCP configuration service is not fully configured")
	}
	seen := make(map[string]struct{}, len(proxyHandles))
	for _, handle := range proxyHandles {
		handle = strings.TrimSpace(handle)
		if handle == "" {
			return fmt.Errorf("%w: MCP proxy name is required", utils.ErrInvalidInput)
		}
		if _, dup := seen[handle]; dup {
			continue
		}
		seen[handle] = struct{}{}

		proxy, err := s.mcpProxyRepo.GetByHandle(ctx, handle, ouID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("MCP proxy %s not found: %w", handle, utils.ErrMCPProxyNotFound)
			}
			return fmt.Errorf("failed to validate MCP proxy %s: %w", handle, err)
		}
		if err := s.requireMCPProxyBindable(ctx, proxy, ouID, projectName); err != nil {
			return err
		}
	}
	return nil
}

// Create creates a new agent model configuration
func (s *agentConfigurationService) Create(ctx context.Context, ouID, projectName, agentID string,
	req models.CreateAgentModelConfigRequest, createdBy string,
) (*models.AgentModelConfigResponse, error) {
	// Validate agent exists and determine type
	agent, err := s.ocClient.GetComponent(ctx, ouID, projectName, agentID)
	if err != nil {
		// Check if it's a 404 error (agent not found) vs other errors
		if errors.Is(err, utils.ErrAgentNotFound) {
			return nil, utils.ErrAgentNotFound
		}
		// For other errors (unauthorized, internal, etc), return as-is
		return nil, fmt.Errorf("failed to validate agent: %w", err)
	}

	policy := placementPolicyFor(agent)

	if err := s.rejectIfBuildInProgress(ctx, ouID, projectName, agentID, agent.KindName); err != nil {
		return nil, err
	}

	var created *models.AgentModelConfigResponse
	switch req.Type {
	case models.AgentConfigTypeMCP:
		created, err = s.createMCPConfig(ctx, ouID, projectName, agentID, req, createdBy, policy)
	default:
		created, err = s.createLLMConfig(ctx, ouID, projectName, agentID, req, createdBy, policy)
	}
	if err != nil {
		return nil, err
	}
	s.recordConfigCreate(ctx, ouID, projectName, agentID, req, created)
	return created, nil
}

// rejectIfBuildInProgress blocks agent configuration create/update while a
// source-based agent's build is running. Argo Workflows resolves
// workflow.parameters once at WorkflowRun submission, so a config write to
// the Component CR after that point is never picked up by the in-flight
// build; the resulting deployment silently carries stale env vars. Kind-sourced
// agents are exempt: they have no build/workflow step (kindName != "").
func (s *agentConfigurationService) rejectIfBuildInProgress(ctx context.Context, ouID, projectName, agentID, kindName string) error {
	if kindName != "" {
		return nil
	}

	builds, err := s.ocClient.ListBuilds(ctx, ouID, projectName, agentID)
	if err != nil {
		return fmt.Errorf("failed to check build status: %w", err)
	}

	for _, build := range builds {
		if build.Status == client.WorkflowStatusPending || build.Status == client.WorkflowStatusRunning {
			return fmt.Errorf("%w for agent %s", utils.ErrBuildInProgress, agentID)
		}
	}
	return nil
}

func (s *agentConfigurationService) createLLMConfig(ctx context.Context, ouID, projectName, agentID string,
	req models.CreateAgentModelConfigRequest, createdBy string, policy placementPolicy,
) (*models.AgentModelConfigResponse, error) {
	// Validate that at least one environment mapping is provided (CRIT-5).
	// The binding:"required,min=1" tag on the DTO is ignored by net/http + json.NewDecoder,
	// so we enforce it explicitly here.
	if len(req.EnvMappings) == 0 {
		return nil, fmt.Errorf("%w: at least one environment mapping is required", utils.ErrInvalidInput)
	}

	// Fail fast: validate env var names before any I/O.
	// If the config name would generate a reserved env var prefix the error is returned here,
	// before any gateway/proxy/deployment resources have been created.
	// The returned slice is intentionally discarded; it is rebuilt at deployment time.
	if _, err := s.buildEnvironmentVariables(req.Name, req.EnvironmentVariables); err != nil {
		return nil, errors.Join(utils.ErrInvalidInput, err)
	}

	// Validate all providers exist and are in catalog (shared with the create-time preflight).
	handles := make([]string, 0, len(req.EnvMappings))
	for envName, envMapping := range req.EnvMappings {
		handles = append(handles, envMapping.ProviderName)
		if err := envMapping.Configuration.Resilience.Validate(); err != nil {
			return nil, fmt.Errorf("%w: environment %s: %w", utils.ErrInvalidInput, envName, err)
		}
	}
	if err := s.ValidateProvidersInCatalog(ctx, ouID, handles); err != nil {
		return nil, err
	}

	// Validate environment UUIDs exist
	envs, err := s.infraResourceManager.ListOrgEnvironments(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}
	envMap := make(map[string]*models.EnvironmentResponse)
	for _, env := range envs {
		envMap[env.Name] = env
	}

	for envName := range req.EnvMappings {
		if _, exists := envMap[envName]; !exists {
			return nil, fmt.Errorf("%w: %s", utils.ErrEnvironmentNotFound, envName)
		}
	}

	if err := s.requireProviderPlacements(ctx, ouID, req.EnvMappings, envMap, nil, policy); err != nil {
		return nil, err
	}

	// Build config struct (UUID assigned on Create)
	config := &models.AgentConfiguration{
		Name:        req.Name,
		Description: req.Description,
		AgentID:     agentID,
		TypeID:      models.AgentConfigTypeToID(req.Type),
		OUID:        ouID,
		ProjectName: projectName,
	}

	// Phase 1 — Short TX: persist config row only.
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := s.agentConfigRepo.Create(ctx, tx, config); err != nil {
			if errors.Is(err, utils.ErrAgentConfigAlreadyExists) {
				return err
			}
			return fmt.Errorf("failed to create configuration: %w", err)
		}
		return nil
	}); err != nil {
		if errors.Is(err, utils.ErrAgentConfigAlreadyExists) {
			return nil, utils.ErrAgentConfigAlreadyExists
		}
		return nil, err
	}

	// Track created resources for rollback across all environments.
	var rollbackResources []rollbackResource

	// AI application bindings are deferred until every environment below
	// succeeds — see flushPendingAppBindings.
	var pendingAppBindings []pendingAppBinding

	// Track credentials for external agents.
	var envCredentials map[string]envCredentialData
	if policy.external() {
		envCredentials = make(map[string]envCredentialData)
	}

	// Resolve first/dev environment name for ReleaseBinding patch (internal agents only).
	firstEnvName := ""
	if !policy.external() {
		pipeline, pipelineErr := s.ocClient.GetProjectDeploymentPipeline(ctx, ouID, projectName)
		if pipelineErr != nil {
			s.logger.Warn("failed to get deployment pipeline; ReleaseBinding patch will be skipped", "err", pipelineErr)
		} else if pipeline != nil {
			firstEnvName = client.FindFirstEnvironment(pipeline.PromotionPaths)
		}
	}

	// Phase 2 — Loop over environments: external ops first, then short per-env TX.
	// NOTE: map iteration order is non-deterministic; partial failures leave a random subset processed.
	for envName, envMapping := range req.EnvMappings {
		// Context cancellation check before each env.
		select {
		case <-ctx.Done():
			// Use a fresh context for cleanup so cancelled ctx doesn't prevent rollback (CRIT-2).
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cleanupCancel()
			s.processRollBack(cleanupCtx, rollbackResources, ouID, config.UUID)
			return nil, fmt.Errorf("operation cancelled: %w", ctx.Err())
		default:
		}

		env, exists := envMap[envName]
		if !exists {
			s.processRollBack(ctx, rollbackResources, ouID, config.UUID)
			return nil, fmt.Errorf("%w: %s", utils.ErrEnvironmentNotFound, envName)
		}

		envUUID, err := uuid.Parse(env.UUID)
		if err != nil {
			s.processRollBack(ctx, rollbackResources, ouID, config.UUID)
			return nil, fmt.Errorf("invalid environment id %q: %w", envName, err)
		}

		// External ops — no transaction held.
		proxyConfig, providerAPIKeyID, providerUUID, providerSecretLoc, scopedID, err := s.buildLLMProxyConfig(ctx, config, env.Name, envMapping)
		if err != nil {
			s.processRollBack(ctx, rollbackResources, ouID, config.UUID)
			return nil, fmt.Errorf("failed to build proxy config for environment %s: %w", envName, err)
		}

		// Resolve gateway where the provider is deployed (ensures proxy uses the same gateway)
		gateway, err := s.resolveGatewayForProvider(ctx, providerUUID, ouID, envUUID, policy)
		if err != nil {
			s.processRollBack(ctx, rollbackResources, ouID, config.UUID)
			return nil, fmt.Errorf("failed to resolve gateway for environment %s: %w", envName, err)
		}
		// Track provider credentials immediately so they are cleaned up even if proxy creation fails.
		rollbackResources = append(rollbackResources, rollbackResource{
			providerAPIKeyID:  providerAPIKeyID,
			providerUUID:      providerUUID,
			providerSecretLoc: providerSecretLoc,
		})
		// Capture index immediately after append to avoid fragile len(slice)-1 indexing below.
		rbIdx := len(rollbackResources) - 1

		proxy, err := s.llmProxyService.Create(ctx, ouID, createdBy, proxyConfig)
		if err != nil {
			s.processRollBack(ctx, rollbackResources, ouID, config.UUID)
			return nil, fmt.Errorf("failed to create proxy for environment %s: %w", envName, err)
		}
		// Update the rollback entry with the proxy handle now that it was created.
		rollbackResources[rbIdx].proxyHandle = proxy.Handle

		deployment, err := s.llmProxyDeploymentService.DeployForEnvironment(ctx, proxy, ouID, envUUID, gateway.UUID)
		if err != nil {
			s.processRollBack(ctx, rollbackResources, ouID, config.UUID)
			return nil, fmt.Errorf("failed to deploy proxy for environment %s: %w", envName, err)
		}
		rollbackResources[rbIdx].deploymentID = deployment.DeploymentID
		rollbackResources[rbIdx].gatewayID = gateway.UUID.String()

		proxyAPIKey, err := s.llmProxyAPIKeyService.CreateAPIKey(ctx, ouID, proxy.Handle, &models.CreateAPIKeyRequest{
			Name:    fmt.Sprintf("%s-key", scopedID),
			Purpose: policy.apiKeyPurpose(),
		})
		if err != nil {
			s.rollbackProxies(ctx, rollbackResources, ouID)
			s.compensatingDeleteConfig(ctx, config.UUID, ouID)
			return nil, fmt.Errorf("failed to generate API key for environment %s: %w", envName, err)
		}
		s.logger.Info("Created proxy API key", "proxyHandle", proxy.Handle, "proxyKeyName", proxyAPIKey.KeyID, "name", fmt.Sprintf("%s-key", scopedID))
		rollbackResources[rbIdx].proxyAPIKeyID = proxyAPIKey.KeyID

		// Ensure one AI application exists per agent+env and bind the proxy API
		// key — deferred until every environment succeeds (flushPendingAppBindings).
		agentAppHandle := agentAppIdentifier(config.ProjectName, config.AgentID, env.Name)
		pendingAppBindings = append(pendingAppBindings, pendingAppBinding{
			ouID: ouID, projectName: config.ProjectName, agentID: config.AgentID, envName: env.Name, envUUID: envUUID,
			appHandle: agentAppHandle,
			appName:   fmt.Sprintf("%s Application", config.AgentID),
		})

		// Store proxy API key via the secret management client (provider manages the SecretReference)
		proxySecretLoc := secretmanagersvc.SecretLocation{
			OrgName:         ouID,
			ProjectName:     projectName,
			AgentName:       agentID,
			EnvironmentName: env.Name,
			ConfigName:      config.Name,
			EntityName:      proxy.Handle,
			SecretKey:       secretmanagersvc.SecretKeyAPIKey,
		}
		secretRefName, err := s.secretClient.CreateSecret(ctx, proxySecretLoc,
			map[string]string{secretmanagersvc.SecretKeyAPIKey: proxyAPIKey.APIKey})
		if err != nil {
			s.rollbackProxies(ctx, rollbackResources, ouID)
			s.compensatingDeleteConfig(ctx, config.UUID, ouID)
			return nil, fmt.Errorf("failed to store proxy API key in KV for environment %s: %w", envName, err)
		}
		rollbackResources[rbIdx].proxySecretLoc = &proxySecretLoc
		rollbackResources[rbIdx].secretRefName = secretRefName

		// Public proxy URL (nil-safe context) — what an external agent's operator is handed.
		var proxyContext *string
		if proxy != nil {
			proxyContext = proxy.Configuration.Context
		}
		proxyURL := buildPublicProxyURL(gateway, proxyContext)

		// Capture credentials for external agents.
		if policy.external() {
			envCredentials[envUUID.String()] = envCredentialData{
				apiKey:   proxyAPIKey.APIKey,
				proxyURL: proxyURL,
			}
		}

		// Build environment variables (pure computation, no I/O).
		envConfigTemplates, err := s.buildEnvironmentVariables(config.Name, req.EnvironmentVariables)
		if err != nil {
			s.rollbackProxies(ctx, rollbackResources, ouID)
			s.compensatingDeleteConfig(ctx, config.UUID, ouID)
			return nil, fmt.Errorf("failed to build environment variables for %s: %w", envName, err)
		}
		variables := []models.AgentEnvConfigVariable{}
		for _, envConfigTemplate := range envConfigTemplates {
			secretReference := ""
			if envConfigTemplate.IsSecret {
				secretReference = secretRefName
			}
			variables = append(variables, models.AgentEnvConfigVariable{
				ConfigUUID:      config.UUID,
				EnvironmentUUID: envUUID,
				VariableName:    envConfigTemplate.Name,
				VariableKey:     envConfigTemplate.Key,
				SecretReference: secretReference,
			})
		}

		// Short per-env TX: DB writes only.
		if err := s.db.Transaction(func(tx *gorm.DB) error {
			mapping := &models.EnvAgentModelMapping{
				ConfigUUID:          config.UUID,
				EnvironmentUUID:     envUUID,
				LLMProxyUUID:        proxy.UUID,
				PolicyConfiguration: models.LLMPolicies(envMapping.Configuration.Policies),
			}
			if err := s.envMappingRepo.Create(ctx, tx, mapping); err != nil {
				return fmt.Errorf("failed to create environment mapping for %s: %w", envName, err)
			}
			if err := s.envVariableRepo.CreateBatch(ctx, tx, variables); err != nil {
				return fmt.Errorf("failed to create environment variables for %s: %w", envName, err)
			}
			return nil
		}); err != nil {
			// CASCADE on config row will clean up any mappings/variables written for earlier envs.
			s.processRollBack(ctx, rollbackResources, ouID, config.UUID)
			return nil, err
		}

		// Internal-agent only: inject per-env vars into ReleaseBinding.
		// SecretReference is already created by secretClient.CreateSecret above.
		// The Component CR (global, shared across envs) is updated once after the loop using the
		// first-environment's vars to avoid last-write-wins clobbering (HIGH-3).
		if !policy.external() {
			// Build the two env vars (URL plain, API key via secretKeyRef).
			envVarsToInject, urlErr := internalLLMEnvVars(envConfigTemplates, gateway, proxyContext, secretRefName, s.providerTemplateHandle(providerUUID, ouID))
			if urlErr != nil {
				s.rollbackProxies(ctx, rollbackResources, ouID)
				s.compensatingDeleteConfig(ctx, config.UUID, ouID)
				return nil, fmt.Errorf("failed to resolve internal proxy URL for environment %s: %w", envName, urlErr)
			}

			// Step 3: Inject per-environment URL and API key ref into the ReleaseBinding.
			// Each environment gets its own ReleaseBinding with the correct per-env proxy URL,
			// avoiding last-write-wins clobbering in the global Component CR.
			if err := s.ocClient.UpdateReleaseBindingEnvVars(ctx, ouID, projectName, agentID, envName, envVarsToInject); err != nil {
				s.logger.Warn("failed to patch ReleaseBinding for env var injection (will apply on next deploy)",
					"environment", envName, "err", err)
			}

			// Step 4: For the first/dev environment, also update the Component CR once as a bootstrap
			// default so agents with no ReleaseBinding yet have a working config.
			if firstEnvName != "" && envName == firstEnvName {
				if err := s.ocClient.UpdateComponentEnvVars(ctx, ouID, projectName, agentID, envVarsToInject); err != nil {
					s.logger.Error("failed to update Component CR env vars for internal agent — Component CR in inconsistent state",
						"environment", envName, "err", err)
				}
			}
		}

		s.logger.Info(
			"Created proxy and deployment for environment",
			"environment", envName,
			// Public address of the proxy — NOT what a platform agent's pod is handed.
			"proxyPublicURL", proxyURL,
			"proxyUUID", proxy.UUID,
		)
	}

	// Phase 2b — Bind AI applications now that every environment has otherwise
	// succeeded; a bind failure here still rolls back everything created above.
	if err := s.flushPendingAppBindings(ctx, pendingAppBindings, &rollbackResources); err != nil {
		s.rollbackProxies(ctx, rollbackResources, ouID)
		s.compensatingDeleteConfig(ctx, config.UUID, ouID)
		return nil, err
	}

	// Phase 3 — Success.
	s.logger.Info(
		"Agent configuration created successfully",
		"configUUID", config.UUID,
		"configName", config.Name,
		"agentID", agentID,
		"ouID", ouID,
		"projectName", projectName,
		"createdBy", createdBy,
		"environmentCount", len(req.EnvMappings),
	)

	// Return created configuration with credentials for external agents
	if policy.external() {
		return s.buildExternalAgentConfigResponse(ctx, config, envCredentials)
	}
	return s.Get(ctx, config.UUID, ouID, projectName, agentID)
}

func (s *agentConfigurationService) createMCPConfig(ctx context.Context, ouID, projectName, agentID string,
	req models.CreateAgentModelConfigRequest, createdBy string, policy placementPolicy,
) (*models.AgentModelConfigResponse, error) {
	if s.mcpProxyRepo == nil || s.envMCPMappingRepo == nil || s.mcpProxyService == nil {
		return nil, fmt.Errorf("MCP configuration service is not fully configured")
	}
	if len(req.EnvMappings) == 0 {
		return nil, fmt.Errorf("%w: at least one environment mapping is required", utils.ErrInvalidInput)
	}
	if _, err := s.buildMCPMappingEnvironmentVariables(req.Name, req.EnvironmentVariables); err != nil {
		return nil, errors.Join(utils.ErrInvalidInput, err)
	}

	proxiesByEnv := make(map[string]*models.MCPProxy, len(req.EnvMappings))
	for envName, envMapping := range req.EnvMappings {
		proxyHandle := strings.TrimSpace(envMapping.ProviderName)
		if proxyHandle == "" {
			return nil, fmt.Errorf("%w: MCP proxy is required for environment %s", utils.ErrInvalidInput, envName)
		}
		proxy, err := s.mcpProxyRepo.GetByHandle(ctx, proxyHandle, ouID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, fmt.Errorf("MCP proxy for environment %s not found: %w", envName, utils.ErrMCPProxyNotFound)
			}
			return nil, fmt.Errorf("failed to validate MCP proxy for environment %s: %w", envName, err)
		}
		if err := s.requireProjectProxyInProject(ctx, proxy, ouID, projectName); err != nil {
			return nil, err
		}
		proxiesByEnv[envName] = proxy
	}
	if err := requireSingleMCPProxy(proxiesByEnv); err != nil {
		return nil, err
	}

	envs, err := s.infraResourceManager.ListOrgEnvironments(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}
	envMap := make(map[string]*models.EnvironmentResponse)
	for _, env := range envs {
		envMap[env.Name] = env
	}
	for envName := range req.EnvMappings {
		if _, exists := envMap[envName]; !exists {
			return nil, fmt.Errorf("%w: %s", utils.ErrEnvironmentNotFound, envName)
		}
	}

	gateways, err := s.resolveMCPEnvGateways(ctx, ouID, proxiesByEnv, envMap, policy)
	if err != nil {
		return nil, err
	}

	config := &models.AgentConfiguration{
		Name:        req.Name,
		Description: req.Description,
		AgentID:     agentID,
		TypeID:      models.AgentConfigTypeIDMCP,
		OUID:        ouID,
		ProjectName: projectName,
	}
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		return s.agentConfigRepo.Create(ctx, tx, config)
	}); err != nil {
		if errors.Is(err, utils.ErrAgentConfigAlreadyExists) {
			return nil, utils.ErrAgentConfigAlreadyExists
		}
		return nil, fmt.Errorf("failed to create MCP configuration: %w", err)
	}

	// Recorded straight after the configuration row and before the per-environment loop
	// below, so a connection whose proxy is deployable in no environment at all still
	// carries a resolvable reference and stays reachable from ReconcileMCPBindingsForProxy.
	// It cannot be part of the literal above: agent_mcp_config_proxy's composite foreign
	// key requires the configuration row to exist first.
	if err := s.setConfigMCPProxy(ctx, config, soleMCPProxyUUID(proxiesByEnv)); err != nil {
		_ = s.cleanupMCPConfig(ctx, config, ouID, envMap)
		return nil, err
	}

	// Record the scope before the per-environment loop, so a reconcile racing this create
	// cannot widen a connection the request deliberately keeps narrow (a CLI `set --env dev`
	// creates a dev-only connection).
	if err := s.recordMCPRequestScope(ctx, mcpScopeCreate, config, ouID, projectName, envMap, req.EnvMappings); err != nil {
		_ = s.cleanupMCPConfig(ctx, config, ouID, envMap)
		return nil, err
	}

	firstEnvName := ""
	if !policy.external() {
		if pipeline, pipelineErr := s.ocClient.GetProjectDeploymentPipeline(ctx, ouID, projectName); pipelineErr == nil && pipeline != nil {
			firstEnvName = client.FindFirstEnvironment(pipeline.PromotionPaths)
		}
	}

	var envCredentials map[string]envCredentialData
	if policy.external() {
		envCredentials = make(map[string]envCredentialData)
	}

	// AI application bindings are deferred until every environment below
	// succeeds — see flushPendingAppBindings.
	var pendingAppBindings []pendingAppBinding

	for envName := range req.EnvMappings {
		env := envMap[envName]
		envUUID, err := uuid.Parse(env.UUID)
		if err != nil {
			_ = s.cleanupMCPConfig(ctx, config, ouID, envMap)
			return nil, fmt.Errorf("invalid environment id %q: %w", envName, err)
		}
		sourceProxy := proxiesByEnv[envName]

		envTemplates, err := s.buildMCPMappingEnvironmentVariables(config.Name, req.EnvironmentVariables)
		if err != nil {
			_ = s.cleanupMCPConfig(ctx, config, ouID, envMap)
			return nil, fmt.Errorf("failed to build MCP environment variables for %s: %w", envName, err)
		}

		// The proxy is selected for the agent regardless of environment, but it is only
		// deployable in some of them. Elsewhere, create no mapping/deployment and inject empty
		// env vars.
		gateway, gwErr := gateways[envName].gateway, gateways[envName].err
		if gwErr != nil {
			// A connection now spans the whole pipeline at creation, so a misconfigured or
			// flaky higher environment (no egress-designated gateway, an ambiguous one, a
			// transient lookup failure) must not fail the create — which, from the agent
			// wizard, rolls back the entire agent. It degrades to "configured, not yet bound",
			// exactly what a not-yet-deployable environment gets, and the reconcile or the
			// next promotion binds it once the gateway is sorted out; deployableMCPEnvs treats
			// the same errors the same way. The entry environment stays strict: the agent
			// deploys there immediately, so a binding that cannot be made is a real failure.
			//
			// Only agent creation opts into this (DeferUnbindableMCPEnvs). A direct create
			// names the environments it wants, so it stays strict everywhere: deferring there
			// would answer "success" with a connection that cannot bind until the gateway is
			// fixed, and an external agent would get no credentials for it at all.
			strict := !req.DeferUnbindableMCPEnvs || (firstEnvName != "" && envName == firstEnvName)
			if !errors.Is(gwErr, errMCPEnvNotDeployable) && strict {
				_ = s.cleanupMCPConfig(ctx, config, ouID, envMap)
				return nil, fmt.Errorf("failed to resolve gateway for MCP environment %s: %w", envName, gwErr)
			}
			if !errors.Is(gwErr, errMCPEnvNotDeployable) {
				s.logger.Warn("Gateway lookup failed for a non-entry MCP environment; recording it unbound for the reconcile to bind later",
					"configName", config.Name, "agentName", agentID, "environment", envName, "error", gwErr)
			}
			if err := s.provisionUnconfiguredMCPEnv(ctx, config, envUUID, envName, ouID, projectName, agentID,
				envTemplates, policy, firstEnvName, envCredentials); err != nil {
				_ = s.cleanupMCPConfig(ctx, config, ouID, envMap)
				return nil, err
			}
			continue
		}

		handle := mcpMappingProxyName(projectName, agentID, config.Name, envName)
		artifactName := handle
		sourceProxyVersion := mcpProxyArtifactVersion(sourceProxy)
		mapping := &models.EnvAgentMCPMapping{
			ConfigUUID:      config.UUID,
			EnvironmentUUID: envUUID,
			MCPProxyUUID:    sourceProxy.UUID,
			ArtifactUUID:    uuid.New(),
		}
		deployedProxy := buildAgentMCPConfigProxy(config, mapping, sourceProxy, envName, ouID, handle)
		proxyMapping := buildMCPProxyMapping(sourceProxy.UUID, deployedProxy)
		if err := s.db.Transaction(func(tx *gorm.DB) error {
			if err := s.envMCPMappingRepo.Create(ctx, tx, mapping, proxyMapping, handle, artifactName, sourceProxyVersion, ouID); err != nil {
				return err
			}
			return nil
		}); err != nil {
			_ = s.cleanupMCPConfig(ctx, config, ouID, envMap)
			return nil, err
		}

		// The agent configuration deploys nothing: the proxy already deployed the single
		// gateway artifact for this environment. We only mint the per-agent inbound key
		// (against the shared artifact) and inject the env vars pointing at its URL.
		sharedArtifactUUID := mcpProxyEnvArtifactUUID(sourceProxy, env.UUID)
		scopedID := scopedProxyIdentifier(config.ProjectName, config.AgentID, config.Name, env.Name)
		// Only provision an inbound API key when the source MCP proxy has api-key
		// security enabled. When disabled, no gateway key / app binding is created and no
		// apikey env var is injected (only the URL).
		secured := mcpProxyAPIKeySecurityEnabled(sourceProxy, mapping.EnvironmentUUID.String())
		var proxyAPIKey *models.CreateAPIKeyResponse
		var proxySecretLoc secretmanagersvc.SecretLocation
		secretRefName := ""
		if secured {
			var err error
			proxyAPIKey, err = s.createMCPMappingAPIKey(ctx, ouID, config, env.Name, sharedArtifactUUID, mapping.ArtifactUUID, fmt.Sprintf("%s-key", scopedID))
			if err != nil {
				_ = s.cleanupMCPConfig(ctx, config, ouID, envMap)
				return nil, fmt.Errorf("failed to generate MCP API key for environment %s: %w", envName, err)
			}
			// Ensure one AI application exists per agent+env and bind this key —
			// deferred until every environment succeeds (flushPendingAppBindings).
			agentAppHandle := agentAppIdentifier(config.ProjectName, config.AgentID, env.Name)
			pendingAppBindings = append(pendingAppBindings, pendingAppBinding{
				ouID: ouID, projectName: config.ProjectName, agentID: config.AgentID, envName: env.Name, envUUID: envUUID,
				appHandle: agentAppHandle,
				appName:   fmt.Sprintf("%s Application", config.AgentID),
			})
			proxySecretLoc = secretmanagersvc.SecretLocation{
				OrgName:         ouID,
				ProjectName:     projectName,
				AgentName:       agentID,
				EnvironmentName: env.Name,
				ConfigName:      config.Name,
				EntityName:      fmt.Sprintf("%s-proxy", scopedID),
				SecretKey:       secretmanagersvc.SecretKeyAPIKey,
			}
			secretRefName, err = s.secretClient.CreateSecret(ctx, proxySecretLoc,
				map[string]string{secretmanagersvc.SecretKeyAPIKey: proxyAPIKey.APIKey})
			if err != nil {
				// cleanupMCPConfig revokes this key with the rest, or keeps them all.
				_ = s.cleanupMCPConfig(ctx, config, ouID, envMap)
				return nil, fmt.Errorf("failed to store MCP API key in KV for environment %s: %w", envName, err)
			}
		}
		variables := make([]models.AgentEnvConfigVariable, 0, len(envTemplates))
		for _, envTemplate := range envTemplates {
			secretReference := ""
			if envTemplate.IsSecret {
				secretReference = secretRefName
			}
			variables = append(variables, models.AgentEnvConfigVariable{
				ConfigUUID:      config.UUID,
				EnvironmentUUID: envUUID,
				VariableName:    envTemplate.Name,
				VariableKey:     envTemplate.Key,
				SecretReference: secretReference,
			})
		}
		if err := s.db.Transaction(func(tx *gorm.DB) error {
			return s.envVariableRepo.CreateBatch(ctx, tx, variables)
		}); err != nil {
			// cleanupMCPConfig revokes this key with the rest and deletes their secrets, or
			// keeps them all.
			_ = s.cleanupMCPConfig(ctx, config, ouID, envMap)
			return nil, fmt.Errorf("failed to create MCP environment variables for %s: %w", envName, err)
		}

		proxyURL := buildMCPProxyURL(gateway, deployedProxy.Configuration)
		if policy.external() {
			apiKey := ""
			if proxyAPIKey != nil {
				apiKey = proxyAPIKey.APIKey
			}
			envCredentials[envUUID.String()] = envCredentialData{
				apiKey:   apiKey,
				proxyURL: proxyURL,
			}
		}
		if !policy.external() {
			envVarsToInject := buildMCPEnvVars(envTemplates, proxyURL, secretRefName)
			if err := s.ocClient.UpdateReleaseBindingEnvVars(ctx, ouID, projectName, agentID, envName, envVarsToInject); err != nil {
				s.logger.Warn("failed to patch ReleaseBinding for MCP env var injection", "environment", envName, "err", err)
			}
			if firstEnvName != "" && envName == firstEnvName {
				if err := s.ocClient.UpdateComponentEnvVars(ctx, ouID, projectName, agentID, envVarsToInject); err != nil {
					s.logger.Warn("failed to patch Component for MCP env var bootstrap", "environment", envName, "err", err)
				}
			}
		}
	}

	// Bind AI applications now that every environment has otherwise succeeded;
	// a bind failure here still cleans up everything created above.
	var mcpAppRollback []rollbackResource
	if err := s.flushPendingAppBindings(ctx, pendingAppBindings, &mcpAppRollback); err != nil {
		// mcpAppRollback holds any AI applications a partially-successful flush
		// already created — cleanupMCPConfig only tears down the MCP config
		// itself, so those apps must be rolled back separately or they leak. They
		// are kept while the agent has keys, so this config's keys must go first.
		_ = s.cleanupMCPConfig(ctx, config, ouID, envMap)
		s.rollbackProxies(ctx, mcpAppRollback, ouID)
		return nil, err
	}

	// A newly-created MCP config changes the agent's AgentID scope union just as
	// much as editing an existing one does (see updateMCPConfig's identical call)
	// — refresh every environment this config was just bound to so an
	// already-running pod picks up the new scopes right away instead of waiting
	// for its next deploy/promote/rotation. refreshTouchedMCPEnvironments already
	// no-ops safely for external/unprovisioned agents, so this is safe to call
	// unconditionally rather than duplicating the external-agent branch here.
	touchedEnvNames := make(map[string]struct{}, len(req.EnvMappings))
	for envName := range req.EnvMappings {
		touchedEnvNames[envName] = struct{}{}
	}
	go func() {
		refreshCtx, cancel := detachedRefreshContext(ctx)
		defer cancel()
		s.refreshTouchedMCPEnvironments(refreshCtx, ouID, projectName, agentID, touchedEnvNames)
	}()

	if policy.external() {
		return s.buildExternalAgentConfigResponse(ctx, config, envCredentials)
	}
	return s.GetMCP(ctx, config.UUID, ouID, projectName, agentID)
}

// Get retrieves a configuration by UUID with project and agent scoping validation
func (s *agentConfigurationService) Get(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string) (*models.AgentModelConfigResponse, error) {
	config, err := s.agentConfigRepo.GetByUUID(ctx, configUUID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, utils.ErrAgentConfigNotFound
		}
		return nil, fmt.Errorf("failed to get configuration: %w", err)
	}

	// Validate project and agent scoping
	if config.ProjectName != projectName || config.AgentID != agentName {
		return nil, utils.ErrAgentConfigNotFound
	}

	// Check if agent is external
	agent, err := s.ocClient.GetComponent(ctx, ouID, projectName, agentName)
	if err != nil {
		// If we can't determine agent type, assume internal (safer default)
		s.logger.Warn("Failed to get agent type, assuming internal", "error", err)
		return s.buildConfigResponse(ctx, config, platformAgentPolicy)
	}
	policy := placementPolicyFor(agent)

	return s.buildConfigResponse(ctx, config, policy)
}

// GetMCP retrieves an MCP proxy mapping by UUID with project and agent scoping validation.
func (s *agentConfigurationService) GetMCP(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string) (*models.AgentModelConfigResponse, error) {
	config, err := s.agentConfigRepo.GetByUUID(ctx, configUUID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, utils.ErrAgentConfigNotFound
		}
		return nil, fmt.Errorf("failed to get MCP configuration: %w", err)
	}
	if config.ProjectName != projectName || config.AgentID != agentName || config.TypeID != models.AgentConfigTypeIDMCP {
		return nil, utils.ErrAgentConfigNotFound
	}

	agent, err := s.ocClient.GetComponent(ctx, ouID, projectName, agentName)
	if err != nil {
		s.logger.Warn("Failed to get agent type, assuming internal", "error", err)
		return s.buildConfigResponse(ctx, config, platformAgentPolicy)
	}
	policy := placementPolicyFor(agent)
	return s.buildConfigResponse(ctx, config, policy)
}

// GetByAgent retrieves configuration by agent ID
func (s *agentConfigurationService) GetByAgent(ctx context.Context, agentID, ouID string) (*models.AgentModelConfigResponse, error) {
	config, err := s.agentConfigRepo.GetByAgentID(ctx, agentID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, utils.ErrAgentConfigNotFound
		}
		return nil, fmt.Errorf("failed to get configuration: %w", err)
	}

	// Check if agent is external
	agent, err := s.ocClient.GetComponent(ctx, ouID, config.ProjectName, agentID)
	if err != nil {
		// If we can't determine agent type, assume internal (safer default)
		s.logger.Warn("Failed to get agent type, assuming internal", "error", err)
		return s.buildConfigResponse(ctx, config, platformAgentPolicy)
	}
	policy := placementPolicyFor(agent)

	return s.buildConfigResponse(ctx, config, policy)
}

// List lists all configurations for an organization, project, and agent
func (s *agentConfigurationService) List(ctx context.Context, ouID, projectName, agentName string, limit, offset int) (*models.AgentModelConfigListResponse, error) {
	configs, err := s.agentConfigRepo.ListByAgent(ctx, ouID, projectName, agentName, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("failed to list configurations: %w", err)
	}

	count, err := s.agentConfigRepo.CountByAgent(ctx, ouID, projectName, agentName)
	if err != nil {
		return nil, fmt.Errorf("failed to count configurations: %w", err)
	}

	items := make([]models.AgentModelConfigListItem, len(configs))
	for i, cfg := range configs {
		items[i] = models.AgentModelConfigListItem{
			UUID:        cfg.UUID.String(),
			Name:        cfg.Name,
			Description: cfg.Description,
			AgentID:     cfg.AgentID,
			Type:        models.AgentConfigTypeFromID(cfg.TypeID),
			ProjectName: cfg.ProjectName,
			CreatedAt:   cfg.CreatedAt,
		}
	}

	return &models.AgentModelConfigListResponse{
		Configs: items,
		Pagination: models.PaginationInfo{
			Count:  int(count),
			Offset: offset,
			Limit:  limit,
		},
	}, nil
}

// ListByType lists configurations for an organization, project, agent, and config type.
func (s *agentConfigurationService) ListByType(
	ctx context.Context, ouID, projectName, agentName string, typeID uint, limit, offset int,
) (*models.AgentModelConfigListResponse, error) {
	configs, err := s.agentConfigRepo.ListByAgentAndType(ctx, ouID, projectName, agentName, typeID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("failed to list configurations by type: %w", err)
	}

	count, err := s.agentConfigRepo.CountByAgentAndType(ctx, ouID, projectName, agentName, typeID)
	if err != nil {
		return nil, fmt.Errorf("failed to count configurations by type: %w", err)
	}

	items := make([]models.AgentModelConfigListItem, len(configs))
	for i, cfg := range configs {
		items[i] = models.AgentModelConfigListItem{
			UUID:        cfg.UUID.String(),
			Name:        cfg.Name,
			Description: cfg.Description,
			AgentID:     cfg.AgentID,
			Type:        models.AgentConfigTypeFromID(cfg.TypeID),
			ProjectName: cfg.ProjectName,
			CreatedAt:   cfg.CreatedAt,
		}
	}

	return &models.AgentModelConfigListResponse{
		Configs: items,
		Pagination: models.PaginationInfo{
			Count:  int(count),
			Offset: offset,
			Limit:  limit,
		},
	}, nil
}

// ListMCP lists all MCP proxy mappings for an organization, project, and agent.
func (s *agentConfigurationService) ListMCP(ctx context.Context, ouID, projectName, agentName string, limit, offset int) (*models.AgentModelConfigListResponse, error) {
	return s.ListByType(ctx, ouID, projectName, agentName, models.AgentConfigTypeIDMCP, limit, offset)
}

// processEnvProviderChange handles Scenario A: provider changed for an existing environment.
// External ops run outside any transaction; a short per-env TX follows.
// Returns the old proxy handle (for later cleanup) and the rollback resource for the new proxy.
func (s *agentConfigurationService) processEnvProviderChange(
	ctx context.Context,
	configUUID uuid.UUID,
	config *models.AgentConfiguration,
	env *models.EnvironmentResponse,
	envUUID uuid.UUID,
	envName string,
	envMapping models.EnvModelConfigRequest,
	existingMapping *models.EnvAgentModelMapping,
	ouID string,
	existingVarNames map[string]string,
	policy placementPolicy,
	firstEnvName string,
) (oldProxyHandle string, rbRes rollbackResource, pendingBind pendingAppBinding, err error) {
	s.logger.Info("Provider changed for environment, recreating proxy",
		"environment", envName,
		"oldProviderUUID", existingMapping.LLMProxy.Configuration.Provider,
		"newProviderName", envMapping.ProviderName)

	proxyConfig, providerAPIKeyID, providerUUID, providerSecretLoc, scopedID, err := s.buildLLMProxyConfig(ctx, config, env.Name, envMapping)
	if err != nil {
		return "", rollbackResource{}, pendingAppBinding{}, fmt.Errorf("failed to build proxy config for environment %s: %w", envName, err)
	}

	// Resolve gateway where the new provider is deployed
	gateway, err := s.resolveGatewayForProvider(ctx, providerUUID, ouID, envUUID, policy)
	if err != nil {
		return "", rollbackResource{}, pendingAppBinding{}, fmt.Errorf("failed to resolve gateway for environment %s: %w", envName, err)
	}

	// Register provider credentials immediately so they are cleaned up on any subsequent failure.
	rbRes = rollbackResource{
		providerAPIKeyID:  providerAPIKeyID,
		providerUUID:      providerUUID,
		providerSecretLoc: providerSecretLoc,
		mappingID:         existingMapping.ID,
		oldProxyUUID:      existingMapping.LLMProxyUUID,
	}

	proxy, err := s.llmProxyService.Create(ctx, ouID, models.UserRoleSystem, proxyConfig)
	if err != nil {
		return "", rbRes, pendingAppBinding{}, fmt.Errorf("failed to create proxy for environment %s: %w", envName, err)
	}
	rbRes.proxyHandle = proxy.Handle

	deployment, err := s.llmProxyDeploymentService.DeployForEnvironment(ctx, proxy, ouID, envUUID, gateway.UUID)
	if err != nil {
		return "", rbRes, pendingAppBinding{}, fmt.Errorf("failed to deploy proxy for environment %s: %w", envName, err)
	}
	rbRes.deploymentID = deployment.DeploymentID
	rbRes.gatewayID = gateway.UUID.String()

	proxyAPIKey, err := s.llmProxyAPIKeyService.CreateAPIKey(ctx, ouID, proxy.Handle, &models.CreateAPIKeyRequest{
		Name:    fmt.Sprintf("%s-key", scopedID),
		Purpose: policy.apiKeyPurpose(),
	})
	if err != nil {
		return "", rbRes, pendingAppBinding{}, fmt.Errorf("failed to generate API key for environment %s: %w", envName, err)
	}
	rbRes.proxyAPIKeyID = proxyAPIKey.KeyID

	// Ensure one AI application exists per agent+env and bind the proxy API key
	// — deferred until every environment succeeds (flushPendingAppBindings in Update).
	agentAppHandle := agentAppIdentifier(config.ProjectName, config.AgentID, envName)
	pendingBind = pendingAppBinding{
		ouID: ouID, projectName: config.ProjectName, agentID: config.AgentID, envName: envName, envUUID: envUUID,
		appHandle: agentAppHandle,
		appName:   fmt.Sprintf("%s Application", config.AgentID),
	}

	// Store proxy API key via the secret management client (provider manages the SecretReference)
	proxySecretLoc := secretmanagersvc.SecretLocation{
		OrgName:         ouID,
		ProjectName:     config.ProjectName,
		AgentName:       config.AgentID,
		EnvironmentName: env.Name,
		ConfigName:      config.Name,
		EntityName:      proxy.Handle,
		SecretKey:       secretmanagersvc.SecretKeyAPIKey,
	}
	secretRefName, err := s.secretClient.CreateSecret(ctx, proxySecretLoc,
		map[string]string{secretmanagersvc.SecretKeyAPIKey: proxyAPIKey.APIKey})
	if err != nil {
		s.rollbackProxies(ctx, []rollbackResource{rbRes}, ouID)
		return "", rollbackResource{}, pendingAppBinding{}, fmt.Errorf("processEnvProviderChange: failed to store proxy API key in KV for environment %s: %w", envName, err)
	}
	rbRes.proxySecretLoc = &proxySecretLoc
	rbRes.secretRefName = secretRefName

	envConfigTemplates, err := s.buildEnvironmentVariables(config.Name, varNamesToOverrides(existingVarNames))
	if err != nil {
		s.rollbackProxies(ctx, []rollbackResource{rbRes}, ouID)
		return "", rollbackResource{}, pendingAppBinding{}, fmt.Errorf("failed to build environment variables for %s: %w", envName, err)
	}
	variables := []models.AgentEnvConfigVariable{}
	for _, envConfigTemplate := range envConfigTemplates {
		secretReference := ""
		if envConfigTemplate.IsSecret {
			secretReference = secretRefName
		}
		variables = append(variables, models.AgentEnvConfigVariable{
			ConfigUUID:      config.UUID,
			EnvironmentUUID: envUUID,
			VariableName:    envConfigTemplate.Name,
			VariableKey:     envConfigTemplate.Key,
			SecretReference: secretReference,
		})
	}

	// Capture the old proxy's handle before the association gets repointed below.
	if existingMapping.LLMProxy != nil {
		oldProxyHandle = existingMapping.LLMProxy.Handle
	}

	// Short per-env TX: DB writes only.
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		existingMapping.LLMProxyUUID = proxy.UUID
		// Keep the LLMProxy association in sync with the FK. existingMapping.LLMProxy
		// still points to the OLD proxy struct; GORM's Save() on a belongs-to
		// association re-derives the FK column from the association's own primary
		// key, which would otherwise silently revert LLMProxyUUID back to the old
		// proxy right after we set it. Combined with the ON DELETE CASCADE on
		// fk_env_mapping_proxy, that reverted FK means this mapping row gets
		// cascade-deleted outright once Phase 5 cleans up the old (still-referenced)
		// proxy — the config ends up with no LLM provider configured at all.
		existingMapping.LLMProxy = proxy
		if err := s.envMappingRepo.Update(ctx, tx, existingMapping); err != nil {
			return fmt.Errorf("failed to update environment mapping for %s: %w", envName, err)
		}
		if err := s.envVariableRepo.DeleteByConfigAndEnv(ctx, tx, configUUID, envUUID); err != nil {
			return fmt.Errorf("failed to delete old environment variables for %s: %w", envName, err)
		}
		if err := s.envVariableRepo.CreateBatch(ctx, tx, variables); err != nil {
			return fmt.Errorf("failed to create environment variables for %s: %w", envName, err)
		}
		return nil
	}); err != nil {
		return "", rbRes, pendingAppBinding{}, err
	}

	// Internal-agent only: inject env vars into ReleaseBinding/Component.
	// SecretReference is already created/updated by secretClient.CreateSecret above.
	//
	// The ReleaseBinding for THIS environment is the target — the proxy URL and API key ref are
	// per-environment, and the Component CR is component-wide, so writing them there for anything
	// but a bootstrap default is last-write-wins across environments. The Component CR write is
	// therefore scoped to the first environment, matching every other injection site in this file.
	if !policy.external() {
		envVarsToInject, urlErr := internalLLMEnvVars(envConfigTemplates, gateway, proxy.Configuration.Context, secretRefName, s.providerTemplateHandle(providerUUID, ouID))
		if urlErr != nil {
			return "", rbRes, pendingAppBinding{}, fmt.Errorf("failed to resolve internal proxy URL for environment %s: %w", envName, urlErr)
		}
		if rbErr := s.ocClient.UpdateReleaseBindingEnvVars(ctx, ouID, config.ProjectName, config.AgentID, envName, envVarsToInject); rbErr != nil {
			s.logger.Error("failed to patch ReleaseBinding in Scenario A", "env", envName, "err", rbErr)
			return "", rbRes, pendingAppBinding{}, fmt.Errorf("failed to update release binding env vars for environment %s: %w", envName, rbErr)
		}
		// Bootstrap default for agents with no ReleaseBinding yet.
		if firstEnvName != "" && envName == firstEnvName {
			if uvErr := s.ocClient.UpdateComponentEnvVars(ctx, ouID, config.ProjectName, config.AgentID, envVarsToInject); uvErr != nil {
				s.logger.Error("failed to update Component CR env vars in Scenario A — Component CR in inconsistent state", "env", envName, "err", uvErr)
			}
		}
	}

	return oldProxyHandle, rbRes, pendingBind, nil
}

// processEnvProxyUpdate handles Scenario B: same provider, update proxy config and redeploy.
// No DB TX needed — mapping already points to the same proxy UUID.
// Returns a non-nil rollback resource only if a new providerAPIKeyID was created.
func (s *agentConfigurationService) processEnvProxyUpdate(
	ctx context.Context,
	config *models.AgentConfiguration,
	env *models.EnvironmentResponse,
	envUUID uuid.UUID,
	envName string,
	envMapping models.EnvModelConfigRequest,
	existingMapping *models.EnvAgentModelMapping,
	ouID string,
	policy placementPolicy,
) (rollbackResource, error) {
	s.logger.Info("Updating proxy configuration for environment",
		"environment", envName,
		"providerName", envMapping.ProviderName)

	if existingMapping.LLMProxy == nil {
		return rollbackResource{}, fmt.Errorf("existing proxy not found for environment %s", envName)
	}

	gateway, err := s.llmProxyGateway(ctx, policy, existingMapping.LLMProxy.Handle, ouID, envUUID)
	if err != nil {
		return rollbackResource{}, fmt.Errorf("failed to resolve gateway for environment %s: %w", envName, err)
	}

	proxyConfig, providerUUID, err := s.buildLLMProxyUpdateConfig(config, envMapping, existingMapping.LLMProxy)
	if err != nil {
		return rollbackResource{}, fmt.Errorf("failed to build proxy config for environment %s: %w", envName, err)
	}

	// LLMProxy.Handle is gorm:"-"; the repository backfills it from Configuration.Name.
	// Use the existing proxy's handle rather than recomputing it, so the proxy identity
	// is preserved exactly as created.
	proxyHandle := existingMapping.LLMProxy.Handle
	proxyConfig.UUID = existingMapping.LLMProxy.UUID
	proxyConfig.Handle = proxyHandle
	proxyConfig.CreatedBy = existingMapping.LLMProxy.CreatedBy
	proxyConfig.Status = existingMapping.LLMProxy.Status

	updatedProxy, err := s.llmProxyService.Update(proxyHandle, ouID, proxyConfig)
	if err != nil {
		return rollbackResource{}, fmt.Errorf("failed to update proxy for environment %s: %w", envName, err)
	}

	// The proxy's configuration was already persisted by the Update call above,
	// so every failure from here on must carry existingMapping.LLMProxy (the
	// pre-update snapshot) back to the caller — otherwise rollbackProxies has
	// no way to restore it and the proxy is left holding the new config with
	// no matching deployment.
	// The deployment the gateway serves now: a failed save restores it.
	existingDeployment, err := s.llmProxyDeploymentService.CurrentDeployment(ctx, updatedProxy, ouID, gateway.UUID)
	if err != nil {
		return rollbackResource{
			proxyHandle:      proxyHandle,
			priorProxyConfig: existingMapping.LLMProxy,
			providerUUID:     providerUUID,
		}, fmt.Errorf("failed to get the current deployment for environment %s: %w", envName, err)
	}

	// A nil deployment means nothing is placed on the gateway to refresh, e.g. after a public-route undeploy.
	newDeployment, err := s.llmProxyDeploymentService.Redeploy(ctx, updatedProxy, ouID, gateway.UUID,
		"the agent's model configuration changed")
	if err != nil {
		return rollbackResource{
			proxyHandle:      proxyHandle,
			priorProxyConfig: existingMapping.LLMProxy,
			providerUUID:     providerUUID,
		}, fmt.Errorf("failed to redeploy proxy for environment %s: %w", envName, err)
	}

	var newDeploymentID uuid.UUID
	if newDeployment != nil {
		newDeploymentID = newDeployment.DeploymentID
	}
	s.logger.Info("Proxy configuration updated and redeployed",
		"environment", envName,
		"proxyHandle", updatedProxy.Handle,
		"newDeploymentID", newDeploymentID)

	// Persist updated PolicyConfiguration to DB.
	existingMapping.PolicyConfiguration = models.LLMPolicies(envMapping.Configuration.Policies)
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		return s.envMappingRepo.Update(ctx, tx, existingMapping)
	}); err != nil {
		// Carry the new deployment as superseded and the pre-update proxy snapshot
		// back to the caller. rollbackProxies restores the prior config, restores
		// the old deployment over the new one (deploying newDeployment already
		// superseded existingDeployment's Deployed status, see restoreDeploymentID
		// doc comment), then deletes the new one without undeploying the proxy.
		var restoreDeploymentID uuid.UUID
		if existingDeployment != nil {
			restoreDeploymentID = existingDeployment.DeploymentID
		}
		return rollbackResource{
			proxyHandle:            proxyHandle,
			supersededDeploymentID: newDeploymentID,
			gatewayID:              gateway.UUID.String(),
			priorProxyConfig:       existingMapping.LLMProxy,
			providerUUID:           providerUUID,
			restoreDeploymentID:    restoreDeploymentID,
		}, fmt.Errorf("failed to update policy configuration for environment %s: %w", envName, err)
	}

	if existingDeployment != nil && newDeployment != nil && existingDeployment.DeploymentID != newDeploymentID {
		if err := s.llmProxyDeploymentService.DeleteLLMProxyDeployment(updatedProxy.Handle, existingDeployment.DeploymentID.String(), ouID); err != nil {
			s.logger.Warn("Failed to clean up old deployment after redeployment",
				"environment", envName,
				"oldDeploymentID", existingDeployment.DeploymentID,
				"error", err)
		}
	}

	// Scenario B preserves the proxy handle and context path, so the proxy URL and secret reference
	// are identical to what is already injected. Skip Component CR and ReleaseBinding updates to
	// avoid triggering an unnecessary agent pod restart.

	return rollbackResource{providerUUID: providerUUID}, nil
}

// processNewEnv handles Scenario C: new environment added during update.
// Mirrors Create() per-env logic: external ops then a short per-env TX.
func (s *agentConfigurationService) processNewEnv(
	ctx context.Context,
	configUUID uuid.UUID,
	config *models.AgentConfiguration,
	env *models.EnvironmentResponse,
	envUUID uuid.UUID,
	envName string,
	envMapping models.EnvModelConfigRequest,
	ouID string,
	existingVarNames map[string]string,
	policy placementPolicy,
	firstEnvName string,
) (rollbackResource, pendingAppBinding, error) {
	s.logger.Info("Adding new environment to configuration",
		"environment", envName,
		"providerName", envMapping.ProviderName)

	proxyConfig, providerAPIKeyID, providerUUID, providerSecretLoc, scopedID, err := s.buildLLMProxyConfig(ctx, config, env.Name, envMapping)
	if err != nil {
		return rollbackResource{}, pendingAppBinding{}, fmt.Errorf("failed to build proxy config for environment %s: %w", envName, err)
	}

	// Resolve gateway where the provider is deployed
	gateway, err := s.resolveGatewayForProvider(ctx, providerUUID, ouID, envUUID, policy)
	if err != nil {
		return rollbackResource{}, pendingAppBinding{}, fmt.Errorf("failed to resolve gateway for environment %s: %w", envName, err)
	}

	// Register provider credentials immediately so they are cleaned up on any subsequent failure.
	rbRes := rollbackResource{providerAPIKeyID: providerAPIKeyID, providerUUID: providerUUID, providerSecretLoc: providerSecretLoc}

	proxy, err := s.llmProxyService.Create(ctx, ouID, models.UserRoleSystem, proxyConfig)
	if err != nil {
		return rbRes, pendingAppBinding{}, fmt.Errorf("failed to create proxy for environment %s: %w", envName, err)
	}
	rbRes.proxyHandle = proxy.Handle

	deployment, err := s.llmProxyDeploymentService.DeployForEnvironment(ctx, proxy, ouID, envUUID, gateway.UUID)
	if err != nil {
		return rbRes, pendingAppBinding{}, fmt.Errorf("failed to deploy proxy for environment %s: %w", envName, err)
	}
	rbRes.deploymentID = deployment.DeploymentID
	rbRes.gatewayID = gateway.UUID.String()

	proxyAPIKey, err := s.llmProxyAPIKeyService.CreateAPIKey(ctx, ouID, proxy.Handle, &models.CreateAPIKeyRequest{
		Name:    fmt.Sprintf("%s-key", scopedID),
		Purpose: policy.apiKeyPurpose(),
	})
	if err != nil {
		return rbRes, pendingAppBinding{}, fmt.Errorf("failed to generate API key for environment %s: %w", envName, err)
	}
	rbRes.proxyAPIKeyID = proxyAPIKey.KeyID

	// Ensure one AI application exists per agent+env and bind the proxy API key
	// — deferred until every environment succeeds (flushPendingAppBindings in Update).
	agentAppHandle := agentAppIdentifier(config.ProjectName, config.AgentID, envName)
	pendingBind := pendingAppBinding{
		ouID: ouID, projectName: config.ProjectName, agentID: config.AgentID, envName: envName, envUUID: envUUID,
		appHandle: agentAppHandle,
		appName:   fmt.Sprintf("%s Application", config.AgentID),
	}

	// Store proxy API key via the secret management client (provider manages the SecretReference)
	proxySecretLoc := secretmanagersvc.SecretLocation{
		OrgName:         ouID,
		ProjectName:     config.ProjectName,
		AgentName:       config.AgentID,
		EnvironmentName: env.Name,
		ConfigName:      config.Name,
		EntityName:      proxy.Handle,
		SecretKey:       secretmanagersvc.SecretKeyAPIKey,
	}
	secretRefName, err := s.secretClient.CreateSecret(ctx, proxySecretLoc,
		map[string]string{secretmanagersvc.SecretKeyAPIKey: proxyAPIKey.APIKey})
	if err != nil {
		s.rollbackProxies(ctx, []rollbackResource{rbRes}, ouID)
		return rollbackResource{}, pendingAppBinding{}, fmt.Errorf("processNewEnv: failed to store proxy API key in KV for environment %s: %w", envName, err)
	}
	rbRes.proxySecretLoc = &proxySecretLoc
	rbRes.secretRefName = secretRefName

	envConfigTemplates, err := s.buildEnvironmentVariables(config.Name, varNamesToOverrides(existingVarNames))
	if err != nil {
		s.rollbackProxies(ctx, []rollbackResource{rbRes}, ouID)
		return rollbackResource{}, pendingAppBinding{}, fmt.Errorf("failed to build environment variables for %s: %w", envName, err)
	}
	variables := []models.AgentEnvConfigVariable{}
	for _, envConfigTemplate := range envConfigTemplates {
		secretReference := ""
		if envConfigTemplate.IsSecret {
			secretReference = secretRefName
		}
		variables = append(variables, models.AgentEnvConfigVariable{
			ConfigUUID:      config.UUID,
			EnvironmentUUID: envUUID,
			VariableName:    envConfigTemplate.Name,
			VariableKey:     envConfigTemplate.Key,
			SecretReference: secretReference,
		})
	}

	// Short per-env TX: DB writes only.
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		mapping := &models.EnvAgentModelMapping{
			ConfigUUID:      configUUID,
			EnvironmentUUID: envUUID,
			LLMProxyUUID:    proxy.UUID,
		}
		if err := s.envMappingRepo.Create(ctx, tx, mapping); err != nil {
			return fmt.Errorf("failed to create environment mapping for %s: %w", envName, err)
		}
		if err := s.envVariableRepo.CreateBatch(ctx, tx, variables); err != nil {
			return fmt.Errorf("failed to create environment variables for %s: %w", envName, err)
		}
		return nil
	}); err != nil {
		return rbRes, pendingAppBinding{}, err
	}

	// Internal-agent only: inject per-env vars into ReleaseBinding.
	// SecretReference is already created by secretClient.CreateSecret above.
	// The Component CR (global) is updated only for the first/dev environment to avoid
	// last-write-wins clobbering across multiple environments (HIGH-3).
	if !policy.external() {
		// Reuse the gateway already resolved for deployment (resolveGatewayForProvider)
		envVarsToInject, urlErr := internalLLMEnvVars(envConfigTemplates, gateway, proxy.Configuration.Context, secretRefName, s.providerTemplateHandle(providerUUID, ouID))
		if urlErr != nil {
			s.rollbackProxies(ctx, []rollbackResource{rbRes}, ouID)
			return rollbackResource{}, pendingAppBinding{}, fmt.Errorf("failed to resolve internal proxy URL for environment %s: %w", envName, urlErr)
		}
		// Inject per-env URL into the ReleaseBinding for this specific environment.
		if rbErr := s.ocClient.UpdateReleaseBindingEnvVars(ctx, ouID, config.ProjectName, config.AgentID, envName, envVarsToInject); rbErr != nil {
			s.logger.Warn("failed to patch ReleaseBinding in Scenario C", "env", envName, "err", rbErr)
		}
		// Update Component CR only for the first/dev environment as a bootstrap default.
		if firstEnvName != "" && envName == firstEnvName {
			if uvErr := s.ocClient.UpdateComponentEnvVars(ctx, ouID, config.ProjectName, config.AgentID, envVarsToInject); uvErr != nil {
				s.logger.Error("failed to update Component CR env vars in Scenario C — Component CR in inconsistent state", "env", envName, "err", uvErr)
			}
		}
	}

	return rbRes, pendingBind, nil
}

// deleteProxyAPIKeySecret deletes a proxy API key secret and its SecretReference
// through the Secret Manager API. It deletes by persistedSecretRefName, the name
// returned when the secret was created, when there is one: loc derives the name
// from the configuration's current name, which misses a secret created before
// the configuration was renamed.
func (s *agentConfigurationService) deleteProxyAPIKeySecret(ctx context.Context, loc secretmanagersvc.SecretLocation, persistedSecretRefName string) error {
	if persistedSecretRefName != "" {
		return s.secretClient.DeleteSecretByName(ctx, loc.OrgName, persistedSecretRefName)
	}
	return s.secretClient.DeleteSecret(ctx, loc, loc.SecretRefName())
}

// processEnvRemoval handles Scenario D: environment removed from the request.
// Removes env vars from the ReleaseBinding and, only when this is the last
// remaining environment (isLastEnv == true), also clears the Component CR.
func (s *agentConfigurationService) processEnvRemoval(
	ctx context.Context,
	configUUID uuid.UUID,
	envUUIDStr string,
	mapping *models.EnvAgentModelMapping,
	configName string,
	envName string,
	ouID string,
	projectName string,
	agentName string,
	policy placementPolicy,
	existingVarNames map[string]string,
	renamedAway []string,
	isLastEnv bool,
) error {
	proxyHandle := "<nil>"
	if mapping.LLMProxy != nil {
		proxyHandle = mapping.LLMProxy.Handle
	}
	s.logger.Info("Removing environment from configuration",
		"environment", envUUIDStr,
		"proxyHandle", proxyHandle)

	envUUIDParsed, err := uuid.Parse(envUUIDStr)
	if err != nil {
		return fmt.Errorf("invalid environment UUID %q: %w", envUUIDStr, err)
	}

	// Internal-agent only: remove env vars from Component CR and the removed environment's ReleaseBinding.
	if !policy.external() && envName != "" {
		// Build the list of env var keys from DB-persisted names so user-overridden names are respected.
		envConfigTemplates, buildErr := s.buildEnvironmentVariables(configName, varNamesToOverrides(existingVarNames))
		if buildErr != nil {
			s.logger.Warn("failed to build env var keys for Scenario D cleanup, skipping env var removal", "err", buildErr)
		} else {
			keysToRemove := make([]string, 0, len(envConfigTemplates))
			for _, t := range envConfigTemplates {
				keysToRemove = append(keysToRemove, t.Name)
			}
			keysToRemove = append(keysToRemove, renamedAway...)
			// Remove from the removed environment's ReleaseBinding.
			if rbErr := s.ocClient.RemoveReleaseBindingEnvVars(ctx, ouID, projectName, agentName, envName, keysToRemove); rbErr != nil {
				s.logger.Warn("failed to remove env vars from ReleaseBinding in Scenario D", "environment", envName, "err", rbErr)
			}
			// Remove from the Component CR only when this is the last environment.
			// If other environments survive, their ReleaseBindings still hold the
			// correct per-env values and the Component CR should be left intact.
			if isLastEnv {
				if compErr := s.ocClient.RemoveComponentEnvironmentVariables(ctx, ouID, projectName, agentName, keysToRemove); compErr != nil {
					s.logger.Warn("failed to remove env vars from Component CR in Scenario D", "environment", envName, "err", compErr)
				}
			}
		}

		// Delete the proxy API key secret after consumer refs have been cleaned up (best-effort).
		// The Secret Manager API also removes the SecretReference it manages.
		if mapping.LLMProxy != nil {
			var persistedSecretRefName string
			vars, varLoadErr := s.envVariableRepo.ListByConfigAndEnv(ctx, configUUID, envUUIDParsed)
			if varLoadErr != nil {
				s.logger.Warn("failed to load env config variables for SecretReference lookup in Scenario D", "err", varLoadErr)
			} else {
				for _, v := range vars {
					if v.SecretReference != "" {
						persistedSecretRefName = v.SecretReference
						break // Only one secret ref per config+env
					}
				}
			}
			proxySecretLoc := secretmanagersvc.SecretLocation{
				OrgName:         ouID,
				ProjectName:     projectName,
				AgentName:       agentName,
				EnvironmentName: envName,
				ConfigName:      configName,
				EntityName:      mapping.LLMProxy.Handle,
				SecretKey:       secretmanagersvc.SecretKeyAPIKey,
			}
			if delErr := s.deleteProxyAPIKeySecret(ctx, proxySecretLoc, persistedSecretRefName); delErr != nil {
				s.logger.Warn("failed to delete proxy API key secret in Scenario D", "secretRef", persistedSecretRefName, "err", delErr)
			}
		}
	}

	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := s.envVariableRepo.DeleteByConfigAndEnv(ctx, tx, configUUID, envUUIDParsed); err != nil {
			return fmt.Errorf("failed to delete environment variables for %s: %w", envUUIDStr, err)
		}
		if err := s.envMappingRepo.Delete(ctx, tx, mapping.ID); err != nil {
			return fmt.Errorf("failed to delete environment mapping for %s: %w", envUUIDStr, err)
		}
		return nil
	})
}

func (s *agentConfigurationService) updateMCPConfig(ctx context.Context, existingConfig *models.AgentConfiguration, ouID, projectName, agentName string,
	req models.UpdateAgentModelConfigRequest,
) (*models.AgentModelConfigResponse, error) {
	if s.mcpProxyRepo == nil || s.envMCPMappingRepo == nil || s.mcpProxyService == nil {
		return nil, fmt.Errorf("MCP configuration service is not fully configured")
	}

	allEnvs, err := s.infraResourceManager.ListOrgEnvironments(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}
	envMap := make(map[string]*models.EnvironmentResponse, len(allEnvs))
	uuidToEnvName := make(map[string]string, len(allEnvs))
	for _, e := range allEnvs {
		envMap[e.Name] = e
		uuidToEnvName[e.UUID] = e.Name
	}

	// Resolved before anything is persisted: a failure here aborts the update, and the name
	// and description must not already be written when it does.
	policy, firstEnvName, agentErr := s.agentDeploymentShape(ctx, ouID, projectName, agentName)
	if agentErr != nil {
		return nil, agentErr
	}

	nameChanged := req.Name != "" && req.Name != existingConfig.Name
	if req.Name != "" {
		existingConfig.Name = req.Name
	}
	if req.Description != "" {
		existingConfig.Description = req.Description
	}
	if req.Name != "" || req.Description != "" {
		if err := s.db.Transaction(func(tx *gorm.DB) error {
			return s.agentConfigRepo.Update(ctx, tx, existingConfig)
		}); err != nil {
			return nil, fmt.Errorf("failed to update MCP configuration: %w", err)
		}
	}

	if len(req.EnvironmentVariables) > 0 {
		if err := s.updateMCPConfigEnvironmentVariableNames(ctx, existingConfig, ouID, projectName, agentName, uuidToEnvName, policy, firstEnvName, req.EnvironmentVariables); err != nil {
			return nil, err
		}
	}

	envTemplates, err := s.mcpEnvTemplatesForConfig(ctx, existingConfig)
	if err != nil {
		return nil, err
	}

	if req.EnvMappings == nil {
		if nameChanged {
			if err := s.refreshAllMCPMappings(ctx, existingConfig, ouID, uuidToEnvName, envTemplates, policy, firstEnvName); err != nil {
				return nil, err
			}
		}
		return s.GetMCP(ctx, existingConfig.UUID, ouID, projectName, agentName)
	}

	proxiesByEnv := make(map[string]*models.MCPProxy, len(req.EnvMappings))
	for envName, envMapping := range req.EnvMappings {
		if _, exists := envMap[envName]; !exists {
			return nil, fmt.Errorf("%w: %s", utils.ErrEnvironmentNotFound, envName)
		}
		proxyHandle := strings.TrimSpace(envMapping.ProviderName)
		if proxyHandle == "" {
			return nil, fmt.Errorf("%w: MCP proxy is required for environment %s", utils.ErrInvalidInput, envName)
		}
		proxy, err := s.mcpProxyRepo.GetByHandle(ctx, proxyHandle, ouID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, fmt.Errorf("MCP proxy for environment %s not found: %w", envName, utils.ErrMCPProxyNotFound)
			}
			return nil, fmt.Errorf("failed to validate MCP proxy for environment %s: %w", envName, err)
		}
		if err := s.requireProjectProxyInProject(ctx, proxy, ouID, projectName); err != nil {
			return nil, err
		}
		proxiesByEnv[envName] = proxy
	}
	if err := requireSingleMCPProxy(proxiesByEnv); err != nil {
		return nil, err
	}

	existingEnvMap := make(map[string]*models.EnvAgentMCPMapping, len(existingConfig.EnvMCPMappings))
	for i := range existingConfig.EnvMCPMappings {
		envUUID := existingConfig.EnvMCPMappings[i].EnvironmentUUID.String()
		name := uuidToEnvName[envUUID]
		if name == "" {
			name = envUUID
		}
		existingEnvMap[name] = &existingConfig.EnvMCPMappings[i]
	}

	// touchedEnvNames tracks every environment whose MCP binding (proxy, tool-scope
	// requirements, or deployability) this call may have changed — the union of what
	// existed before (existingEnvMap, snapshotted here before the loop below deletes
	// from it) and what's requested now (req.EnvMappings). Used after the loop to
	// refresh each affected agent's injected AgentID scopes so a running pod picks up
	// the new binding immediately instead of waiting for its next deploy/promote.
	touchedEnvNames := make(map[string]struct{}, len(existingEnvMap)+len(req.EnvMappings))
	for envName := range existingEnvMap {
		touchedEnvNames[envName] = struct{}{}
	}
	for envName := range req.EnvMappings {
		touchedEnvNames[envName] = struct{}{}
	}

	// Every environment's gateway is resolved once, before anything is recorded or applied: the
	// steps below commit one by one, so a self-hosted refusal must come first, and the loop
	// reuses these resolutions rather than racing a second lookup.
	gateways, err := s.resolveMCPEnvGateways(ctx, ouID, proxiesByEnv, envMap, policy)
	if err != nil {
		return nil, err
	}

	// Record the scope the request expresses before any environment is applied or torn
	// down — see recordMCPRequestScope. The per-environment steps below commit one by one,
	// so recording intent last let a mid-update failure (a teardown that errored after an
	// earlier one succeeded) return before the exclusion was written, and the next
	// reconcile re-bound the environment the user had just removed. Recording first is safe
	// in both directions: an exclusion only makes a racing reconcile do less, and an
	// inclusion only lets it bind what this request asked for anyway.
	// existingConfig still holds the pre-update mappings, so removals are visible.
	if err := s.recordMCPRequestScope(ctx, mcpScopeUpdate, existingConfig, ouID, projectName, envMap, req.EnvMappings); err != nil {
		return nil, err
	}

	for envName := range req.EnvMappings {
		env := envMap[envName]
		envUUID, err := uuid.Parse(env.UUID)
		if err != nil {
			return nil, fmt.Errorf("invalid environment id %q: %w", envName, err)
		}
		sourceProxy := proxiesByEnv[envName]
		handle := mcpMappingProxyName(projectName, agentName, existingConfig.Name, envName)
		artifactName := handle
		sourceVersion := mcpProxyArtifactVersion(sourceProxy)
		// A non-deployable environment gets its mapping torn down / never created and its env
		// vars injected empty.
		gwErr := gateways[envName].err
		if gwErr != nil && !errors.Is(gwErr, errMCPEnvNotDeployable) {
			return nil, fmt.Errorf("failed to resolve gateway for MCP environment %s: %w", envName, gwErr)
		}
		deployable := gwErr == nil

		if mapping, ok := existingEnvMap[envName]; ok {
			if deployable {
				sourceChanged := mapping.MCPProxyUUID != sourceProxy.UUID
				shouldRefresh := sourceChanged || nameChanged
				if err := s.updateExistingMCPMapping(ctx, existingConfig, mapping, sourceProxy, envName, ouID, handle, artifactName, sourceVersion, false); err != nil {
					return nil, err
				}
				if err := s.reconcileMCPMappingCredentials(ctx, existingConfig, mapping, sourceProxy, envName, ouID, envTemplates, policy, firstEnvName); err != nil {
					return nil, err
				}
				// No per-agent deployment; refresh the injected env vars when the proxy or
				// its name changed so the URL / api key reference stays correct.
				if shouldRefresh && !policy.external() {
					if err := s.injectMCPMappingEnvVars(ctx, existingConfig, mapping, sourceProxy, envName, ouID, envTemplates, firstEnvName); err != nil {
						s.logger.Warn("failed to inject updated MCP mapping env vars", "environment", envName, "err", err)
					}
				}
			} else {
				// The environment is no longer deployable (the proxy blueprint no longer
				// configures it, or it has no active gateway): tear down the deployment/
				// credentials but keep the env var names, re-pointed to empty.
				if err := s.teardownMCPMappingKeepEnvVars(ctx, existingConfig, mapping, envName, ouID); err != nil {
					return nil, err
				}
				if !policy.external() {
					if err := s.updateMCPMappingSecretReference(ctx, existingConfig.UUID, mapping.EnvironmentUUID, ""); err != nil {
						s.logger.Warn("failed to clear MCP secret reference after teardown", "environment", envName, "err", err)
					}
					emptyVars := buildEmptyMCPEnvVars(envTemplates)
					if err := s.ocClient.UpdateReleaseBindingEnvVars(ctx, ouID, projectName, agentName, envName, emptyVars); err != nil {
						s.logger.Warn("failed to inject empty MCP env vars after teardown", "environment", envName, "err", err)
					}
					if firstEnvName != "" && envName == firstEnvName {
						if err := s.ocClient.UpdateComponentEnvVars(ctx, ouID, projectName, agentName, emptyVars); err != nil {
							s.logger.Warn("failed to bootstrap empty MCP env vars after teardown", "environment", envName, "err", err)
						}
					}
				}
			}
			delete(existingEnvMap, envName)
			continue
		}

		if !deployable {
			if err := s.provisionUnconfiguredMCPEnv(ctx, existingConfig, envUUID, envName, ouID, projectName, agentName,
				envTemplates, policy, firstEnvName, nil); err != nil {
				return nil, err
			}
			continue
		}

		if err := s.activateMCPMappingForEnv(ctx, existingConfig, sourceProxy, envUUID, envName, ouID,
			mcpActivationInputs{
				envTemplates: envTemplates,
				policy:       policy,
				firstEnvName: firstEnvName,
			}); err != nil {
			return nil, fmt.Errorf("failed to bind MCP proxy for environment %s: %w", envName, err)
		}
	}

	survivingEnvCount := len(req.EnvMappings)
	for envName, mapping := range existingEnvMap {
		isLastEnv := survivingEnvCount == 0
		if err := s.removeMCPMappingEnvironment(ctx, existingConfig, mapping, envName, ouID, projectName, agentName, envTemplates, policy, isLastEnv); err != nil {
			return nil, err
		}
	}

	// Re-pointed only once every environment above has been dealt with. Writing it earlier
	// would leave a half-applied proxy switch permanently unrepairable: the reference would
	// name the new proxy while the environments the loop never reached still had mapping
	// rows to the old one, and neither side's reconcile would claim them — the new proxy's
	// sees those environments as already mapped, and the old proxy's no longer recognises
	// the configuration as its own.
	//
	// A reconcile racing this update therefore acts on the OLD proxy, which is safe: the
	// loop above re-points anything it bound (see the sourceChanged branch).
	if err := s.setConfigMCPProxy(ctx, existingConfig, soleMCPProxyUUID(proxiesByEnv)); err != nil {
		return nil, err
	}

	// Detached onto its own goroutine, off the request path — cost scales
	// with the number of touched environments, and this is already a
	// best-effort step. See detachedRefreshContext for why it's built the way
	// it is.
	go func() {
		refreshCtx, cancel := detachedRefreshContext(ctx)
		defer cancel()
		s.refreshTouchedMCPEnvironments(refreshCtx, ouID, projectName, agentName, touchedEnvNames)
	}()

	return s.GetMCP(ctx, existingConfig.UUID, ouID, projectName, agentName)
}

// mcpRefreshTimeout bounds how long a detached refreshTouchedMCPEnvironments
// goroutine may run after its triggering request has already returned a
// response. The OpenChoreo HTTP client it calls through has no timeout of
// its own, so without this bound a single hung call would tie up the
// goroutine indefinitely; 30s matches the timeout convention already used
// elsewhere in this codebase for external-call bounds (Thunder's HTTP
// client).
const mcpRefreshTimeout = 30 * time.Second

// detachedRefreshContext derives the context a refreshTouchedMCPEnvironments
// goroutine runs with: WithoutCancel so the refresh survives the triggering
// request's own cancellation (it's deliberately best-effort work that
// outlives the response, not tied to the handler's lifecycle) while still
// carrying request-scoped values like a correlation ID, and WithTimeout so a
// hung external call can't run forever. Callers must defer the returned
// cancel func to release the timer once the goroutine finishes.
func detachedRefreshContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), mcpRefreshTimeout)
}

// refreshTouchedMCPEnvironments brings every given environment's live AgentID
// scope list in line with what it should now be, so an already-running pod
// gets rolled right away if the scope list actually changed — rather than
// only picking it up on its next deploy/promote. Uses ReconcileForEnvironment
// (not InjectForEnvironment) so touching an environment whose scopes didn't
// actually change (touchedEnvNames is the union of all existing and all
// requested mappings, so this includes plenty of no-ops) never causes a
// needless pod rollout. Best-effort: the caller runs this on a detached
// goroutine (see detachedRefreshContext) after the MCP config change itself
// already succeeded, so a refresh failure here must never turn that success
// into an error response — it's logged and the agent simply picks up the
// change on its next deploy/promote/rotation instead.
func (s *agentConfigurationService) refreshTouchedMCPEnvironments(ctx context.Context, ouID, projectName, agentName string, touchedEnvNames map[string]struct{}) {
	for envName := range touchedEnvNames {
		if err := s.agentIdentityInjection.ReconcileForEnvironment(ctx, ouID, projectName, agentName, envName); err != nil {
			s.logger.Warn("Failed to refresh agent identity credentials after MCP config change",
				"agentName", agentName, "envName", envName, "error", err)
		}
	}
}

// updateMCPConfigEnvironmentVariableNames renames the env vars an MCP configuration injects
// and carries the rename to every place the agent reads them from: the Component CR (the
// first environment's base) and each environment's ReleaseBinding.
//
// The live rewrite runs inside the same transaction as the DB rename, so a failure rolls the
// rename back instead of leaving the DB on the new names and the bindings on the old ones.
// That matters for retries: the diff below is computed against the persisted names, so a
// committed-but-unapplied rename would make every retry a no-op and strand the old names in
// the bindings for good. The OpenChoreo calls are idempotent (remove-then-upsert), so
// re-applying after a rollback is safe.
func (s *agentConfigurationService) updateMCPConfigEnvironmentVariableNames(
	ctx context.Context,
	config *models.AgentConfiguration,
	ouID, projectName, agentName string,
	uuidToEnvName map[string]string,
	policy placementPolicy,
	firstEnvName string,
	overrides []models.EnvironmentVariableConfig,
) error {
	var recovery *envVarRenameRecovery
	var originalVars []models.AgentEnvConfigVariable
	var attemptedTemplates []EnvConfigTemplate
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		agentVars, err := s.envVariableRepo.LockAndListByAgent(ctx, tx, ouID, projectName, agentName)
		if err != nil {
			return fmt.Errorf("failed to lock agent variable names: %w", err)
		}
		vars, err := s.envVariableRepo.ListByConfigForUpdate(ctx, tx, config.UUID)
		if err != nil {
			return fmt.Errorf("failed to load existing variable names: %w", err)
		}
		oldVarNames := make(map[string]string)
		for _, v := range vars {
			if _, ok := oldVarNames[v.VariableKey]; !ok {
				oldVarNames[v.VariableKey] = v.VariableName
			}
		}
		newTemplates, err := s.buildMCPMappingEnvironmentVariables(config.Name, mergeVarNameOverrides(oldVarNames, overrides))
		if err != nil {
			return errors.Join(utils.ErrInvalidInput, err)
		}

		changedOldKeys := renamedVarNames(oldVarNames, overrides)
		if len(changedOldKeys) == 0 {
			return nil
		}
		if err := rejectNamesOfOtherConfigs(config.UUID, newTemplates, agentVars); err != nil {
			return err
		}

		originalVars = vars
		attemptedTemplates = newTemplates
		keyNameMap := make(map[string]string, len(overrides))
		for _, ev := range overrides {
			keyNameMap[ev.Key] = ev.Name
		}
		if err := s.envVariableRepo.UpdateVariableNames(ctx, tx, config.UUID, keyNameMap); err != nil {
			return err
		}
		if err := tx.WithContext(ctx).Model(&models.AgentConfiguration{}).
			Where("uuid = ?", config.UUID).
			Update("updated_at", time.Now()).Error; err != nil {
			return fmt.Errorf("failed to bump MCP configuration updatedAt: %w", err)
		}

		if policy.external() {
			return nil
		}
		var applyErr error
		recovery, applyErr = s.applyRenamedMCPEnvVars(ctx, config, ouID, projectName, agentName, uuidToEnvName, firstEnvName,
			vars, newTemplates, changedOldKeys)
		return applyErr
	}); err != nil {
		// The callback can succeed while COMMIT fails. Keep the undo plan until
		// transaction completion; apply failures already compensate inside the callback.
		if recovery != nil {
			err = errors.Join(err, s.recoverEnvVarRenameAfterCommit(ctx, config.UUID, ouID, projectName, agentName,
				uuidToEnvName, originalVars, attemptedTemplates, recovery))
		}
		return fmt.Errorf("failed to update MCP environment variable names: %w", err)
	}
	return nil
}

// mergeVarNameOverrides is the configuration's stored names (key → name) with the requested
// renames applied over them.
func mergeVarNameOverrides(stored map[string]string, overrides []models.EnvironmentVariableConfig) []models.EnvironmentVariableConfig {
	merged := varNamesToOverrides(stored)
	for _, ev := range overrides {
		found := false
		for i := range merged {
			if merged[i].Key == ev.Key {
				merged[i].Name = ev.Name
				found = true
				break
			}
		}
		if !found {
			merged = append(merged, ev)
		}
	}
	return merged
}

// renamedVarNames is the stored names the requested overrides change.
func renamedVarNames(stored map[string]string, overrides []models.EnvironmentVariableConfig) []string {
	changed := make([]string, 0, len(overrides))
	for _, ev := range overrides {
		if old, ok := stored[ev.Key]; ok && old != ev.Name {
			changed = append(changed, old)
		}
	}
	return changed
}

// rejectNamesOfOtherConfigs refuses a rename to a name another of the agent's configurations
// stores. agentVars must be read under the agent's variable lock (LockAndListByAgent).
func rejectNamesOfOtherConfigs(configUUID uuid.UUID, templates []EnvConfigTemplate, agentVars []models.AgentEnvConfigVariable) error {
	for _, template := range templates {
		for _, v := range agentVars {
			if v.ConfigUUID != configUUID && v.VariableName == template.Name {
				return fmt.Errorf("%w: environment variable name %q belongs to another configuration", utils.ErrInvalidInput, template.Name)
			}
		}
	}
	return nil
}

// recoverEnvVarRenameAfterCommit runs when a rename's live rewrite succeeded but its
// transaction did not commit, or its COMMIT outcome is unknown. Under the agent's variable lock
// it undoes the rewrite only while the stored names are still the pre-rename ones. Once the
// rows have moved on, a later rename or this one's ambiguously successful COMMIT owns the live
// values, so only this attempt's names that are no longer stored are removed.
func (s *agentConfigurationService) recoverEnvVarRenameAfterCommit(ctx context.Context, configUUID uuid.UUID,
	ouID, projectName, agentName string, uuidToEnvName map[string]string,
	originalVars []models.AgentEnvConfigVariable, attemptedTemplates []EnvConfigTemplate, recovery *envVarRenameRecovery,
) error {
	recoveryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), envVarRenameApplyTimeout)
	defer cancel()
	return s.db.WithContext(recoveryCtx).Transaction(func(tx *gorm.DB) error {
		agentVars, lockErr := s.envVariableRepo.LockAndListByAgent(recoveryCtx, tx, ouID, projectName, agentName)
		if lockErr != nil {
			return lockErr
		}
		currentVars, lockErr := s.envVariableRepo.ListByConfigForUpdate(recoveryCtx, tx, configUUID)
		if lockErr != nil {
			return lockErr
		}
		recovery.protectedNames = make(map[string]bool)
		for _, v := range agentVars {
			if v.ConfigUUID != configUUID {
				recovery.protectedNames[v.VariableName] = true
			}
		}
		// Only undo while the persisted mapping still matches the pre-rename state.
		// A later rename or an ambiguously successful COMMIT owns its live values.
		if len(currentVars) != len(originalVars) {
			return s.removeOrphanedRenameKeys(recoveryCtx, ouID, projectName, agentName, uuidToEnvName, originalVars, agentVars, attemptedTemplates, recovery)
		}
		for _, old := range originalVars {
			matched := false
			for _, current := range currentVars {
				if old.EnvironmentUUID == current.EnvironmentUUID && old.VariableKey == current.VariableKey && old.VariableName == current.VariableName && old.SecretReference == current.SecretReference {
					matched = true
					break
				}
			}
			if !matched {
				return s.removeOrphanedRenameKeys(recoveryCtx, ouID, projectName, agentName, uuidToEnvName, originalVars, agentVars, attemptedTemplates, recovery)
			}
		}
		return recovery.undo()
	})
}

// removeOrphanedRenameKeys runs under the recovery row locks. Later renames own
// current values; remove only this attempt's keys that are no longer persisted.
func (s *agentConfigurationService) removeOrphanedRenameKeys(ctx context.Context, ouID, projectName, agentName string,
	envNames map[string]string, original, current []models.AgentEnvConfigVariable, templates []EnvConfigTemplate, recovery *envVarRenameRecovery,
) error {
	used := make(map[string]bool)
	for _, v := range current {
		used[v.VariableName] = true
	}
	keys := make([]string, 0, len(templates))
	for _, t := range templates {
		if !used[t.Name] {
			keys = append(keys, t.Name)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	// Restore only abandoned targets; persisted names belong to the winning rename.
	filterSaved := func(saved []client.EnvVar) []client.EnvVar {
		result := make([]client.EnvVar, 0, len(saved))
		for _, v := range saved {
			if !used[v.Key] {
				result = append(result, v)
			}
		}
		return result
	}
	steps := []func(context.Context) error{func(stepCtx context.Context) error {
		if err := s.ocClient.RemoveComponentEnvironmentVariables(stepCtx, ouID, projectName, agentName, keys); err != nil {
			return fmt.Errorf("failed to remove orphaned renamed Component keys: %w", err)
		}
		return nil
	}, func(stepCtx context.Context) error {
		if saved := filterSaved(recovery.componentTargets); len(saved) > 0 {
			return s.ocClient.UpdateComponentEnvVars(stepCtx, ouID, projectName, agentName, saved)
		}
		return nil
	}}
	seen := make(map[string]bool)
	for _, v := range original {
		env := envNames[v.EnvironmentUUID.String()]
		if env == "" || seen[env] {
			continue
		}
		seen[env] = true
		steps = append(steps, func(stepCtx context.Context) error {
			if err := s.ocClient.ReplaceReleaseBindingEnvVars(stepCtx, ouID, projectName, agentName, env, keys, filterSaved(recovery.bindingTargets[env])); err != nil {
				return fmt.Errorf("failed to remove orphaned renamed keys in environment %s: %w", env, err)
			}
			return nil
		})
	}
	return s.rollbackEnvVarRename(ctx, steps)
}

// envVarRenameRecovery retains a rename's undo plan and pre-existing rename targets through COMMIT.
type envVarRenameRecovery struct {
	undo             func() error
	componentTargets []client.EnvVar
	bindingTargets   map[string][]client.EnvVar
	protectedNames   map[string]bool
}

// envVarRenameApplyTimeout bounds the whole live-rewrite phase of an LLM or MCP env var rename. That
// phase runs while the caller's transaction holds the configuration's variable rows locked
// (the lock is what serialises concurrent renames), so it must not inherit the OpenChoreo
// client's per-attempt timeout times its retries times the number of environments. On
// expiry the rename compensates attempted writes with a separate bounded deadline, then
// rolls back the DB and releases the lock. Apply and compensation each have this
// budget: together they may hold the agent lock and DB connection for about 60s
// at the default 30s timeout, excluding database work. A var so tests can shorten it.
var envVarRenameApplyTimeout = mcpRefreshTimeout

// applyRenamedMCPEnvVars rewrites the agent's live MCP env vars under their new names. Every
// environment the configuration has variable rows for is rebuilt from that environment's own
// mapping — its own gateway URL and its own SecretReference — never copied from another
// environment. Every value is resolved before the first write, so a resolution failure leaves
// the Component CR and all ReleaseBindings untouched. If a write fails, attempted live
// rewrites are compensated with the persisted names before the caller rolls the DB back.
// On success the returned undo function remains available until the DB commit succeeds.
func (s *agentConfigurationService) applyRenamedMCPEnvVars(
	ctx context.Context,
	config *models.AgentConfiguration,
	ouID, projectName, agentName string,
	uuidToEnvName map[string]string,
	firstEnvName string,
	vars []models.AgentEnvConfigVariable,
	newTemplates []EnvConfigTemplate,
	changedOldKeys []string,
) (recovery *envVarRenameRecovery, applyErr error) {
	ctx, cancel := context.WithTimeout(ctx, envVarRenameApplyTimeout)
	defer cancel()

	// Loaded through the mapping repository rather than read off config.EnvMCPMappings:
	// its preloads include the proxy's endpoint → environment bindings, which is where
	// each environment's gateway artifact is resolved from.
	mappings, err := s.envMCPMappingRepo.ListByConfig(ctx, config.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list MCP env mappings: %w", err)
	}
	mappingByEnv := make(map[uuid.UUID]*models.EnvAgentMCPMapping, len(mappings))
	for i := range mappings {
		mappingByEnv[mappings[i].EnvironmentUUID] = &mappings[i]
	}
	secretRefByEnv := make(map[uuid.UUID]string)
	oldTemplatesByEnv := make(map[uuid.UUID][]EnvConfigTemplate)
	envUUIDs := make([]uuid.UUID, 0)
	for _, v := range vars {
		oldTemplatesByEnv[v.EnvironmentUUID] = append(oldTemplatesByEnv[v.EnvironmentUUID], EnvConfigTemplate{
			Key: v.VariableKey, Name: v.VariableName, IsSecret: v.VariableKey == "apikey",
			Value: "", SecretReference: "",
		})
		if _, seen := secretRefByEnv[v.EnvironmentUUID]; !seen {
			envUUIDs = append(envUUIDs, v.EnvironmentUUID)
			secretRefByEnv[v.EnvironmentUUID] = ""
		}
		if v.SecretReference != "" {
			secretRefByEnv[v.EnvironmentUUID] = v.SecretReference
		}
	}

	type envRewrite struct {
		envName string
		envVars []client.EnvVar
		oldVars []client.EnvVar
	}
	rewrites := make([]envRewrite, 0, len(envUUIDs))
	for _, envUUID := range envUUIDs {
		envName := uuidToEnvName[envUUID.String()]
		if envName == "" {
			continue
		}
		proxyURL := ""
		if mapping, ok := mappingByEnv[envUUID]; ok {
			proxyURL, err = s.renamedMCPProxyURL(ctx, config, mapping, envName, ouID)
			if err != nil {
				return nil, err
			}
		}
		rewrites = append(rewrites, envRewrite{
			envName: envName,
			envVars: buildRenamedMCPEnvVars(newTemplates, proxyURL, secretRefByEnv[envUUID]),
			oldVars: buildRenamedMCPEnvVars(oldTemplatesByEnv[envUUID], proxyURL, secretRefByEnv[envUUID]),
		})
	}

	newKeys := make([]string, 0, len(newTemplates))
	for _, template := range newTemplates {
		newKeys = append(newKeys, template.Name)
	}
	firstRewrite := -1
	for i, rw := range rewrites {
		if firstEnvName != "" && rw.envName == firstEnvName {
			firstRewrite = i
			break
		}
	}
	// Reject occupied rename targets before any writes. Only names already owned
	// by this configuration may be reused; agent-defined variables must survive
	// both a rename and subsequent configuration deletion.
	baseVars, err := s.ocClient.GetComponentBaseEnvVars(ctx, ouID, agentName)
	if err != nil {
		return nil, fmt.Errorf("failed to read Component MCP variables: %w", err)
	}
	ownedNames := make(map[string]bool, len(vars))
	for _, v := range vars {
		ownedNames[v.VariableName] = true
	}
	targetNames := make(map[string]bool, len(newTemplates))
	for _, template := range newTemplates {
		if !ownedNames[template.Name] {
			targetNames[template.Name] = true
		}
	}
	for _, v := range baseVars {
		if targetNames[v.Key] {
			return nil, fmt.Errorf("%w: environment variable %q already exists on the agent", utils.ErrInvalidInput, v.Key)
		}
	}
	targets := &envVarRenameRecovery{undo: nil, componentTargets: nil, bindingTargets: make(map[string][]client.EnvVar), protectedNames: nil}
	for i := range rewrites {
		rw := &rewrites[i]
		liveVars, err := s.ocClient.GetComponentConfigurations(ctx, ouID, projectName, agentName, rw.envName)
		if err != nil {
			return nil, fmt.Errorf("failed to snapshot MCP rename targets in environment %s: %w", rw.envName, err)
		}
		for _, v := range liveVars {
			if !targetNames[v.Key] {
				continue
			}
			return nil, fmt.Errorf("%w: environment variable %q already exists in environment %s", utils.ErrInvalidInput, v.Key, rw.envName)
		}
	}
	var componentOldVars, componentNewVars []client.EnvVar
	if firstRewrite >= 0 {
		componentNewVars = rewrites[firstRewrite].envVars
		for _, v := range rewrites[firstRewrite].oldVars {
			if !targetNames[v.Key] {
				componentOldVars = append(componentOldVars, v)
			}
		}
	} else {
		renames := make(map[string]string)
		for _, v := range vars {
			for _, template := range newTemplates {
				if v.VariableKey == template.Key && v.VariableName != template.Name {
					renames[v.VariableName] = template.Name
				}
			}
		}
		for _, v := range baseVars {
			if name, ok := renames[v.Key]; ok {
				componentOldVars = append(componentOldVars, v)
				v.Key = name
				componentNewVars = append(componentNewVars, v)
			}
		}
	}
	for _, v := range baseVars {
		if targetNames[v.Key] {
			componentOldVars = append(componentOldVars, v)
			targets.componentTargets = append(targets.componentTargets, v)
		}
	}
	componentNewKeys := make([]string, 0, len(componentNewVars))
	for _, v := range componentNewVars {
		componentNewKeys = append(componentNewKeys, v.Key)
	}
	attemptedBindings := 0
	componentTouched := false
	rollbackLive := func() error {
		// A different configuration may claim an abandoned target after a failed
		// COMMIT. Recovery must preserve that winner even when our rows are unchanged.
		filterKeys := func(keys []string) []string {
			result := make([]string, 0, len(keys))
			for _, key := range keys {
				if !targets.protectedNames[key] {
					result = append(result, key)
				}
			}
			return result
		}
		filterVars := func(values []client.EnvVar) []client.EnvVar {
			result := make([]client.EnvVar, 0, len(values))
			for _, v := range values {
				if !targets.protectedNames[v.Key] {
					result = append(result, v)
				}
			}
			return result
		}
		// A failed request may already have reached OpenChoreo. Include the failed
		// write in compensation, and retain this plan through database COMMIT.
		steps := make([]func(context.Context) error, 0, attemptedBindings+2)
		for i := attemptedBindings - 1; i >= 0; i-- {
			rw := rewrites[i]
			steps = append(steps, func(rollbackCtx context.Context) error {
				if err := s.ocClient.ReplaceReleaseBindingEnvVars(rollbackCtx, ouID, projectName, agentName, rw.envName, filterKeys(newKeys), filterVars(rw.oldVars)); err != nil {
					return fmt.Errorf("failed to restore MCP env vars in ReleaseBinding for environment %s: %w", rw.envName, err)
				}
				return nil
			})
		}
		if componentTouched {
			steps = append(steps, func(rollbackCtx context.Context) error {
				if err := s.ocClient.RemoveComponentEnvironmentVariables(rollbackCtx, ouID, projectName, agentName, filterKeys(componentNewKeys)); err != nil {
					return fmt.Errorf("failed to remove renamed MCP env vars from Component during rollback: %w", err)
				}
				return nil
			}, func(rollbackCtx context.Context) error {
				if err := s.ocClient.UpdateComponentEnvVars(rollbackCtx, ouID, projectName, agentName, filterVars(componentOldVars)); err != nil {
					return fmt.Errorf("failed to restore MCP env vars in Component: %w", err)
				}
				return nil
			})
		}
		return s.rollbackEnvVarRename(ctx, steps)
	}
	defer func() {
		if applyErr != nil {
			applyErr = errors.Join(applyErr, rollbackLive())
		}
	}()

	// Preserve the saved base values when the first environment has been removed.
	if len(componentNewVars) > 0 {
		componentTouched = true
		if err := s.ocClient.RemoveComponentEnvironmentVariables(ctx, ouID, projectName, agentName, changedOldKeys); err != nil {
			return nil, fmt.Errorf("failed to remove old MCP env vars from Component: %w", err)
		}
	}
	if firstRewrite < 0 && componentTouched {
		if err := s.ocClient.UpdateComponentEnvVars(ctx, ouID, projectName, agentName, componentNewVars); err != nil {
			return nil, fmt.Errorf("failed to rename saved Component MCP variables: %w", err)
		}
	}
	for _, rw := range rewrites {
		attemptedBindings++
		if err := s.ocClient.ReplaceReleaseBindingEnvVars(ctx, ouID, projectName, agentName, rw.envName, changedOldKeys, rw.envVars); err != nil {
			return nil, fmt.Errorf("failed to replace MCP env vars in ReleaseBinding for environment %s: %w", rw.envName, err)
		}
		if firstEnvName != "" && rw.envName == firstEnvName {
			if err := s.ocClient.UpdateComponentEnvVars(ctx, ouID, projectName, agentName, rw.envVars); err != nil {
				return nil, fmt.Errorf("failed to update Component with renamed MCP env vars: %w", err)
			}
		}
	}
	targets.undo = rollbackLive
	return targets, nil
}

// updateLLMConfigEnvironmentVariableNames renames the env vars an LLM configuration injects
// and carries the rename to every place the agent reads them from: the Component CR (the
// first environment's base) and each environment's ReleaseBinding.
//
// As for MCP configurations (updateMCPConfigEnvironmentVariableNames), the live rewrite runs
// inside the transaction that renames the rows, so any failure is returned and rolls the
// rename back, and the undo plan is kept until COMMIT: if COMMIT fails after the live rewrite,
// recoverEnvVarRenameAfterCommit undoes it. The rename used to be committed first and carried
// to the deployment best-effort: an environment that failed or was skipped was only logged,
// the caller was told the update succeeded, and because the diff is computed against the
// stored names, retrying the same rename found nothing to do and left the agent on the old
// names for good.
//
// keptEnvs is the set of environments the same request keeps; nil keeps them all. Gateways and
// providers are looked up before the transaction opens (resolveLLMRenameEnvs).
func (s *agentConfigurationService) updateLLMConfigEnvironmentVariableNames(
	ctx context.Context,
	config *models.AgentConfiguration,
	ouID, projectName, agentName string,
	uuidToEnvName map[string]string,
	policy placementPolicy,
	overrides []models.EnvironmentVariableConfig,
	keptEnvs map[string]bool,
) error {
	// An external agent reads its configuration from AMS, not from injected variables.
	var envs []llmRenameEnv
	if !policy.external() {
		envs = s.resolveLLMRenameEnvs(ctx, config, ouID, uuidToEnvName, keptEnvs)
	}
	var recovery *envVarRenameRecovery
	var originalVars []models.AgentEnvConfigVariable
	var attemptedTemplates []EnvConfigTemplate
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		// The agent-wide lock an MCP rename takes too: renames of any of the agent's
		// configurations are serialised, and a name another configuration holds is refused.
		agentVars, err := s.envVariableRepo.LockAndListByAgent(ctx, tx, ouID, projectName, agentName)
		if err != nil {
			return fmt.Errorf("failed to lock agent variable names: %w", err)
		}
		vars, err := s.envVariableRepo.ListByConfigForUpdate(ctx, tx, config.UUID)
		if err != nil {
			return fmt.Errorf("failed to load existing variable names: %w", err)
		}
		// Key → name from the locked rows (first occurrence wins per key).
		oldVarNames := make(map[string]string)
		for _, v := range vars {
			if _, ok := oldVarNames[v.VariableKey]; !ok {
				oldVarNames[v.VariableKey] = v.VariableName
			}
		}
		// Only the variables this config actually has: a legacy config has no provider
		// variable, and its would-be default name must not reject a valid rename.
		keys := persistedLLMEnvVarKeys(oldVarNames)
		newTemplates, err := s.buildEnvironmentVariablesForKeys(config.Name, mergeVarNameOverrides(oldVarNames, overrides), keys)
		if err != nil {
			return errors.Join(utils.ErrInvalidInput, err)
		}
		changedOldKeys := renamedVarNames(oldVarNames, overrides)
		if len(changedOldKeys) > 0 {
			if err := rejectNamesOfOtherConfigs(config.UUID, newTemplates, agentVars); err != nil {
				return err
			}
		}

		keyNameMap := make(map[string]string, len(overrides))
		for _, ev := range overrides {
			keyNameMap[ev.Key] = ev.Name
		}
		if err := s.envVariableRepo.UpdateVariableNames(ctx, tx, config.UUID, keyNameMap); err != nil {
			return err
		}
		if len(changedOldKeys) == 0 || policy.external() {
			return nil
		}
		originalVars, attemptedTemplates = vars, newTemplates
		var applyErr error
		recovery, applyErr = s.applyRenamedLLMEnvVars(ctx, ouID, projectName, agentName, envs, vars, newTemplates, changedOldKeys)
		return applyErr
	}); err != nil {
		// The callback can succeed while COMMIT fails. Keep the undo plan until
		// transaction completion; apply failures already compensate inside the callback.
		if recovery != nil {
			err = errors.Join(err, s.recoverEnvVarRenameAfterCommit(ctx, config.UUID, ouID, projectName, agentName,
				uuidToEnvName, originalVars, attemptedTemplates, recovery))
		}
		return err
	}
	return nil
}

// llmRenameEnv is one environment's values for an LLM env var rename. They are looked up before
// the rename transaction opens: the lookups take their own connection from the shared pool, and
// taking one while the transaction holds another can wait forever on a pool capped by
// DB_MAX_OPEN_COUNT.
type llmRenameEnv struct {
	envUUID        uuid.UUID
	envName        string
	proxyContext   *string
	gateway        *models.Gateway
	providerHandle string
	// err is why the environment's values could not be resolved. providerErr is why its
	// provider variable could not be, which matters only where the environment tracks it.
	err         error
	providerErr error
	// removed reports that the same request drops the environment from the configuration.
	removed bool
}

// resolveLLMRenameEnvs looks up, for every environment the configuration is mapped to, the
// gateway its proxy is placed on and its provider's template handle. A failure is kept with the
// environment rather than returned: it only fails a rename that has to rewrite there.
func (s *agentConfigurationService) resolveLLMRenameEnvs(ctx context.Context, config *models.AgentConfiguration,
	ouID string, uuidToEnvName map[string]string, keptEnvs map[string]bool,
) []llmRenameEnv {
	envs := make([]llmRenameEnv, 0, len(config.EnvMappings))
	for i := range config.EnvMappings {
		mapping := &config.EnvMappings[i]
		envName := uuidToEnvName[mapping.EnvironmentUUID.String()]
		if envName == "" {
			// The environment was deleted: nothing is deployed there to rewrite.
			continue
		}
		env := llmRenameEnv{
			envUUID: mapping.EnvironmentUUID, envName: envName, proxyContext: nil, gateway: nil, providerHandle: "",
			err: nil, providerErr: nil, removed: keptEnvs != nil && !keptEnvs[envName],
		}
		if mapping.LLMProxy == nil {
			env.err = fmt.Errorf("no LLM proxy found for environment %s", envName)
			envs = append(envs, env)
			continue
		}
		env.proxyContext = mapping.LLMProxy.Configuration.Context
		gateway, err := s.llmProxyGateway(ctx, platformAgentPolicy, mapping.LLMProxy.Handle, ouID, mapping.EnvironmentUUID)
		if err != nil {
			env.err = fmt.Errorf("failed to resolve the gateway for environment %s: %w", envName, err)
		}
		env.gateway = gateway
		env.providerHandle, err = s.lookupProviderTemplateHandle(mapping.LLMProxy.Configuration.Provider, ouID)
		if err != nil {
			env.providerErr = fmt.Errorf("environment %s: %w", envName, err)
		}
		envs = append(envs, env)
	}
	return envs
}

// envVars is the environment's LLM env vars under the names in templates, for the variables
// rows (the environment's stored variables) track.
func (env *llmRenameEnv) envVars(templates []EnvConfigTemplate, rows []models.AgentEnvConfigVariable) ([]client.EnvVar, error) {
	if env.err != nil {
		return nil, env.err
	}
	// The persisted SecretReference, not one derived from the (mutable) config name.
	secretRefName := ""
	for _, v := range rows {
		if v.SecretReference != "" {
			secretRefName = v.SecretReference
			break
		}
	}
	if secretRefName == "" {
		return nil, fmt.Errorf("no stored API key reference for environment %s", env.envName)
	}
	// Templates are config-wide, but the rows are per environment: an environment added
	// after the provider variable shipped has the row, an older one does not. Inject only
	// what this environment tracks so later renames can manage it.
	tracked := templatesTrackedIn(templates, rows)
	for _, t := range tracked {
		if t.Key == "provider" && env.providerErr != nil {
			// Writing the variable without its value would drop it under the new name.
			return nil, env.providerErr
		}
	}
	envVars, err := internalLLMEnvVars(tracked, env.gateway, env.proxyContext, secretRefName, env.providerHandle)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve the proxy URL for environment %s: %w", env.envName, err)
	}
	return envVars, nil
}

// applyRenamedLLMEnvVars rewrites the agent's live LLM env vars under their new names. Every
// value is resolved before the first write. An environment the request keeps whose values
// cannot be resolved fails the rename with nothing written; one the request removes only loses
// the old names, since processEnvRemoval removes the new ones afterwards. A name the rename
// would write that the agent already uses for something else is refused before any write, as
// for MCP configurations.
//
// The entries each write replaces are read first, from the ReleaseBinding itself rather than
// what it inherits. If a write fails, every write already made, and the failed one, is put back:
// each ReleaseBinding and the Component get the exact entries they held, and a name they did not
// hold themselves is removed. On success the undo plan is returned to
// be kept until COMMIT.
func (s *agentConfigurationService) applyRenamedLLMEnvVars(
	ctx context.Context,
	ouID, projectName, agentName string,
	envs []llmRenameEnv,
	vars []models.AgentEnvConfigVariable,
	newTemplates []EnvConfigTemplate,
	changedOldKeys []string,
) (recovery *envVarRenameRecovery, applyErr error) {
	ctx, cancel := context.WithTimeout(ctx, envVarRenameApplyTimeout)
	defer cancel()

	// The first environment's values also live on the Component CR. A project with no
	// pipeline has no first environment (as in agentDeploymentShape); any other lookup
	// failure would leave the Component on the old names, so it fails the rename.
	firstEnvName := ""
	pipeline, err := s.ocClient.GetProjectDeploymentPipeline(ctx, ouID, projectName)
	switch {
	case err == nil && pipeline != nil:
		firstEnvName = client.FindFirstEnvironment(pipeline.PromotionPaths)
	case err != nil && !errors.Is(err, utils.ErrProjectNotFound) && !errors.Is(err, utils.ErrDeploymentPipelineNotFound):
		return nil, fmt.Errorf("failed to get deployment pipeline for project %s: %w", projectName, err)
	}

	rowsByEnv := make(map[uuid.UUID][]models.AgentEnvConfigVariable)
	for _, v := range vars {
		rowsByEnv[v.EnvironmentUUID] = append(rowsByEnv[v.EnvironmentUUID], v)
	}
	type envRewrite struct {
		envName string
		newVars []client.EnvVar
		// touched is every name the rewrite removes or writes; saved is what the binding
		// held under those names before it.
		touched []string
		saved   []client.EnvVar
	}
	rewrites := make([]envRewrite, 0, len(envs))
	for i := range envs {
		env := &envs[i]
		newVars, err := env.envVars(newTemplates, rowsByEnv[env.envUUID])
		if err != nil {
			if !env.removed {
				return nil, err
			}
			// Left as it is: if the update fails before the removal step, the environment stays
			// mapped and must keep working. The removal step clears its old names.
			s.logger.Warn("Leaving the LLM env var names of an environment the update removes to the removal step",
				"environment", env.envName, "err", err)
			continue
		}
		rewrites = append(rewrites, envRewrite{
			envName: env.envName, newVars: newVars, touched: envVarKeysWith(changedOldKeys, newVars), saved: nil,
		})
	}

	// Refuse rename targets that are already in use, before any write. Only names this
	// configuration already holds may be reused: an agent-defined variable must survive both
	// the rename and a later deletion of the configuration.
	owned := make(map[string]bool, len(vars))
	for _, v := range vars {
		owned[v.VariableName] = true
	}
	targets := make(map[string]bool, len(newTemplates))
	for _, t := range newTemplates {
		if !owned[t.Name] {
			targets[t.Name] = true
		}
	}
	baseVars, err := s.ocClient.GetComponentBaseEnvVars(ctx, ouID, agentName)
	if err != nil {
		return nil, fmt.Errorf("failed to read the agent's Component variables: %w", err)
	}
	for _, v := range baseVars {
		if targets[v.Key] {
			return nil, fmt.Errorf("%w: environment variable %q already exists on the agent", utils.ErrInvalidInput, v.Key)
		}
	}
	for i := range rewrites {
		rw := &rewrites[i]
		// A name is in use if the agent sees it in the environment, whether the binding sets it
		// or inherits it from the Workload.
		live, err := s.ocClient.GetComponentConfigurations(ctx, ouID, projectName, agentName, rw.envName)
		if err != nil {
			return nil, fmt.Errorf("failed to read the variables of environment %s: %w", rw.envName, err)
		}
		for _, v := range live {
			if targets[v.Key] {
				return nil, fmt.Errorf("%w: environment variable %q already exists in environment %s", utils.ErrInvalidInput, v.Key, rw.envName)
			}
		}
		// What to restore is only what the binding sets itself: a name it inherits must stay
		// absent from it, or the binding would mask later changes to the Workload's value.
		own, err := s.ocClient.GetReleaseBindingEnvVars(ctx, ouID, agentName, rw.envName)
		if err != nil {
			return nil, fmt.Errorf("failed to read the ReleaseBinding variables of environment %s: %w", rw.envName, err)
		}
		touched := make(map[string]bool, len(rw.touched))
		for _, name := range rw.touched {
			touched[name] = true
		}
		for _, v := range own {
			if touched[v.Key] {
				rw.saved = append(rw.saved, v)
			}
		}
	}

	// The Component carries the first environment's values. With no first environment to take
	// them from (no pipeline, not mapped, or removed and unresolvable), it keeps its own values
	// under the new names.
	firstRewrite := -1
	for i, rw := range rewrites {
		if firstEnvName != "" && rw.envName == firstEnvName && len(rw.newVars) > 0 {
			firstRewrite = i
			break
		}
	}
	var componentNewVars []client.EnvVar
	if firstRewrite >= 0 {
		componentNewVars = rewrites[firstRewrite].newVars
	} else {
		renames := make(map[string]string)
		for _, v := range vars {
			for _, t := range newTemplates {
				if v.VariableKey == t.Key && v.VariableName != t.Name {
					renames[v.VariableName] = t.Name
				}
			}
		}
		for _, v := range baseVars {
			if name, ok := renames[v.Key]; ok {
				v.Key = name
				componentNewVars = append(componentNewVars, v)
			}
		}
	}
	componentTouched := envVarKeysWith(changedOldKeys, componentNewVars)
	touched := make(map[string]bool, len(componentTouched))
	for _, name := range componentTouched {
		touched[name] = true
	}
	var componentSaved []client.EnvVar
	for _, v := range baseVars {
		if touched[v.Key] {
			componentSaved = append(componentSaved, v)
		}
	}

	attempted := 0
	componentWritten := false
	// The rewrite writes no name the agent already used, so no pre-existing target needs saving.
	plan := &envVarRenameRecovery{undo: nil, componentTargets: nil, bindingTargets: make(map[string][]client.EnvVar), protectedNames: nil}
	rollbackLive := func() error {
		// A different configuration may claim an abandoned name after a failed COMMIT
		// (recoverEnvVarRenameAfterCommit): leave the values it now owns alone.
		filterKeys := func(keys []string) []string {
			result := make([]string, 0, len(keys))
			for _, key := range keys {
				if !plan.protectedNames[key] {
					result = append(result, key)
				}
			}
			return result
		}
		filterVars := func(values []client.EnvVar) []client.EnvVar {
			result := make([]client.EnvVar, 0, len(values))
			for _, v := range values {
				if !plan.protectedNames[v.Key] {
					result = append(result, v)
				}
			}
			return result
		}
		// A failed request may already have reached OpenChoreo, so the failed write is
		// compensated too.
		steps := make([]func(context.Context) error, 0, attempted+2)
		for i := attempted - 1; i >= 0; i-- {
			rw := rewrites[i]
			steps = append(steps, func(rollbackCtx context.Context) error {
				if err := s.ocClient.ReplaceReleaseBindingEnvVars(rollbackCtx, ouID, projectName, agentName, rw.envName,
					filterKeys(rw.touched), filterVars(rw.saved)); err != nil {
					return fmt.Errorf("failed to restore env vars in ReleaseBinding for environment %s: %w", rw.envName, err)
				}
				return nil
			})
		}
		if componentWritten {
			steps = append(steps, func(rollbackCtx context.Context) error {
				if err := s.ocClient.RemoveComponentEnvironmentVariables(rollbackCtx, ouID, projectName, agentName, filterKeys(componentTouched)); err != nil {
					return fmt.Errorf("failed to remove renamed env vars from Component during rollback: %w", err)
				}
				return nil
			}, func(rollbackCtx context.Context) error {
				saved := filterVars(componentSaved)
				if len(saved) == 0 {
					return nil
				}
				if err := s.ocClient.UpdateComponentEnvVars(rollbackCtx, ouID, projectName, agentName, saved); err != nil {
					return fmt.Errorf("failed to restore env vars in Component: %w", err)
				}
				return nil
			})
		}
		return s.rollbackEnvVarRename(ctx, steps)
	}
	defer func() {
		if applyErr != nil {
			applyErr = errors.Join(applyErr, rollbackLive())
		}
	}()

	componentWritten = true
	if err := s.ocClient.RemoveComponentEnvironmentVariables(ctx, ouID, projectName, agentName, changedOldKeys); err != nil {
		return nil, fmt.Errorf("failed to remove old env vars from Component: %w", err)
	}
	if firstRewrite < 0 && len(componentNewVars) > 0 {
		if err := s.ocClient.UpdateComponentEnvVars(ctx, ouID, projectName, agentName, componentNewVars); err != nil {
			return nil, fmt.Errorf("failed to rename the Component's env vars: %w", err)
		}
	}
	// Remove and add in one ReleaseBinding Get/Update cycle per environment: separate calls
	// conflict on the resource version.
	for i, rw := range rewrites {
		attempted++
		if err := s.ocClient.ReplaceReleaseBindingEnvVars(ctx, ouID, projectName, agentName, rw.envName, changedOldKeys, rw.newVars); err != nil {
			return nil, fmt.Errorf("failed to replace env vars in ReleaseBinding for environment %s: %w", rw.envName, err)
		}
		if i == firstRewrite {
			if err := s.ocClient.UpdateComponentEnvVars(ctx, ouID, projectName, agentName, componentNewVars); err != nil {
				return nil, fmt.Errorf("failed to update Component with renamed env vars: %w", err)
			}
		}
	}
	plan.undo = rollbackLive
	return plan, nil
}

// envVarKeysWith is names followed by the keys of vars that are not already among them.
func envVarKeysWith(names []string, vars []client.EnvVar) []string {
	result := append(make([]string, 0, len(names)+len(vars)), names...)
	for _, v := range vars {
		if !slices.Contains(result, v.Key) {
			result = append(result, v.Key)
		}
	}
	return result
}

// rollbackEnvVarRename gives each remaining restoration attempt a share of a
// fixed total budget. A hung environment cannot consume the time reserved for
// healthy bindings or the Component. Cancellation of the original request does
// not cancel recovery.
func (s *agentConfigurationService) rollbackEnvVarRename(ctx context.Context, steps []func(context.Context) error) error {
	rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), envVarRenameApplyTimeout)
	defer cancel()
	deadline, _ := rollbackCtx.Deadline()
	var restoreErr error
	for i, step := range steps {
		stepCtx, stepCancel := context.WithTimeout(rollbackCtx, time.Until(deadline)/time.Duration(len(steps)-i))
		err := step(stepCtx)
		stepCancel()
		restoreErr = errors.Join(restoreErr, err)
	}
	return restoreErr
}

// renamedMCPProxyURL resolves the gateway URL a mapping's environment serves the proxy on.
// A mapping whose proxy no longer has an endpoint bound to that environment resolves to an
// empty URL, the same value the environment would get on deploy or promotion; a failure to
// look up the gateway itself is returned so the rename rolls back rather than blanking a
// working URL.
func (s *agentConfigurationService) renamedMCPProxyURL(
	ctx context.Context, config *models.AgentConfiguration, mapping *models.EnvAgentMCPMapping, envName, ouID string,
) (string, error) {
	if mapping.MCPProxy == nil {
		return "", fmt.Errorf("MCP proxy not found for mapping in environment %s", envName)
	}
	proxy := mapping.MCPProxy
	sharedArtifactUUID := mcpProxyEnvArtifactUUID(proxy, mapping.EnvironmentUUID.String())
	if sharedArtifactUUID == uuid.Nil && s.mcpProxyRepo != nil && mapping.MCPProxyUUID != uuid.Nil {
		var err error
		proxy, err = s.mcpProxyRepo.GetByUUID(ctx, mapping.MCPProxyUUID.String(), ouID)
		if err != nil {
			return "", fmt.Errorf("failed to resolve MCP proxy for environment %s: %w", envName, err)
		}
		sharedArtifactUUID = mcpProxyEnvArtifactUUID(proxy, mapping.EnvironmentUUID.String())
	}
	if sharedArtifactUUID == uuid.Nil {
		s.logger.Warn("MCP proxy has no endpoint bound to environment; renamed URL env var will be empty", "environment", envName)
		return "", nil
	}
	gateway, err := s.mcpArtifactGateway(ctx, platformAgentPolicy, proxy, sharedArtifactUUID, ouID, mapping.EnvironmentUUID)
	if errors.Is(err, errMCPGatewayNotManaged) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("failed to resolve MCP gateway for environment %s: %w", envName, err)
	}
	handle := mcpMappingProxyName(config.ProjectName, config.AgentID, config.Name, envName)
	deployedProxy := buildAgentMCPConfigProxy(config, mapping, proxy, envName, ouID, handle)
	return buildMCPProxyURL(gateway, deployedProxy.Configuration), nil
}

// buildRenamedMCPEnvVars emits every template, matching BuildSystemManagedEnvVarsFromConfig
// (what deploy and promotion inject): the API key references the environment's own
// SecretReference under the fixed api-key property, and a variable with nothing to point at
// is emitted empty rather than dropped, so no old-named copy is left to stand in for it.
func buildRenamedMCPEnvVars(templates []EnvConfigTemplate, proxyURL, secretRefName string) []client.EnvVar {
	envVars := make([]client.EnvVar, 0, len(templates))
	for _, t := range templates {
		envVar := client.EnvVar{Key: t.Name}
		switch {
		case t.Key == "apikey" && secretRefName != "":
			envVar.ValueFrom = &client.EnvVarValueFrom{
				SecretKeyRef: &client.SecretKeyRef{
					Name: secretRefName,
					Key:  secretmanagersvc.SecretKeyAPIKey,
				},
			}
		case t.Key == "url":
			envVar.Value = proxyURL
		}
		envVars = append(envVars, envVar)
	}
	return envVars
}

func (s *agentConfigurationService) refreshAllMCPMappings(ctx context.Context, config *models.AgentConfiguration, ouID string, uuidToEnvName map[string]string,
	envTemplates []EnvConfigTemplate, policy placementPolicy, firstEnvName string,
) error {
	for i := range config.EnvMCPMappings {
		mapping := &config.EnvMCPMappings[i]
		envName := uuidToEnvName[mapping.EnvironmentUUID.String()]
		if envName == "" || mapping.MCPProxy == nil {
			continue
		}
		if mcpProxyEnvArtifactUUID(mapping.MCPProxy, mapping.EnvironmentUUID.String()) == uuid.Nil {
			s.logger.Warn("skipping MCP mapping refresh; missing shared artifact", "environment", envName)
			continue
		}
		handle := mcpMappingProxyName(config.ProjectName, config.AgentID, config.Name, envName)
		artifactName := handle
		version := mcpProxyArtifactVersion(mapping.MCPProxy)
		if err := s.updateExistingMCPMapping(ctx, config, mapping, mapping.MCPProxy, envName, ouID, handle, artifactName, version, false); err != nil {
			return err
		}
		if err := s.reconcileMCPMappingCredentials(ctx, config, mapping, mapping.MCPProxy, envName, ouID, envTemplates, policy, firstEnvName); err != nil {
			return err
		}
		// No per-agent gateway deployment: the proxy owns the single per-environment
		// artifact. We only refresh the injected env vars (URL / api key reference).
		if !policy.external() {
			if err := s.injectMCPMappingEnvVars(ctx, config, mapping, mapping.MCPProxy, envName, ouID, envTemplates, firstEnvName); err != nil {
				s.logger.Warn("failed to inject refreshed MCP mapping env vars", "environment", envName, "err", err)
			}
		}
	}
	return nil
}

func (s *agentConfigurationService) updateExistingMCPMapping(ctx context.Context, config *models.AgentConfiguration, mapping *models.EnvAgentMCPMapping,
	sourceProxy *models.MCPProxy, envName, ouID, handle, artifactName, version string, redeploy bool,
) error {
	mapping.MCPProxyUUID = sourceProxy.UUID
	mapping.MCPProxy = sourceProxy
	deployedProxy := buildAgentMCPConfigProxy(config, mapping, sourceProxy, envName, ouID, handle)
	proxyMapping := buildMCPProxyMapping(sourceProxy.UUID, deployedProxy)
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.WithContext(ctx).Model(&models.Artifact{}).
			Where("uuid = ?", mapping.ArtifactUUID).
			Updates(map[string]interface{}{
				"handle":     handle,
				"name":       artifactName,
				"version":    version,
				"kind":       models.KindMCPMapping,
				"in_catalog": false,
				"updated_at": time.Now(),
			}).Error; err != nil {
			return err
		}
		if err := tx.WithContext(ctx).Model(&models.MCPProxyMapping{}).
			Where("uuid = ?", mapping.ArtifactUUID).
			Updates(map[string]interface{}{
				"source_mcp_proxy_uuid": proxyMapping.SourceMCPProxyUUID,
				"description":           proxyMapping.Description,
				"configuration":         proxyMapping.Configuration,
			}).Error; err != nil {
			return err
		}
		if err := tx.WithContext(ctx).Model(&models.EnvAgentMCPMapping{}).
			Where("id = ?", mapping.ID).
			Updates(map[string]interface{}{
				"mcp_proxy_uuid": mapping.MCPProxyUUID,
				"artifact_uuid":  mapping.ArtifactUUID,
			}).Error; err != nil {
			return err
		}
		return nil
	}); err != nil {
		return fmt.Errorf("failed to update MCP mapping for environment %s: %w", envName, err)
	}
	// redeploy is retained for signature compatibility; agent configurations no longer
	// deploy their own gateway artifacts (the proxy owns the per-environment artifact).
	_ = redeploy
	return nil
}

func (s *agentConfigurationService) injectMCPMappingEnvVars(ctx context.Context, config *models.AgentConfiguration, mapping *models.EnvAgentMCPMapping,
	sourceProxy *models.MCPProxy, envName, ouID string, envTemplates []EnvConfigTemplate, firstEnvName string,
) error {
	sharedArtifactUUID := mcpProxyEnvArtifactUUID(sourceProxy, mapping.EnvironmentUUID.String())
	if sharedArtifactUUID == uuid.Nil {
		return fmt.Errorf("MCP proxy shared artifact not found for environment %s", envName)
	}
	gateway, err := s.mcpArtifactGateway(ctx, platformAgentPolicy, sourceProxy, sharedArtifactUUID, ouID, mapping.EnvironmentUUID)
	if err != nil && !errors.Is(err, errMCPGatewayNotManaged) {
		return err
	}
	envVarsToInject := buildEmptyMCPEnvVars(envTemplates)
	if gateway != nil {
		handle := mcpMappingProxyName(config.ProjectName, config.AgentID, config.Name, envName)
		deployedProxy := buildAgentMCPConfigProxy(config, mapping, sourceProxy, envName, ouID, handle)
		secretRefName, err := s.loadSecretRefForConfigEnv(ctx, config.UUID, mapping.EnvironmentUUID)
		if err != nil {
			return err
		}
		envVarsToInject = buildMCPEnvVars(envTemplates, buildMCPProxyURL(gateway, deployedProxy.Configuration), secretRefName)
	}
	if err := s.ocClient.UpdateReleaseBindingEnvVars(ctx, ouID, config.ProjectName, config.AgentID, envName, envVarsToInject); err != nil {
		return err
	}
	if firstEnvName != "" && envName == firstEnvName {
		return s.ocClient.UpdateComponentEnvVars(ctx, ouID, config.ProjectName, config.AgentID, envVarsToInject)
	}
	return nil
}

// provisionUnconfiguredMCPEnv handles an environment the selected MCP proxy has no
// blueprint block for: no mapping is created, nothing is deployed and no API key is
// minted. It persists the per-environment env var name rows (with empty secret
// references) and injects the URL + API-key env vars as empty strings for internal
// agents, or records empty credentials for external agents — so the agent still has the
// variable names defined but blank in that environment. Env var name persistence is
// hard (returns an error); the runtime injection is best-effort (logged and continued),
// mirroring the configured path.
func (s *agentConfigurationService) provisionUnconfiguredMCPEnv(ctx context.Context,
	config *models.AgentConfiguration, envUUID uuid.UUID, envName, ouID, projectName, agentID string,
	envTemplates []EnvConfigTemplate, policy placementPolicy, firstEnvName string,
	envCredentials map[string]envCredentialData,
) error {
	// Reuse the idempotent row-creation helper so repeated updateMCPConfig calls for an
	// unconfigured environment do not accumulate duplicate env var rows for the same
	// config/environment pair.
	if err := s.ensureMCPEnvVarRows(ctx, config.UUID, envUUID, envTemplates); err != nil {
		return fmt.Errorf("failed to create MCP environment variables for %s: %w", envName, err)
	}

	if policy.external() {
		if envCredentials != nil {
			envCredentials[envUUID.String()] = envCredentialData{apiKey: "", proxyURL: ""}
		}
		return nil
	}

	envVarsToInject := buildEmptyMCPEnvVars(envTemplates)
	if err := s.ocClient.UpdateReleaseBindingEnvVars(ctx, ouID, projectName, agentID, envName, envVarsToInject); err != nil {
		s.logger.Warn("failed to patch ReleaseBinding for empty MCP env var injection", "environment", envName, "err", err)
	}
	if firstEnvName != "" && envName == firstEnvName {
		if err := s.ocClient.UpdateComponentEnvVars(ctx, ouID, projectName, agentID, envVarsToInject); err != nil {
			s.logger.Warn("failed to patch Component for empty MCP env var bootstrap", "environment", envName, "err", err)
		}
	}
	return nil
}

// revokeMCPMappingKeys revokes, and records, every key stored for a mapping. Deleting the
// mapping's artifact deletes those key rows too, so it returns an error, and the caller must
// keep the mapping and its artifact, whenever a key could be left to go with no
// api-key:revoke record: its revoke was refused, or the keys could not be listed. A failure
// after a revoke was recorded, such as a gateway error, is logged and cleanup goes on.
//
// envName only names the environment in the record. The keys are revoked when it is unknown
// too (the environment list failed, or no longer has the mapping's environment), so that
// deleting them is never unrecorded; the record then carries no environment.
func (s *agentConfigurationService) revokeMCPMappingKeys(ctx context.Context, config *models.AgentConfiguration, mapping *models.EnvAgentMCPMapping, envName, ouID string) error {
	if config == nil || mapping == nil {
		return nil
	}
	err := s.revokeAllMCPMappingAPIKeys(ctx, ouID, config, envName, s.resolveMCPMappingAPIID(ctx, mapping, ouID), mapping.ArtifactUUID)
	if err == nil {
		return nil
	}
	if errors.Is(err, audit.ErrRecorderUnavailable) || errors.Is(err, errMCPMappingKeysNotListed) {
		return fmt.Errorf("failed to revoke MCP API keys for environment %s: %w", mapping.EnvironmentUUID, err)
	}
	s.logger.Warn("failed to revoke MCP mapping API key", "configUUID", config.UUID, "environment", envName,
		"environmentUUID", mapping.EnvironmentUUID, "err", err)
	return nil
}

// deleteMCPMappingKeySecret deletes the secret holding a mapping's key. Its location is named
// by the environment, so nothing is deleted when envName is unknown.
func (s *agentConfigurationService) deleteMCPMappingKeySecret(ctx context.Context, config *models.AgentConfiguration, mapping *models.EnvAgentMCPMapping, envName, ouID string) {
	if config == nil || mapping == nil || envName == "" {
		return
	}
	handle := mcpMappingProxyName(config.ProjectName, config.AgentID, config.Name, envName)
	scopedID := scopedProxyIdentifier(config.ProjectName, config.AgentID, config.Name, envName)
	secretRefName, err := s.loadSecretRefForConfigEnv(ctx, config.UUID, mapping.EnvironmentUUID)
	if err != nil {
		s.logger.Warn("failed to load MCP SecretReference for cleanup", "environment", envName, "err", err)
	}
	proxySecretLoc := secretmanagersvc.SecretLocation{
		OrgName:         ouID,
		ProjectName:     config.ProjectName,
		AgentName:       config.AgentID,
		EnvironmentName: envName,
		ConfigName:      config.Name,
		EntityName:      fmt.Sprintf("%s-proxy", scopedID),
		SecretKey:       secretmanagersvc.SecretKeyAPIKey,
	}
	secretRefForDelete := secretRefName
	if secretRefForDelete == "" {
		secretRefForDelete = proxySecretLoc.SecretRefName()
	}
	if err := s.secretClient.DeleteSecret(ctx, proxySecretLoc, secretRefForDelete); err != nil {
		s.logger.Warn("failed to delete MCP mapping API key secret", "mappingHandle", handle, "secretRef", secretRefForDelete, "err", err)
	}
}

// cleanupMCPMappingCredentials revokes a mapping's keys and then deletes its key secret. An
// error from revokeMCPMappingKeys is returned before the secret is touched: the caller must
// then keep the mapping and its artifact.
func (s *agentConfigurationService) cleanupMCPMappingCredentials(ctx context.Context, config *models.AgentConfiguration, mapping *models.EnvAgentMCPMapping, envName, ouID string) error {
	if err := s.revokeMCPMappingKeys(ctx, config, mapping, envName, ouID); err != nil {
		return err
	}
	s.deleteMCPMappingKeySecret(ctx, config, mapping, envName, ouID)
	return nil
}

func (s *agentConfigurationService) removeMCPMappingEnvironment(ctx context.Context, config *models.AgentConfiguration, mapping *models.EnvAgentMCPMapping,
	envName, ouID, projectName, agentName string, envTemplates []EnvConfigTemplate, policy placementPolicy, isLastEnv bool,
) error {
	// Revoke first: a revoke that cannot be recorded must leave the runtime untouched. The
	// key secret is still deleted only after the variables referencing it are removed.
	if err := s.revokeMCPMappingKeys(ctx, config, mapping, envName, ouID); err != nil {
		return err
	}
	if !policy.external() && envName != "" {
		keysToRemove := make([]string, 0, len(envTemplates))
		for _, t := range envTemplates {
			keysToRemove = append(keysToRemove, t.Name)
		}
		if len(keysToRemove) > 0 {
			if err := s.ocClient.RemoveReleaseBindingEnvVars(ctx, ouID, projectName, agentName, envName, keysToRemove); err != nil {
				s.logger.Warn("failed to remove MCP env vars from ReleaseBinding", "environment", envName, "err", err)
			}
			if isLastEnv {
				if err := s.ocClient.RemoveComponentEnvironmentVariables(ctx, ouID, projectName, agentName, keysToRemove); err != nil {
					s.logger.Warn("failed to remove MCP env vars from Component CR", "environment", envName, "err", err)
				}
			}
		}
	}

	s.deleteMCPMappingKeySecret(ctx, config, mapping, envName, ouID)
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := s.envVariableRepo.DeleteByConfigAndEnv(ctx, tx, config.UUID, mapping.EnvironmentUUID); err != nil {
			return err
		}
		if err := s.envMCPMappingRepo.Delete(ctx, tx, mapping.ID); err != nil {
			return err
		}
		return s.deleteMCPMappingArtifacts(ctx, tx, ouID, mapping.ArtifactUUID)
	})
}

// deleteMCPMappingArtifacts deletes the mappings' gateway artifacts with their deployments and status rows in tx, the
// deleting transaction, and writes their delete events last in it.
func (s *agentConfigurationService) deleteMCPMappingArtifacts(ctx context.Context, tx *gorm.DB, ouID string, artifactUUIDs ...uuid.UUID) error {
	var events []reconcile.DeleteEvents
	if s.mcpProxyService != nil {
		var err error
		if events, err = s.mcpProxyService.prepareMCPArtifactDeletes(ctx, tx, ouID, artifactUUIDs); err != nil {
			return err
		}
	}
	for _, artifactUUID := range artifactUUIDs {
		if err := deleteMCPArtifactRows(tx, artifactUUID, ouID); err != nil {
			return err
		}
	}
	return reconcile.MergeDeleteEvents(events...).Publish(ctx, tx)
}

func mcpMappingArtifacts(mappings []models.EnvAgentMCPMapping) []uuid.UUID {
	artifactUUIDs := make([]uuid.UUID, 0, len(mappings))
	for _, mapping := range mappings {
		artifactUUIDs = append(artifactUUIDs, mapping.ArtifactUUID)
	}
	return artifactUUIDs
}

// teardownMCPMappingKeepEnvVars removes an MCP mapping's gateway deployment and
// credentials for an environment whose proxy blueprint no longer has a block, but KEEPS
// the env var name rows (the caller re-points their values to empty). It mirrors
// removeMCPMappingEnvironment minus the ReleaseBinding/Component env var removal and
// minus deleting the env var rows.
func (s *agentConfigurationService) teardownMCPMappingKeepEnvVars(ctx context.Context, config *models.AgentConfiguration,
	mapping *models.EnvAgentMCPMapping, envName, ouID string,
) error {
	if err := s.cleanupMCPMappingCredentials(ctx, config, mapping, envName, ouID); err != nil {
		return err
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := s.envMCPMappingRepo.Delete(ctx, tx, mapping.ID); err != nil {
			return err
		}
		return s.deleteMCPMappingArtifacts(ctx, tx, ouID, mapping.ArtifactUUID)
	})
}

func mcpProxyArtifactVersion(source *models.MCPProxy) string {
	if source == nil {
		return models.DefaultProxyVersion
	}
	if source.Artifact != nil && source.Artifact.Version != "" {
		return source.Artifact.Version
	}
	if source.Version != "" {
		return source.Version
	}
	if source.Configuration.Version != "" {
		return source.Configuration.Version
	}
	return models.DefaultProxyVersion
}

// UpdateMCP updates an existing MCP proxy mapping with project and agent scoping validation.
func (s *agentConfigurationService) UpdateMCP(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string,
	req models.UpdateAgentModelConfigRequest,
) (*models.AgentModelConfigResponse, error) {
	config, err := s.agentConfigRepo.GetByUUID(ctx, configUUID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, utils.ErrAgentConfigNotFound
		}
		return nil, fmt.Errorf("failed to get MCP configuration: %w", err)
	}
	if config.ProjectName != projectName || config.AgentID != agentName || config.TypeID != models.AgentConfigTypeIDMCP {
		return nil, utils.ErrAgentConfigNotFound
	}

	agent, err := s.ocClient.GetComponent(ctx, ouID, projectName, agentName)
	if err != nil {
		return nil, fmt.Errorf("failed to validate agent: %w", err)
	}
	if err := s.rejectIfBuildInProgress(ctx, ouID, projectName, agentName, agent.KindName); err != nil {
		return nil, err
	}

	updated, err := s.updateMCPConfig(ctx, config, ouID, projectName, agentName, req)
	if err != nil {
		return nil, err
	}
	s.recordConfigUpdate(ctx, config.UUID, ouID, projectName, agentName, config, req)
	return updated, nil
}

// Update updates an existing configuration with project and agent scoping validation.
// External network calls (proxy create/update/deploy, API key generation) are performed outside
// transactions. Only pure DB writes use short, focused transactions.
//
// NOTE: Partial failure across multiple environments is an accepted limitation (see SAGA.md).
// On failure in env N, envs 1..N-1 may already be updated. Retry is possible but not idempotent.
func (s *agentConfigurationService) Update(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string,
	req models.UpdateAgentModelConfigRequest,
) (*models.AgentModelConfigResponse, error) {
	// Get existing configuration with all mappings
	existingConfig, err := s.agentConfigRepo.GetByUUID(ctx, configUUID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, utils.ErrAgentConfigNotFound
		}
		return nil, fmt.Errorf("failed to get configuration: %w", err)
	}

	// Validate project and agent scoping
	if existingConfig.ProjectName != projectName || existingConfig.AgentID != agentName {
		return nil, utils.ErrAgentConfigNotFound
	}

	agent, err := s.ocClient.GetComponent(ctx, ouID, projectName, agentName)
	if err != nil {
		return nil, fmt.Errorf("failed to validate agent: %w", err)
	}
	if err := s.rejectIfBuildInProgress(ctx, ouID, projectName, agentName, agent.KindName); err != nil {
		return nil, err
	}
	// Fail-closed: a GetComponent error above returns rather than defaulting to internal, which could corrupt CRs.
	policy := placementPolicyFor(agent)

	if existingConfig.TypeID == models.AgentConfigTypeIDMCP {
		updated, err := s.updateMCPConfig(ctx, existingConfig, ouID, projectName, agentName, req)
		if err != nil {
			return nil, err
		}
		s.recordConfigUpdate(ctx, configUUID, ouID, projectName, agentName, existingConfig, req)
		return updated, nil
	}

	// Load environments once; used to key existingEnvMap by name and to validate request envs.
	allEnvs, err := s.infraResourceManager.ListOrgEnvironments(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}
	envMap := make(map[string]*models.EnvironmentResponse, len(allEnvs))
	uuidToEnvName := make(map[string]string, len(allEnvs))
	for _, e := range allEnvs {
		envMap[e.Name] = e
		uuidToEnvName[e.UUID] = e.Name
	}

	// Build map of existing environment mappings for comparison, keyed by environment name.
	// The request uses env names, so we must match by name (not UUID).
	existingEnvMap := make(map[string]*models.EnvAgentModelMapping, len(existingConfig.EnvMappings))
	for i := range existingConfig.EnvMappings {
		envUUID := existingConfig.EnvMappings[i].EnvironmentUUID.String()
		name := uuidToEnvName[envUUID]
		if name == "" {
			name = envUUID // fall back to UUID if env was deleted
		}
		existingEnvMap[name] = &existingConfig.EnvMappings[i]
	}

	// Validate all providers exist and are in catalog (if envMappings provided)
	if req.EnvMappings != nil {
		for envName, envMapping := range req.EnvMappings {
			if err := envMapping.Configuration.Resilience.Validate(); err != nil {
				return nil, fmt.Errorf("%w: environment %s: %w", utils.ErrInvalidInput, envName, err)
			}
			provider, err := s.llmProviderRepo.GetByHandle(envMapping.ProviderName, ouID)
			if err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					s.logger.Warn("Provider not found", "env", envName, "error", err)
					return nil, fmt.Errorf("provider for environment %s not found: %w", envName, utils.ErrLLMProviderNotFound)
				}
				return nil, fmt.Errorf("failed to validate provider for environment %s: %w", envName, err)
			}
			if !provider.InCatalog {
				return nil, fmt.Errorf("%w: provider %s must be in catalog for environment %s", utils.ErrInvalidInput, envMapping.ProviderName, envName)
			}
		}
	}

	if err := s.requireProviderPlacements(ctx, ouID, req.EnvMappings, envMap, existingEnvMap, policy); err != nil {
		return nil, err
	}

	// Phase 1 — Short TX: update name/description only.
	if req.Name != "" {
		existingConfig.Name = req.Name
	}
	if req.Description != "" {
		existingConfig.Description = req.Description
	}
	if req.Name != "" || req.Description != "" {
		if err := s.db.Transaction(func(tx *gorm.DB) error {
			return s.agentConfigRepo.Update(ctx, tx, existingConfig)
		}); err != nil {
			return nil, fmt.Errorf("failed to update configuration: %w", err)
		}
	}

	// Phase 1b — Rename env vars if requested (global rename across all environments).
	// MCP configs never get here: Update hands them to updateMCPConfig above.
	var namesBeforeRename map[string]string
	if len(req.EnvironmentVariables) > 0 {
		// An environment the request drops is renamed when it resolves and left as it is when
		// it doesn't; processEnvRemoval below removes both its old and new names. Without
		// EnvMappings every environment stays.
		var err error
		if namesBeforeRename, err = s.loadExistingVarNames(ctx, configUUID); err != nil {
			return nil, err
		}
		var keptEnvs map[string]bool
		if req.EnvMappings != nil {
			keptEnvs = make(map[string]bool, len(req.EnvMappings))
			for envName := range req.EnvMappings {
				keptEnvs[envName] = true
			}
		}
		if err := s.updateLLMConfigEnvironmentVariableNames(ctx, existingConfig, ouID, projectName, agentName,
			uuidToEnvName, policy, req.EnvironmentVariables, keptEnvs); err != nil {
			return nil, fmt.Errorf("failed to update environment variable names: %w", err)
		}
	}

	// If no envMappings provided, return the updated config immediately.
	if req.EnvMappings == nil {
		s.recordConfigUpdate(ctx, configUUID, ouID, projectName, agentName, existingConfig, req)
		return s.Get(ctx, configUUID, ouID, projectName, agentName)
	}

	// Load existing variable names so new/replaced envs get consistent names.
	existingVarNames, err := s.loadExistingVarNames(ctx, configUUID)
	if err != nil {
		return nil, err
	}
	// Names the rename above replaced, which an environment it left as it is still holds.
	var renamedAway []string
	for key, name := range namesBeforeRename {
		if existingVarNames[key] != name {
			renamedAway = append(renamedAway, name)
		}
	}
	sort.Strings(renamedAway)

	// First env for internal-agent env var injection.
	firstEnvName := ""
	if !policy.external() {
		if pipeline, pipelineErr := s.ocClient.GetProjectDeploymentPipeline(ctx, ouID, projectName); pipelineErr == nil && pipeline != nil {
			firstEnvName = client.FindFirstEnvironment(pipeline.PromotionPaths)
		}
	}

	// Track resources for rollback and old proxies to clean up post-success.
	var rollbackResources []rollbackResource
	var proxiesToDelete []string

	// AI application bindings are deferred until every environment below
	// succeeds — see flushPendingAppBindings.
	var pendingAppBindings []pendingAppBinding

	// Phase 2/3 — Loop over requested environments, calling scenario helpers.
	// NOTE: map iteration order is non-deterministic; partial failures leave a random subset processed.
	for envName, envMapping := range req.EnvMappings {
		select {
		case <-ctx.Done():
			// Use a fresh context for cleanup so cancelled ctx doesn't prevent rollback (CRIT-2).
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cleanupCancel()
			s.rollbackProxies(cleanupCtx, rollbackResources, ouID)
			return nil, fmt.Errorf("operation cancelled: %w", ctx.Err())
		default:
		}

		env, exists := envMap[envName]
		if !exists {
			s.rollbackProxies(ctx, rollbackResources, ouID)
			return nil, fmt.Errorf("%w: %s", utils.ErrEnvironmentNotFound, envName)
		}

		envUUID, err := uuid.Parse(env.UUID)
		if err != nil {
			s.rollbackProxies(ctx, rollbackResources, ouID)
			return nil, fmt.Errorf("invalid environment id %q: %w", envName, err)
		}

		existingMapping, hasExisting := existingEnvMap[envName]

		if hasExisting {
			var newProviderUUID string
			if existingMapping.LLMProxy != nil {
				newProvider, err := s.llmProviderRepo.GetByHandle(envMapping.ProviderName, ouID)
				if err == nil {
					newProviderUUID = newProvider.UUID.String()
				}
			}
			providerChanged := existingMapping.LLMProxy != nil &&
				existingMapping.LLMProxy.Configuration.Provider != newProviderUUID

			if providerChanged {
				// Scenario A: provider changed — create new proxy, update mapping, schedule old proxy for cleanup.
				oldHandle, rbRes, pendingBind, err := s.processEnvProviderChange(
					ctx, configUUID, existingConfig, env, envUUID, envName, envMapping, existingMapping, ouID, existingVarNames, policy, firstEnvName,
				)
				if err != nil {
					// rbRes may already hold resources created before the failure (e.g. a
					// proxy row from a partially-successful Create) — include it so they don't
					// leak as orphans that deterministically collide with the next retry.
					s.rollbackProxies(ctx, append(rollbackResources, rbRes), ouID)
					return nil, err
				}
				rollbackResources = append(rollbackResources, rbRes)
				pendingAppBindings = append(pendingAppBindings, pendingBind)
				if oldHandle != "" {
					proxiesToDelete = append(proxiesToDelete, oldHandle)
				}
			} else {
				// Scenario B: same provider — update proxy config and redeploy. No DB TX needed.
				rbRes, err := s.processEnvProxyUpdate(
					ctx, existingConfig, env, envUUID, envName, envMapping, existingMapping, ouID, policy,
				)
				if err != nil {
					s.rollbackProxies(ctx, append(rollbackResources, rbRes), ouID)
					return nil, err
				}
				if rbRes.providerAPIKeyID != "" {
					rollbackResources = append(rollbackResources, rbRes)
				}
			}
			delete(existingEnvMap, envName)
		} else {
			// Scenario C: new environment — create proxy and mapping.
			rbRes, pendingBind, err := s.processNewEnv(
				ctx, configUUID, existingConfig, env, envUUID, envName, envMapping, ouID, existingVarNames, policy, firstEnvName,
			)
			if err != nil {
				s.rollbackProxies(ctx, append(rollbackResources, rbRes), ouID)
				return nil, err
			}
			rollbackResources = append(rollbackResources, rbRes)
			pendingAppBindings = append(pendingAppBindings, pendingBind)
		}
	}

	// Phase 3b — Bind AI applications now that every environment above has
	// otherwise succeeded; a bind failure here still rolls back everything
	// created above, before Phase 4 touches anything else.
	if err := s.flushPendingAppBindings(ctx, pendingAppBindings, &rollbackResources); err != nil {
		s.rollbackProxies(ctx, rollbackResources, ouID)
		return nil, err
	}

	// Phase 4 — Remove environments not in the request (Scenario D).
	// survivingEnvCount is the number of environments that will remain after all
	// removals — used to decide whether to clear the Component CR.
	survivingEnvCount := len(req.EnvMappings)
	for _, mapping := range existingEnvMap {
		if mapping.LLMProxy != nil {
			proxiesToDelete = append(proxiesToDelete, mapping.LLMProxy.Handle)
		}
		removedEnvName := uuidToEnvName[mapping.EnvironmentUUID.String()]
		isLastEnv := survivingEnvCount == 0
		if err := s.processEnvRemoval(ctx, configUUID, mapping.EnvironmentUUID.String(), mapping, existingConfig.Name, removedEnvName, ouID, projectName, agentName, policy, existingVarNames, renamedAway, isLastEnv); err != nil {
			// HIGH-6: Phase 2-3 DB changes are already committed. Log enough information for manual reconciliation.
			s.logger.Error(
				"Partial update failure — manual reconciliation required",
				"configUUID", configUUID,
				"action", "manual_cleanup_required",
				"failedAtEnv", mapping.EnvironmentUUID.String(),
				"error", err,
			)
			s.rollbackProxies(ctx, rollbackResources, ouID)
			return nil, err
		}
	}

	// Phase 5 — Post-success proxy cleanup (outside any transaction, best effort).
	cleanupErrors := 0
	for _, proxyHandle := range proxiesToDelete {
		s.logger.Info("Cleaning up replaced proxy", "proxyHandle", proxyHandle)

		// The replaced proxy is still placed; undeploy it first, same as the whole-config
		// deletion path (deleteLLMConfig) does.
		if err := s.llmProxyDeploymentService.UndeployEverywhere(ctx, proxyHandle, ouID); err != nil {
			s.logger.Error(
				"Failed to undeploy proxy during cleanup",
				"proxyHandle", proxyHandle,
				"error", err,
			)
			cleanupErrors++
		}

		if err := s.llmProxyService.Delete(ctx, proxyHandle, ouID, s.llmProxyDeploymentService); err != nil {
			s.logger.Error(
				"Failed to delete proxy during cleanup",
				"proxyHandle", proxyHandle,
				"error", err,
			)
			cleanupErrors++
		}
	}

	if cleanupErrors > 0 {
		s.logger.Warn(
			"Cleanup completed with errors",
			"totalProxies", len(proxiesToDelete),
			"errors", cleanupErrors,
		)
	}

	s.recordConfigUpdate(ctx, configUUID, ouID, projectName, agentName, existingConfig, req)

	// Return updated configuration
	return s.Get(ctx, configUUID, ouID, projectName, agentName)
}

// recordConfigUpdate records a completed configuration update. It is called on
// every successful return from Update, not only the one that rewrites the
// environment mappings: a rename or a description change is still a change
// somebody has to be able to attribute.
//
// The resource name comes from existingConfig rather than from the request,
// because req.Name is empty on any update that is not a rename — recording it
// directly produced records that named no configuration at all.
func (s *agentConfigurationService) recordConfigUpdate(ctx context.Context, configUUID uuid.UUID,
	ouID, projectName, agentName string, existingConfig *models.AgentConfiguration,
	req models.UpdateAgentModelConfigRequest,
) {
	configName := req.Name
	if configName == "" && existingConfig != nil {
		configName = existingConfig.Name
	}

	updatedFields := []string{}
	if req.Name != "" {
		updatedFields = append(updatedFields, "name")
	}
	if req.Description != "" {
		updatedFields = append(updatedFields, "description")
	}
	if req.EnvMappings != nil {
		updatedFields = append(updatedFields, "envMappings")
	}
	if req.EnvironmentVariables != nil {
		updatedFields = append(updatedFields, "environmentVariables")
	}

	opts := []audit.Option{
		audit.Org(ouID),
		audit.ResourceNamed("agent-config", configUUID.String(), configName),
		audit.Project(projectName),
		audit.Detail("agentName", agentName),
		audit.Detail("configName", configName),
		audit.Detail("updatedFields", updatedFields),
	}
	// What the config binds after the update: the requested mappings replace the
	// stored ones, and without any the stored ones stay.
	switch {
	case req.EnvMappings != nil:
		opts = append(opts,
			audit.Detail("environmentCount", len(req.EnvMappings)),
			audit.Detail("providerNames", configProviderNames(req.EnvMappings)))
	case existingConfig != nil:
		opts = append(opts,
			audit.Detail("environmentCount", boundEnvironmentCount(existingConfig)),
			audit.Detail("providerNames", s.boundProviderNames(ctx, ouID, existingConfig)))
	}
	if existingConfig != nil {
		opts = append(opts, audit.Detail("configType", models.AgentConfigTypeFromID(existingConfig.TypeID)))
	}

	// A real audit record. This previously wrote only an slog line labelled as
	// an audit log: it carried no actor, no outcome and no durability, so it
	// could not answer who changed the configuration.
	audit.Record(ctx, audit.ActionAgentConfigUpdate, opts...)
	s.logger.Info(
		"Agent configuration updated successfully",
		"configUUID", configUUID,
		"ouID", ouID,
		"updatedFields", updatedFields,
	)
}

// recordConfigCreate records a configuration added to an agent, LLM or MCP
// alike. Creating one mints an API key per environment, and those keys have
// their own api-key:create records; this is the record that says a
// configuration was added, which agent it was added to and what it binds.
func (s *agentConfigurationService) recordConfigCreate(ctx context.Context, ouID, projectName, agentName string,
	req models.CreateAgentModelConfigRequest, created *models.AgentModelConfigResponse,
) {
	if created == nil {
		return
	}
	configType := created.Type
	if configType == "" {
		configType = req.Type
	}
	audit.Record(
		ctx, audit.ActionAgentConfigCreate,
		audit.Org(ouID),
		audit.ResourceNamed("agent-config", created.UUID, created.Name),
		audit.Project(projectName),
		audit.Detail("agentName", agentName),
		audit.Detail("configName", created.Name),
		audit.Detail("configType", configType),
		audit.Detail("environmentCount", len(req.EnvMappings)),
		audit.Detail("providerNames", configProviderNames(req.EnvMappings)),
	)
}

// recordConfigDelete records a configuration removed from an agent, LLM or MCP
// alike. The providers or proxies are named from config, loaded before the
// delete; the providers themselves outlive it.
func (s *agentConfigurationService) recordConfigDelete(ctx context.Context, ouID, projectName, agentName string,
	config *models.AgentConfiguration, environmentCount int,
) {
	audit.Record(
		ctx, audit.ActionAgentConfigDelete,
		audit.Org(ouID),
		audit.ResourceNamed("agent-config", config.UUID.String(), config.Name),
		audit.Project(projectName),
		audit.Detail("agentName", agentName),
		audit.Detail("configName", config.Name),
		audit.Detail("configType", models.AgentConfigTypeFromID(config.TypeID)),
		audit.Detail("environmentCount", environmentCount),
		audit.Detail("providerNames", s.boundProviderNames(ctx, ouID, config)),
	)
}

// boundEnvironmentCount is the number of environments a stored config is mapped to.
func boundEnvironmentCount(config *models.AgentConfiguration) int {
	if config.TypeID == models.AgentConfigTypeIDMCP {
		return len(config.EnvMCPMappings)
	}
	return len(config.EnvMappings)
}

// boundProviderNames names the LLM providers (by handle) or MCP proxies a stored
// config binds, as configProviderNames does for a request. An MCP config names the
// proxy of each environment mapping and the environment-agnostic proxy it references
// (MCPProxyRef), which is all it has when the proxy is not deployable anywhere yet. A
// lookup that fails is logged and leaves that name out: the record is written after the
// change, and a missing name must not fail an operation that already happened.
func (s *agentConfigurationService) boundProviderNames(ctx context.Context, ouID string, config *models.AgentConfiguration) []string {
	mappings := make(map[string]models.EnvModelConfigRequest)
	for _, m := range config.EnvMCPMappings {
		if m.MCPProxy != nil {
			mappings["mcp:"+m.EnvironmentUUID.String()] = models.EnvModelConfigRequest{ProviderName: mcpProxyAuditName(m.MCPProxy)}
		}
	}
	if config.MCPProxyRef != nil && s.mcpProxyRepo != nil {
		proxy, err := s.mcpProxyRepo.GetByUUID(ctx, config.MCPProxyRef.MCPProxyUUID.String(), ouID)
		switch {
		case err == nil && proxy != nil:
			mappings["mcp-ref"] = models.EnvModelConfigRequest{ProviderName: mcpProxyAuditName(proxy)}
		case err != nil && !errors.Is(err, gorm.ErrRecordNotFound):
			logger.GetLogger(ctx).Warn("Could not name the MCP proxy for the configuration's audit record",
				"ouID", ouID, "configUUID", config.UUID, "err", err)
		}
	}
	providerIDs := make([]string, 0, len(config.EnvMappings))
	for _, m := range config.EnvMappings {
		if m.LLMProxy != nil {
			providerIDs = append(providerIDs, m.LLMProxy.ProviderUUID.String())
		}
	}
	handles := make(map[string]string)
	if len(providerIDs) > 0 && s.llmProviderRepo != nil {
		providers, err := s.llmProviderRepo.ListByUUIDs(ctx, providerIDs, ouID)
		if err != nil {
			logger.GetLogger(ctx).Warn("Could not name the LLM providers for the configuration's audit record",
				"ouID", ouID, "configUUID", config.UUID, "err", err)
		}
		for _, provider := range providers {
			if provider.Artifact != nil {
				handles[provider.UUID.String()] = provider.Artifact.Handle
			}
		}
	}
	for _, m := range config.EnvMappings {
		if m.LLMProxy != nil {
			mappings["llm:"+m.EnvironmentUUID.String()] = models.EnvModelConfigRequest{ProviderName: handles[m.LLMProxy.ProviderUUID.String()]}
		}
	}
	return configProviderNames(mappings)
}

// mcpProxyAuditName is the name an MCP proxy is shown under, as in the config response:
// its handle, or its configured name when it has no artifact.
func mcpProxyAuditName(proxy *models.MCPProxy) string {
	if proxy.Artifact != nil && proxy.Artifact.Handle != "" {
		return proxy.Artifact.Handle
	}
	return proxy.Configuration.Name
}

// configProviderNames returns the distinct provider (LLM) or proxy (MCP) names
// a configuration's environment mappings bind, sorted so that two records of
// the same binding compare equal.
func configProviderNames(mappings map[string]models.EnvModelConfigRequest) []string {
	seen := make(map[string]struct{}, len(mappings))
	names := make([]string, 0, len(mappings))
	for _, m := range mappings {
		name := strings.TrimSpace(m.ProviderName)
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// DeleteMCP deletes an MCP proxy mapping and all associated resources.
func (s *agentConfigurationService) DeleteMCP(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string) error {
	config, err := s.agentConfigRepo.GetByUUID(ctx, configUUID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return utils.ErrAgentConfigNotFound
		}
		return fmt.Errorf("failed to get MCP configuration: %w", err)
	}
	if config.ProjectName != projectName || config.AgentID != agentName || config.TypeID != models.AgentConfigTypeIDMCP {
		return utils.ErrAgentConfigNotFound
	}
	return s.deleteMCPConfig(ctx, config, ouID, projectName, agentName)
}

// Delete deletes a configuration and all associated resources with project and agent scoping validation
func (s *agentConfigurationService) Delete(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string) error {
	// Get configuration and mappings
	existingConfig, err := s.agentConfigRepo.GetByUUID(ctx, configUUID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return utils.ErrAgentConfigNotFound
		}
		return fmt.Errorf("failed to get configuration: %w", err)
	}

	// Validate project and agent scoping
	if existingConfig.ProjectName != projectName || existingConfig.AgentID != agentName {
		return utils.ErrAgentConfigNotFound
	}

	switch existingConfig.TypeID {
	case models.AgentConfigTypeIDMCP:
		return s.deleteMCPConfig(ctx, existingConfig, ouID, projectName, agentName)
	default:
		return s.deleteLLMConfig(ctx, existingConfig, ouID, projectName, agentName)
	}
}

func (s *agentConfigurationService) deleteLLMConfig(ctx context.Context, existingConfig *models.AgentConfiguration, ouID, projectName, agentName string) error {
	configUUID := existingConfig.UUID

	// Determine agent type for internal-agent cleanup decisions.
	// Fail closed: if GetComponent errors, return rather than defaulting to internal (which could corrupt CRs).
	agentComp, agentErr := s.ocClient.GetComponent(ctx, ouID, projectName, agentName)
	if agentErr != nil {
		return fmt.Errorf("failed to determine agent type: %w", agentErr)
	}
	policy := placementPolicyFor(agentComp)

	s.logger.Info("Deleting agent configuration", "configUUID", existingConfig.UUID, "name", existingConfig.Name)

	// Get all environment mappings
	mappings, err := s.envMappingRepo.ListByConfig(ctx, configUUID)
	if err != nil {
		return fmt.Errorf("failed to list environment mappings: %w", err)
	}

	environments, err := s.ocClient.ListEnvironments(ctx, ouID)
	if err != nil {
		return fmt.Errorf("error while list environments from open choreo. %w", err)
	}

	envIDNameMap := make(map[string]string)

	for _, env := range environments {
		envIDNameMap[env.UUID] = env.Name
	}

	// Steps 1-4: Per-mapping cleanup in strict order before DB deletion.
	// External resources are cleaned up before DB deletion so that if any step fails,
	// the DB row remains and the caller can retry. On retry, already-deleted external
	// resources are skipped gracefully.
	// Order matters: revoke API keys (1) before undeploying (2) so the gateway still has
	// the proxy config when it processes the revocation event.
	//
	// Key names mirror the naming convention used during Create/buildLLMProxyConfig:
	//   proxyHandle       = "{configPrefix}-{hash}-{providerHash}-proxy"  (= Configuration.Name)
	//   proxy API key     = "{configPrefix}-{hash}-{providerHash}-key"
	//   provider API key  = "{configPrefix}-{hash}-{providerHash}-proxy"  (= proxyHandle)
	for _, mapping := range mappings {
		if mapping.LLMProxy == nil {
			continue
		}
		env, ok := envIDNameMap[mapping.EnvironmentUUID.String()]
		if !ok {
			s.logger.Warn("environment is not available in openchoreo")
			continue
		}

		// Handle is backfilled from Configuration.Name by the repository
		// ("{configPrefix}-{hash}-{providerHash}-proxy"), since LLMProxy.Handle is gorm:"-".
		proxyHandle := mapping.LLMProxy.Handle

		// Step 1: Revoke API keys (must happen before undeployment so the gateway still has
		// the proxy config when it processes the revocation event).
		proxyKeyName := fmt.Sprintf("%s-key", strings.TrimSuffix(proxyHandle, "-proxy"))
		providerKeyName := proxyHandle

		s.logger.Info("Revoking API keys", "proxyHandle", proxyHandle, "proxyKeyName", proxyKeyName, "providerKeyName", providerKeyName)

		if err := s.llmProxyAPIKeyService.RevokeAPIKey(ctx, ouID, proxyHandle, proxyKeyName); err != nil {
			s.logger.Warn(
				"Failed to revoke proxy API key during deletion (best-effort)",
				"proxyHandle", proxyHandle,
				"keyName", proxyKeyName,
				"error", err,
			)
		}

		// Revoke provider API key (only if provider auth was configured).
		if mapping.LLMProxy.Configuration.UpstreamAuth != nil {
			providerUUID := mapping.LLMProxy.ProviderUUID.String()
			if err := s.llmProviderAPIKeyService.RevokeAPIKey(ctx, ouID, providerUUID, providerKeyName); err != nil {
				s.logger.Warn(
					"Failed to revoke provider API key during deletion (best-effort)",
					"providerUUID", providerUUID,
					"keyName", providerKeyName,
					"error", err,
				)
			}
		}

		// Load the persisted SecretReference name from DB. This is the name returned by the
		// secret management system at creation time (e.g., "cred-wc-..." from the Secret Manager API)
		// and must be used instead of recomputing via SecretRefName() which may produce a different name.
		var persistedSecretRefName string
		vars, varLoadErr := s.envVariableRepo.ListByConfigAndEnv(ctx, configUUID, mapping.EnvironmentUUID)
		if varLoadErr != nil {
			s.logger.Warn("failed to load env config variables for SecretReference lookup on delete", "err", varLoadErr)
		} else {
			for _, v := range vars {
				if v.SecretReference != "" {
					persistedSecretRefName = v.SecretReference
					break
				}
			}
		}
		// Step 2: Undeploy proxy deployments.
		s.logger.Info(
			"Cleaning up proxy deployments for deleted config",
			"configUUID", configUUID,
			"proxyHandle", proxyHandle,
		)

		if err := s.llmProxyDeploymentService.UndeployEverywhere(ctx, proxyHandle, ouID); err != nil {
			if errors.Is(err, utils.ErrLLMProxyNotFound) {
				// Proxy already gone — skip deployment cleanup for this mapping.
				s.logger.Info(
					"Proxy already deleted, skipping deployment cleanup",
					"proxyHandle", proxyHandle,
				)
			} else {
				s.logger.Error(
					"Failed to undeploy proxy during cleanup",
					"proxyHandle", proxyHandle,
					"error", err,
				)
			}
		}

		// Step 3: Delete proxy record.
		if err := s.llmProxyService.Delete(ctx, proxyHandle, ouID, s.llmProxyDeploymentService); err != nil {
			// ErrLLMProxyNotFound means already deleted — treat as success.
			if !errors.Is(err, utils.ErrLLMProxyNotFound) {
				return fmt.Errorf("failed to delete proxy %q: %w", proxyHandle, err)
			}
			s.logger.Info("Proxy already deleted, skipping", "proxyHandle", proxyHandle)
		}

		// Delete proxy API key secret
		// Step 4: Delete KV secrets for proxy API key (used by SecretReference CR).
		// Note: provider upstream auth is encrypted in the DB and deleted with the proxy record.
		// The Secret Manager API also removes the SecretReference it manages.
		proxySecretLoc := secretmanagersvc.SecretLocation{
			OrgName:         existingConfig.OUID,
			ProjectName:     existingConfig.ProjectName,
			AgentName:       existingConfig.AgentID,
			EnvironmentName: env,
			ConfigName:      existingConfig.Name,
			EntityName:      proxyHandle,
			SecretKey:       secretmanagersvc.SecretKeyAPIKey,
		}
		if err := s.deleteProxyAPIKeySecret(ctx, proxySecretLoc, persistedSecretRefName); err != nil {
			return fmt.Errorf("failed to delete proxy API key from KV for proxy %q: %w",
				proxyHandle, err)
		}
	}

	// Step 4b: Remove env vars from Component CR and all ReleaseBindings (internal agents only, best-effort).
	// Must use names from DB (not auto-generated) to handle user-overridden names correctly.
	if !policy.external() {
		existingVarNames, varErr := s.loadExistingVarNames(ctx, configUUID)
		if varErr != nil {
			s.logger.Warn("failed to load var names for cleanup, skipping env var removal", "err", varErr)
		} else {
			envConfigTemplates, _ := s.buildEnvironmentVariables(existingConfig.Name, varNamesToOverrides(existingVarNames))
			keysToRemove := make([]string, 0, len(envConfigTemplates))
			for _, t := range envConfigTemplates {
				keysToRemove = append(keysToRemove, t.Name)
			}
			// Remove from Component CR.
			if err := s.ocClient.RemoveComponentEnvironmentVariables(ctx, ouID, projectName, agentName, keysToRemove); err != nil {
				s.logger.Warn("failed to remove env vars from Component CR on config delete", "err", err)
			}
			// Remove from Workload (live runtime resource) so stale env vars don't persist
			// and get re-injected by getSystemManagedEnvVars on the next deploy.
			if err := s.ocClient.RemoveWorkloadEnvVars(ctx, ouID, agentName, keysToRemove); err != nil {
				s.logger.Warn("failed to remove env vars from Workload on config delete", "err", err)
			}
			// Remove from each environment's ReleaseBinding.
			for _, mapping := range mappings {
				env, ok := envIDNameMap[mapping.EnvironmentUUID.String()]
				if !ok {
					continue
				}
				if err := s.ocClient.RemoveReleaseBindingEnvVars(ctx, ouID, projectName, agentName, env, keysToRemove); err != nil {
					s.logger.Warn("failed to remove env vars from ReleaseBinding on config delete",
						"environment", env, "err", err)
				}
			}
		}
	}

	// Step 5: Delete DB records only after all external resources are confirmed cleaned up.
	err = s.db.Transaction(func(tx *gorm.DB) error {
		// Delete configuration (cascades to mappings and variables)
		if err := s.agentConfigRepo.Delete(ctx, tx, configUUID, ouID); err != nil {
			return fmt.Errorf("failed to delete configuration: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}

	s.recordConfigDelete(ctx, ouID, projectName, agentName, existingConfig, len(mappings))
	s.logger.Info(
		"Agent configuration deleted successfully",
		"configUUID", configUUID,
		"configName", existingConfig.Name,
		"ouID", ouID,
		"environmentCount", len(mappings),
	)

	return nil
}

// DeleteForAgentDeletion cleans up all external proxy resources for a single LLM config as part
// of agent deletion. Compared to Delete, it skips:
//   - GetComponent (caller resolves isExternalAgent once for all configs)
//   - SecretReference CR deletion (component teardown handles it)
//   - Component/Workload/ReleaseBinding env-var patching (component is being deleted)
//
// Steps retained: revoke API keys → undeploy proxy deployments → delete proxy record → delete KV secret → delete DB record.
// Best-effort: individual step failures are logged but do not abort the overall agent deletion.
func (s *agentConfigurationService) DeleteForAgentDeletion(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string, isExternalAgent bool) error {
	existingConfig, err := s.agentConfigRepo.GetByUUID(ctx, configUUID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return utils.ErrAgentConfigNotFound
		}
		return fmt.Errorf("failed to get configuration: %w", err)
	}

	if existingConfig.ProjectName != projectName || existingConfig.AgentID != agentName {
		return utils.ErrAgentConfigNotFound
	}

	if existingConfig.TypeID == models.AgentConfigTypeIDMCP {
		return s.deleteMCPConfigForAgentDeletion(ctx, existingConfig, ouID)
	}

	s.logger.Info("Deleting agent configuration for agent deletion", "configUUID", existingConfig.UUID, "name", existingConfig.Name)

	mappings, err := s.envMappingRepo.ListByConfig(ctx, configUUID)
	if err != nil {
		return fmt.Errorf("failed to list environment mappings: %w", err)
	}

	environments, err := s.ocClient.ListEnvironments(ctx, ouID)
	if err != nil {
		return fmt.Errorf("failed to list environments: %w", err)
	}
	envIDNameMap := make(map[string]string, len(environments))
	for _, env := range environments {
		envIDNameMap[env.UUID] = env.Name
	}

	var cleanupErrs []string
	for _, mapping := range mappings {
		if mapping.LLMProxy == nil {
			continue
		}
		env, ok := envIDNameMap[mapping.EnvironmentUUID.String()]
		if !ok {
			s.logger.Warn("environment not available in openchoreo, skipping mapping", "environmentUUID", mapping.EnvironmentUUID)
			continue
		}

		proxyHandle := mapping.LLMProxy.Handle
		proxyKeyName := fmt.Sprintf("%s-key", strings.TrimSuffix(proxyHandle, "-proxy"))
		providerKeyName := proxyHandle

		// Step 1: Revoke proxy API key. ErrLLMProxyNotFound means already gone — idempotent.
		if err := s.llmProxyAPIKeyService.RevokeAPIKey(ctx, ouID, proxyHandle, proxyKeyName); err != nil {
			if !errors.Is(err, utils.ErrLLMProxyNotFound) {
				s.logger.Warn("Failed to revoke proxy API key during agent deletion",
					"proxyHandle", proxyHandle, "keyName", proxyKeyName, "error", err)
				cleanupErrs = append(cleanupErrs, fmt.Sprintf("revoke proxy key %s: %v", proxyKeyName, err))
			}
		}

		// Step 2: Revoke provider API key (only if provider auth was configured).
		// ErrLLMProviderNotFound means already gone — idempotent.
		if mapping.LLMProxy.Configuration.UpstreamAuth != nil {
			providerUUID := mapping.LLMProxy.ProviderUUID.String()
			if err := s.llmProviderAPIKeyService.RevokeAPIKey(ctx, ouID, providerUUID, providerKeyName); err != nil {
				if !errors.Is(err, utils.ErrLLMProviderNotFound) {
					s.logger.Warn("Failed to revoke provider API key during agent deletion",
						"providerUUID", providerUUID, "keyName", providerKeyName, "error", err)
					cleanupErrs = append(cleanupErrs, fmt.Sprintf("revoke provider key %s: %v", providerKeyName, err))
				}
			}
		}

		// Step 3: Undeploy proxy deployments.
		if err := s.llmProxyDeploymentService.UndeployEverywhere(ctx, proxyHandle, ouID); err != nil &&
			!errors.Is(err, utils.ErrLLMProxyNotFound) {
			s.logger.Warn("Failed to undeploy proxy during agent deletion",
				"proxyHandle", proxyHandle, "error", err)
			cleanupErrs = append(cleanupErrs, fmt.Sprintf("undeploy proxy %s: %v", proxyHandle, err))
		}

		// Step 4: Delete proxy record.
		if err := s.llmProxyService.Delete(ctx, proxyHandle, ouID, s.llmProxyDeploymentService); err != nil {
			if !errors.Is(err, utils.ErrLLMProxyNotFound) {
				s.logger.Warn("Failed to delete proxy record during agent deletion",
					"proxyHandle", proxyHandle, "error", err)
				cleanupErrs = append(cleanupErrs, fmt.Sprintf("delete proxy %s: %v", proxyHandle, err))
			}
		}

		// Step 5: Delete KV secret for proxy API key. Load the persisted SecretReference name
		// from DB so DeleteSecret receives the correct name even if recomputation would differ.
		var persistedSecretRefName string
		vars, varLoadErr := s.envVariableRepo.ListByConfigAndEnv(ctx, configUUID, mapping.EnvironmentUUID)
		if varLoadErr != nil {
			s.logger.Warn("failed to load env config variables for KV secret deletion", "err", varLoadErr)
		} else {
			for _, v := range vars {
				if v.SecretReference != "" {
					persistedSecretRefName = v.SecretReference
					break
				}
			}
		}

		proxySecretLoc := secretmanagersvc.SecretLocation{
			OrgName:         existingConfig.OUID,
			ProjectName:     existingConfig.ProjectName,
			AgentName:       existingConfig.AgentID,
			EnvironmentName: env,
			ConfigName:      existingConfig.Name,
			EntityName:      proxyHandle,
			SecretKey:       secretmanagersvc.SecretKeyAPIKey,
		}
		secretRefForDelete := persistedSecretRefName
		if secretRefForDelete == "" {
			secretRefForDelete = proxySecretLoc.SecretRefName()
		}
		if err := s.secretClient.DeleteSecret(ctx, proxySecretLoc, secretRefForDelete); err != nil {
			s.logger.Warn("Failed to delete proxy API key from KV during agent deletion",
				"proxyHandle", proxyHandle, "error", err)
			cleanupErrs = append(cleanupErrs, fmt.Sprintf("delete KV secret for proxy %s: %v", proxyHandle, err))
		}
	}

	// Step 6: Delete DB record only when all external resources were cleaned up successfully.
	// If any step above failed, return an error so the DB row is preserved and the caller
	// (deleteAgentLLMConfigurations) can log it — the row will be retried on the next
	// agent deletion attempt via the idempotent delete path.
	if len(cleanupErrs) > 0 {
		return fmt.Errorf("external cleanup incomplete for config %s, DB record preserved for retry: %s",
			configUUID, strings.Join(cleanupErrs, "; "))
	}

	if err := s.db.Transaction(func(tx *gorm.DB) error {
		return s.agentConfigRepo.Delete(ctx, tx, configUUID, ouID)
	}); err != nil {
		return fmt.Errorf("failed to delete configuration from DB: %w", err)
	}

	s.logger.Info("Agent configuration deleted for agent deletion",
		"configUUID", configUUID, "configName", existingConfig.Name, "ouID", ouID)

	return nil
}

func (s *agentConfigurationService) deleteMCPConfig(ctx context.Context, existingConfig *models.AgentConfiguration, ouID, projectName, agentName string) error {
	if s.envMCPMappingRepo == nil {
		return fmt.Errorf("MCP configuration repository is not configured")
	}
	mappings, err := s.envMCPMappingRepo.ListByConfig(ctx, existingConfig.UUID)
	if err != nil {
		return fmt.Errorf("failed to list MCP environment mappings: %w", err)
	}

	envs, err := s.ocClient.ListEnvironments(ctx, ouID)
	if err != nil {
		return fmt.Errorf("error while list environments from open choreo. %w", err)
	}
	envIDNameMap := make(map[string]string, len(envs))
	for _, env := range envs {
		envIDNameMap[env.UUID] = env.Name
	}

	agentComp, agentErr := s.ocClient.GetComponent(ctx, ouID, projectName, agentName)
	if agentErr != nil {
		return fmt.Errorf("failed to determine agent type: %w", agentErr)
	}
	policy := placementPolicyFor(agentComp)

	// Revoke every key before the runtime is touched, so a revoke that cannot be recorded
	// leaves the config and the agent's variables as they were. Key secrets are deleted
	// after the variables referencing them are removed.
	for i := range mappings {
		envName := envIDNameMap[mappings[i].EnvironmentUUID.String()]
		if err := s.revokeMCPMappingKeys(ctx, existingConfig, &mappings[i], envName, ouID); err != nil {
			return err
		}
	}

	if !policy.external() {
		existingVars, varErr := s.envVariableRepo.ListByConfig(ctx, existingConfig.UUID)
		if varErr != nil {
			s.logger.Warn("failed to load MCP var names for cleanup, skipping env var removal", "err", varErr)
		} else {
			componentKeysToRemove := uniqueVariableNames(existingVars)
			if len(componentKeysToRemove) > 0 {
				if err := s.ocClient.RemoveComponentEnvironmentVariables(ctx, ouID, projectName, agentName, componentKeysToRemove); err != nil {
					s.logger.Warn("failed to remove MCP env vars from Component CR on config delete", "err", err)
				}
				if err := s.ocClient.RemoveWorkloadEnvVars(ctx, ouID, agentName, componentKeysToRemove); err != nil {
					s.logger.Warn("failed to remove MCP env vars from Workload on config delete", "err", err)
				}
			}
			for _, mapping := range mappings {
				envName := envIDNameMap[mapping.EnvironmentUUID.String()]
				if envName == "" {
					continue
				}
				keysToRemove := variableNamesForEnv(existingVars, mapping.EnvironmentUUID)
				if len(keysToRemove) == 0 {
					continue
				}
				if err := s.ocClient.RemoveReleaseBindingEnvVars(ctx, ouID, projectName, agentName, envName, keysToRemove); err != nil {
					s.logger.Warn("failed to remove MCP env vars from ReleaseBinding on config delete",
						"environment", envName, "err", err)
				}
			}
		}
	}

	for i := range mappings {
		s.deleteMCPMappingKeySecret(ctx, existingConfig, &mappings[i], envIDNameMap[mappings[i].EnvironmentUUID.String()], ouID)
	}

	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.agentConfigRepo.Delete(ctx, tx, existingConfig.UUID, ouID); err != nil {
			return err
		}
		return s.deleteMCPMappingArtifacts(ctx, tx, ouID, mcpMappingArtifacts(mappings)...)
	}); err != nil {
		return fmt.Errorf("failed to delete MCP configuration: %w", err)
	}
	s.recordConfigDelete(ctx, ouID, projectName, agentName, existingConfig, len(mappings))

	// Removing this config drops its scopes from the agent's AgentID scope union
	// just as much as adding one grows it (see createMCPConfig's identical call)
	// — refresh every environment this config was bound to so an already-running
	// pod stops requesting the now-removed MCP's scopes right away, instead of
	// only on its next deploy/promote/rotation.
	touchedEnvNames := make(map[string]struct{}, len(mappings))
	for _, mapping := range mappings {
		if envName := envIDNameMap[mapping.EnvironmentUUID.String()]; envName != "" {
			touchedEnvNames[envName] = struct{}{}
		}
	}
	go func() {
		refreshCtx, cancel := detachedRefreshContext(ctx)
		defer cancel()
		s.refreshTouchedMCPEnvironments(refreshCtx, ouID, projectName, agentName, touchedEnvNames)
	}()

	return nil
}

func (s *agentConfigurationService) deleteMCPConfigForAgentDeletion(ctx context.Context, existingConfig *models.AgentConfiguration, ouID string) error {
	if s.envMCPMappingRepo == nil {
		return fmt.Errorf("MCP configuration repository is not configured")
	}
	mappings, err := s.envMCPMappingRepo.ListByConfig(ctx, existingConfig.UUID)
	if err != nil {
		return fmt.Errorf("failed to list MCP environment mappings: %w", err)
	}
	envs, err := s.ocClient.ListEnvironments(ctx, ouID)
	if err != nil {
		s.logger.Warn("failed to list environments for MCP credential cleanup during agent deletion", "err", err)
	}
	envIDNameMap := make(map[string]string, len(envs))
	for _, env := range envs {
		envIDNameMap[env.UUID] = env.Name
	}

	// Every key is revoked before any secret is deleted, so a refused revoke leaves them all.
	for i := range mappings {
		if err := s.revokeMCPMappingKeys(ctx, existingConfig, &mappings[i], envIDNameMap[mappings[i].EnvironmentUUID.String()], ouID); err != nil {
			return err
		}
	}
	for i := range mappings {
		s.deleteMCPMappingKeySecret(ctx, existingConfig, &mappings[i], envIDNameMap[mappings[i].EnvironmentUUID.String()], ouID)
	}

	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.agentConfigRepo.Delete(ctx, tx, existingConfig.UUID, ouID); err != nil {
			return err
		}
		return s.deleteMCPMappingArtifacts(ctx, tx, ouID, mcpMappingArtifacts(mappings)...)
	}); err != nil {
		return fmt.Errorf("failed to delete MCP configuration for agent deletion: %w", err)
	}

	s.logger.Info("MCP agent configuration deleted for agent deletion",
		"configUUID", existingConfig.UUID, "configName", existingConfig.Name, "ouID", ouID)
	return nil
}

// Helper methods

// resolveGatewayForProvider is the gateway the agent's LLM proxy for this provider lands on in the environment
// (placementPolicy.providerGateway).
func (s *agentConfigurationService) resolveGatewayForProvider(
	ctx context.Context, providerUUIDStr, ouID string, envUUID uuid.UUID, policy placementPolicy,
) (*models.Gateway, error) {
	return policy.providerGateway(ctx, s.llmProxyDeploymentService, s.gatewayRepo, ouID, providerUUIDStr, envUUID)
}

func (s *agentConfigurationService) ProviderEnvironments(
	ctx context.Context, ouID, projectName, agentID, providerHandle string,
) ([]string, error) {
	agent, err := s.ocClient.GetComponent(ctx, ouID, projectName, agentID)
	if err != nil {
		if errors.Is(err, utils.ErrAgentNotFound) {
			return nil, utils.ErrAgentNotFound
		}
		return nil, fmt.Errorf("failed to validate agent: %w", err)
	}
	policy := placementPolicyFor(agent)

	provider, err := s.llmProviderRepo.GetByHandle(providerHandle, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("provider %s not found: %w", providerHandle, utils.ErrLLMProviderNotFound)
		}
		return nil, fmt.Errorf("failed to get provider: %w", err)
	}
	placed, err := s.llmProxyDeploymentService.PlacedGateways(ctx, ouID, provider.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list deployed gateways for provider %s: %w", provider.UUID, err)
	}
	envs, err := s.infraResourceManager.ListOrgEnvironments(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}

	names := []string{}
	for _, env := range envs {
		envUUID, err := uuid.Parse(env.UUID)
		if err != nil {
			return nil, fmt.Errorf("invalid environment id %q: %w", env.Name, err)
		}
		// The anchor requireProvider accepts; reading the placed gateways once keeps this to one query per
		// environment instead of two.
		anchor, err := policy.providerAnchor(s.gatewayRepo, envUUID, placed)
		if err != nil {
			return nil, err
		}
		if anchor != nil {
			names = append(names, env.Name)
		}
	}
	return names, nil
}

// requireProviderPlacements checks, before anything is created or changed, every requested
// environment that would get a new or re-pointed LLM proxy. existing is the config's current mappings
// by environment name (nil on create); an environment keeping its provider is not re-checked.
func (s *agentConfigurationService) requireProviderPlacements(
	ctx context.Context, ouID string, requested map[string]models.EnvModelConfigRequest,
	envMap map[string]*models.EnvironmentResponse, existing map[string]*models.EnvAgentModelMapping,
	policy placementPolicy,
) error {
	envNames := make([]string, 0, len(requested))
	for envName := range requested {
		envNames = append(envNames, envName)
	}
	sort.Strings(envNames)
	for _, envName := range envNames {
		env, ok := envMap[envName]
		if !ok {
			continue
		}
		envUUID, err := uuid.Parse(env.UUID)
		if err != nil {
			return fmt.Errorf("invalid environment id %q: %w", envName, err)
		}
		provider, err := s.llmProviderRepo.GetByHandle(requested[envName].ProviderName, ouID)
		if err != nil {
			return fmt.Errorf("failed to get provider: %w", err)
		}
		if current := existing[envName]; current != nil && current.LLMProxy != nil &&
			current.LLMProxy.Configuration.Provider == provider.UUID.String() {
			continue
		}
		if err := policy.requireProvider(ctx, s.llmProxyDeploymentService, s.gatewayRepo,
			ouID, provider.UUID, envUUID); err != nil {
			// The returned message names the provider and environment; the ids are for operators.
			logger.GetLogger(ctx).Info("Refused LLM provider placement",
				"ouID", ouID, "providerUUID", provider.UUID, "environmentUUID", envUUID, "error", err)
			return fmt.Errorf("LLM provider %q in environment %s: %w", requested[envName].ProviderName, envName, err)
		}
	}
	return nil
}

// llmProxyGateway is the gateway the agent's LLM proxy is placed on in the environment, whatever the placement's
// status (placementPolicy.ownGateway).
func (s *agentConfigurationService) llmProxyGateway(
	ctx context.Context, policy placementPolicy, proxyHandle, ouID string, envUUID uuid.UUID,
) (*models.Gateway, error) {
	placed, err := s.placedGatewaysOfProxy(ctx, proxyHandle, ouID)
	if err != nil {
		return nil, err
	}
	return policy.ownGateway(s.gatewayRepo, ouID, envUUID, placed)
}

// placedGatewaysOfProxy is the gateways the LLM proxy is placed on; none when the proxy is gone.
func (s *agentConfigurationService) placedGatewaysOfProxy(ctx context.Context, proxyHandle, ouID string) ([]string, error) {
	placed, err := s.llmProxyDeploymentService.PlacedGatewaysOfProxy(ctx, proxyHandle, ouID)
	if err != nil && !errors.Is(err, utils.ErrLLMProxyNotFound) {
		return nil, fmt.Errorf("failed to list the gateways proxy %s is placed on: %w", proxyHandle, err)
	}
	return placed, nil
}

// errMCPEnvNotDeployable reports that an MCP proxy cannot back an agent binding in an
// environment. Not a failure: the connection is still recorded and its env vars are still
// injected, they just resolve to nothing until the proxy gains an endpoint there.
var errMCPEnvNotDeployable = errors.New("MCP proxy has no deployable endpoint in this environment")

// resolveDeployableMCPGateway returns the gateway that can back an agent binding to proxy in
// envUUID. It is the single definition of deployability: the proxy needs an endpoint bound to
// the environment, a shared gateway artifact owned by that binding, and a gateway mapped to
// the environment. Any of those missing yields errMCPEnvNotDeployable; every other error is
// unexpected and worth surfacing.
func (s *agentConfigurationService) resolveDeployableMCPGateway(
	ctx context.Context, proxy *models.MCPProxy, ouID string, envUUID uuid.UUID,
) (*models.Gateway, error) {
	if endpoint, _ := resolveMCPEndpointForEnv(proxy, envUUID.String()); endpoint == nil {
		return nil, errMCPEnvNotDeployable
	}
	sharedArtifactUUID := mcpProxyEnvArtifactUUID(proxy, envUUID.String())
	if sharedArtifactUUID == uuid.Nil {
		s.logger.Warn("Treating MCP environment as non-deployable; missing shared artifact",
			"ouID", ouID, "correlationID", utils.GetCorrelationId(ctx),
			"environmentUUID", envUUID, "mcpProxyUUID", proxy.UUID)
		return nil, errMCPEnvNotDeployable
	}
	gateway, err := s.placedGatewayForMCPArtifact(ctx, sharedArtifactUUID, ouID, envUUID)
	if err != nil {
		if errors.Is(err, errNoGatewayForEnvironment) {
			return nil, errMCPEnvNotDeployable
		}
		return nil, err
	}
	return gateway, nil
}

// mcpEnvGateway is one environment's resolution of the gateway an MCP proxy binding would use.
type mcpEnvGateway struct {
	gateway *models.Gateway
	err     error
}

// resolveMCPEnvGateways resolves every requested environment's gateway exactly once and refuses, before
// the caller changes anything, a binding the agent cannot use. A platform-hosted agent is refused any
// self-hosted gateway; an external agent is refused one only where the proxy uses Agent Identity, which
// self-hosted gateways cannot validate. A resolution that fails is kept in the result for the caller's
// per-environment handling (deferred, strict or not deployable).
func (s *agentConfigurationService) resolveMCPEnvGateways(
	ctx context.Context, ouID string, proxiesByEnv map[string]*models.MCPProxy, envMap map[string]*models.EnvironmentResponse,
	policy placementPolicy,
) (map[string]mcpEnvGateway, error) {
	resolved := make(map[string]mcpEnvGateway, len(proxiesByEnv))
	for envName, proxy := range proxiesByEnv {
		envUUID, err := uuid.Parse(envMap[envName].UUID)
		if err != nil {
			return nil, fmt.Errorf("invalid environment id %q: %w", envName, err)
		}
		gateway, err := s.resolveDeployableMCPGateway(ctx, proxy, ouID, envUUID)
		if err == nil {
			refused := policy.refusedBy(gateway, mcpProxySecurityForEnv(proxy, envUUID.String()))
			switch {
			case refused.has(ruleManagedConsumer):
				return nil, errMCPProxyOnSelfHostedGateway(proxy, envName)
			case refused.has(ruleAgentIdentity):
				return nil, fmt.Errorf("%w: MCP proxy %s is on self-hosted gateway %s in environment %s; use API key security",
					errMCPIdentityOnSelfHostedGateway, mcpProxyHandle(proxy), gateway.Name, envName)
			}
		}
		resolved[envName] = mcpEnvGateway{gateway: gateway, err: err}
	}
	return resolved, nil
}

// errMCPProxyOnSelfHostedGateway refuses a platform-hosted agent's binding to an MCP proxy whose
// gateway in the environment is self-hosted (see placementPolicy).
func errMCPProxyOnSelfHostedGateway(proxy *models.MCPProxy, envName string) error {
	return fmt.Errorf("%w: MCP proxy %s is on a self-hosted gateway in environment %s; platform-hosted agents can only use MCP proxies on managed gateways; use a separate MCP proxy for self-hosted gateways",
		utils.ErrInvalidInput, mcpProxyHandle(proxy), envName)
}

// errMCPGatewayNotManaged reports that an MCP proxy resolves to a self-hosted gateway in an environment
// where the agent may not use it: the agent may only use managed gateways, or the proxy uses Agent
// Identity there, which a self-hosted gateway cannot validate. The proxy-side and binding checks keep
// this from happening; if it does anyway, the agent gets no URL there rather than one that points its
// traffic at a gateway it cannot use.
var errMCPGatewayNotManaged = errors.New("MCP proxy is on a self-hosted gateway in this environment")

// mcpArtifactGateway is the gateway the agent reaches the MCP proxy's shared per-environment artifact
// through, or errMCPGatewayNotManaged (logged) when the policy refuses that gateway for the proxy's
// security in the environment.
func (s *agentConfigurationService) mcpArtifactGateway(
	ctx context.Context, policy placementPolicy, proxy *models.MCPProxy, artifactUUID uuid.UUID, ouID string, envUUID uuid.UUID,
) (*models.Gateway, error) {
	gateway, err := s.placedGatewayForMCPArtifact(ctx, artifactUUID, ouID, envUUID)
	if err != nil {
		return nil, err
	}
	refused := policy.refusedBy(gateway, mcpProxySecurityForEnv(proxy, envUUID.String()))
	switch {
	case refused.has(ruleManagedConsumer):
		s.logger.Warn("Leaving the agent's MCP URL empty; the proxy is on a self-hosted gateway in this environment",
			"ouID", ouID, "environmentUUID", envUUID, "artifactUUID", artifactUUID, "gatewayUUID", gateway.UUID)
		return nil, errMCPGatewayNotManaged
	case refused.has(ruleAgentIdentity):
		s.logger.Warn("Leaving the agent's MCP URL empty; the proxy uses Agent Identity on a self-hosted gateway in this environment",
			"ouID", ouID, "environmentUUID", envUUID, "artifactUUID", artifactUUID, "gatewayUUID", gateway.UUID)
		return nil, errMCPGatewayNotManaged
	}
	return gateway, nil
}

// placedGatewayForMCPArtifact returns the gateway the MCP proxy's shared per-environment
// artifact is placed on, whatever the placement's status and hosting.
func (s *agentConfigurationService) placedGatewayForMCPArtifact(
	ctx context.Context, artifactUUID uuid.UUID, ouID string, envUUID uuid.UUID,
) (*models.Gateway, error) {
	var deployed []string
	if s.mcpProxyService != nil && s.mcpProxyService.deploymentRepo != nil {
		ids, err := s.mcpProxyService.deploymentRepo.PlacedGateways(ctx, ouID, artifactUUID)
		if err != nil {
			return nil, fmt.Errorf("failed to list deployed gateways for MCP artifact %s: %w", artifactUUID, err)
		}
		deployed = ids
	}
	return resolveEgressGatewayForArtifact(s.gatewayRepo, ouID, envUUID, deployed, nil)
}

// buildLLMProxyConfig constructs proxy configuration from request.
// Returns the proxy config, provider API key ID, provider UUID, provider secret KV path, the
// scoped ID used to derive the proxy's handle, and any error. The provider UUID is needed by
// rollbackProxies to revoke the provider API key on failure. The scoped ID is returned so callers
// can name related resources (deployment, proxy API key) without re-deriving it from proxy.Handle.
//
// The proxy handle folds in the target provider's UUID, so a proxy's identity is always
// provider-specific. This matters most on a provider swap (processEnvProviderChange): the
// replacement proxy is created before the old one is deleted, so if the handle didn't vary by
// provider, the new proxy would collide with the still-live old one under the exact same handle.
func (s *agentConfigurationService) buildLLMProxyConfig(
	ctx context.Context,
	config *models.AgentConfiguration,
	envName string,
	envMapping models.EnvModelConfigRequest,
) (*models.LLMProxy, string, string, *secretmanagersvc.SecretLocation, string, error) {
	project, err := s.ocClient.GetProject(ctx, config.OUID, config.ProjectName)
	if err != nil {
		return nil, "", "", nil, "", fmt.Errorf("failed to get project from openchoreo: %w", err)
	}

	// Get provider details
	provider, err := s.llmProviderRepo.GetByHandle(envMapping.ProviderName, config.OUID)
	if err != nil {
		return nil, "", "", nil, "", fmt.Errorf("failed to get provider: %w", err)
	}

	providerHash := sha256.Sum256([]byte(provider.UUID.String()))
	scopedID := fmt.Sprintf("%s-%s",
		scopedProxyIdentifier(config.ProjectName, config.AgentID, config.Name, envName),
		hex.EncodeToString(providerHash[:4]))
	proxyName := fmt.Sprintf("%s-proxy", scopedID)
	contextPath := fmt.Sprintf("/%s", scopedID)

	apiKeyId := ""
	providerUUID := provider.UUID.String()
	var providerSecretLoc *secretmanagersvc.SecretLocation

	// Parse project UUID
	projectUUID, err := uuid.Parse(project.UUID)
	if err != nil {
		return nil, "", "", nil, "", fmt.Errorf("invalid project UUID from openchoreo: %w", err)
	}

	// Build proxy configuration
	proxyConfig := &models.LLMProxy{
		Description: fmt.Sprintf("LLM proxy for agent %s", config.AgentID),
		ProjectUUID: projectUUID,
		Configuration: models.LLMProxyConfig{
			Name:       proxyName,
			Version:    models.DefaultProxyVersion,
			Context:    &contextPath,
			Provider:   provider.UUID.String(),
			Security:   newProxyIngressSecurity(provider),
			Policies:   envMapping.Configuration.Policies,
			Resilience: envMapping.Configuration.Resilience,
		},
	}

	var upstreamAuthConfig models.UpstreamAuth

	providerSecurityConfig := provider.Configuration.Security
	if providerSecurityConfig != nil && providerSecurityConfig.Enabled != nil && *providerSecurityConfig.Enabled {
		// Provider is secured.
		providerApiKeyConfig := providerSecurityConfig.APIKey

		if providerApiKeyConfig != nil && providerApiKeyConfig.Enabled != nil && *providerApiKeyConfig.Enabled {
			// Provider api key security is enabled.
			// Resolved before anything is created, so a provider whose credential the
			// upstream contract can't carry fails with nothing to roll back.
			upstreamHeader, err := providerUpstreamAPIKeyAuth(provider)
			if err != nil {
				return nil, "", "", nil, "", err
			}

			apiKey, err := s.llmProviderAPIKeyService.CreateAPIKey(ctx, config.OUID, provider.UUID.String(), &models.CreateAPIKeyRequest{
				Name:        proxyName,
				DisplayName: proxyName,
				Purpose:     models.APIKeyPurposeConsoleManaged,
			})
			s.logger.Info("Created provider API key", "providerUUID", provider.UUID.String(), "providerKeyName", proxyName)
			if err != nil {
				return nil, "", "", nil, "", fmt.Errorf("failed to create api key for provider: %w", err)
			}

			apiKeyId = apiKey.KeyID

			// Encrypt the provider API key for storage in UpstreamAuth.SecretRef
			encrypted, err := utils.EncryptBytes([]byte(apiKey.APIKey), s.encryptionKey)
			if err != nil {
				// revoke created api key
				if revokeErr := s.llmProviderAPIKeyService.RevokeAPIKey(ctx, config.OUID, provider.UUID.String(), proxyName); revokeErr != nil {
					s.logger.Error(
						"Failed to revoke provider API key after encryption failure",
						"providerUUID", provider.UUID.String(),
						"providerKeyName", proxyName,
						"error", revokeErr,
					)
				}
				return nil, "", "", nil, "", fmt.Errorf("failed to encrypt provider API key: %w", err)
			}
			encoded := base64.StdEncoding.EncodeToString(encrypted)
			upstreamAuthConfig.Type = utils.StrAsStrPointer(models.AuthTypeAPIKey)
			upstreamAuthConfig.Header = utils.StrAsStrPointer(upstreamHeader)
			upstreamAuthConfig.SecretRef = &encoded // Store encrypted value instead of plaintext
			upstreamAuthConfig.Value = nil          // No plaintext in DB
			proxyConfig.Configuration.UpstreamAuth = &upstreamAuthConfig
		}
	}

	return proxyConfig, apiKeyId, providerUUID, providerSecretLoc, scopedID, nil
}

// buildLLMProxyUpdateConfig builds a proxy config for the Update flow (Scenario B).
// It preserves the existing proxy's Name, Context, Security, and ProjectUUID —
// only mutable fields (Provider, UpstreamAuth, Policies) are updated.
func (s *agentConfigurationService) buildLLMProxyUpdateConfig(
	config *models.AgentConfiguration,
	envMapping models.EnvModelConfigRequest,
	existingProxy *models.LLMProxy,
) (*models.LLMProxy, string, error) {
	provider, err := s.llmProviderRepo.GetByHandle(envMapping.ProviderName, config.OUID)
	if err != nil {
		return nil, "", fmt.Errorf("failed to get provider: %w", err)
	}
	providerUUID := provider.UUID.String()

	proxyConfig := &models.LLMProxy{
		Description: fmt.Sprintf("LLM proxy for agent %s", config.AgentID),
		ProjectUUID: existingProxy.ProjectUUID,
		Configuration: models.LLMProxyConfig{
			Name:         existingProxy.Configuration.Name,
			Version:      models.DefaultProxyVersion,
			Context:      existingProxy.Configuration.Context,
			Provider:     provider.UUID.String(),
			Security:     existingProxy.Configuration.Security,
			Policies:     envMapping.Configuration.Policies,
			UpstreamAuth: existingProxy.Configuration.UpstreamAuth,
			Resilience:   envMapping.Configuration.Resilience,
		},
	}

	return proxyConfig, providerUUID, nil
}

// siblingProviderVarName derives the provider variable name from the URL and API key names the
// config already uses, so all three variables share one prefix. Those two names are kept as
// persisted when a config is renamed or its provider switched, while the config name moves on;
// deriving from the config name alone would then give the provider variable a different prefix.
// It only applies while both names still follow the default <PREFIX>_URL / <PREFIX>_API_KEY pair
// with the same prefix (or the bare URL / API_KEY). Any other name, for example a custom
// OPENAI_BASE_URL, is the user's own choice and gives no prefix to infer, so it returns false
// and the caller falls back to the config name.
func siblingProviderVarName(urlName, apiKeyName string) (string, bool) {
	fromURL, okURL := providerNameFromDefault(urlName, "URL")
	fromKey, okKey := providerNameFromDefault(apiKeyName, "API_KEY")
	if !okURL || !okKey || fromURL != fromKey {
		return "", false
	}
	return fromURL, true
}

// providerNameFromDefault returns the provider variable name that goes with name when name is the
// default variable for suffix: "<PREFIX>_<suffix>" gives "<PREFIX>_PROVIDER" and the bare
// "<suffix>" gives "PROVIDER".
func providerNameFromDefault(name, suffix string) (string, bool) {
	switch {
	case name == suffix:
		return "PROVIDER", true
	case strings.HasSuffix(name, "_"+suffix):
		return strings.TrimSuffix(name, suffix) + "PROVIDER", true
	}
	return "", false
}

// buildEnvironmentVariables generates environment variable templates from config name.
// If overrides are provided, user-supplied names take precedence over auto-generated ones.
// Validates all names using ValidateEnvironmentVariableName.
func (s *agentConfigurationService) buildEnvironmentVariables(configName string, overrides []models.EnvironmentVariableConfig) ([]EnvConfigTemplate, error) {
	return s.buildEnvironmentVariablesForKeys(configName, overrides, llmEnvVarKeyOrder)
}

// templatesTrackedIn keeps the templates whose key has a row in rows (one environment's stored
// variables). A config's templates are built once for all environments, but a variable can exist
// in some environments only, so injection must follow each environment's own rows.
func templatesTrackedIn(templates []EnvConfigTemplate, rows []models.AgentEnvConfigVariable) []EnvConfigTemplate {
	tracked := make(map[string]bool, len(rows))
	for _, v := range rows {
		tracked[v.VariableKey] = true
	}
	kept := make([]EnvConfigTemplate, 0, len(templates))
	for _, t := range templates {
		if tracked[t.Key] {
			kept = append(kept, t)
		}
	}
	return kept
}

// llmEnvVarKeyOrder is the fixed order of an LLM configuration's env var keys.
var llmEnvVarKeyOrder = []string{"url", "apikey", "provider"}

// persistedLLMEnvVarKeys returns the LLM env var keys present in names (key -> variable name),
// in the fixed order. A config created before the provider variable existed has no "provider"
// entry; a rename of its other variables must neither validate nor re-inject one. Falls back to
// every key when names holds none of them, so a config with no stored rows behaves as before.
func persistedLLMEnvVarKeys(names map[string]string) []string {
	keys := make([]string, 0, len(llmEnvVarKeyOrder))
	for _, k := range llmEnvVarKeyOrder {
		if _, ok := names[k]; ok {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return llmEnvVarKeyOrder
	}
	return keys
}

// buildEnvironmentVariablesForKeys is buildEnvironmentVariables restricted to the given keys:
// only those are generated, and only their names are checked for duplicates.
func (s *agentConfigurationService) buildEnvironmentVariablesForKeys(configName string, overrides []models.EnvironmentVariableConfig, keyOrder []string) ([]EnvConfigTemplate, error) {
	// Sanitize: Replace any character not in A-Za-z0-9_ with '_'
	prefix := strings.Map(func(r rune) rune {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			return r
		}
		return '_'
	}, configName)

	// Convert to uppercase
	prefix = strings.ToUpper(prefix)

	// If prefix starts with a digit, prepend underscore
	if len(prefix) > 0 && prefix[0] >= '0' && prefix[0] <= '9' {
		prefix = "_" + prefix
	}

	// Known keys with their secrets flag and auto-generated name
	type keyMeta struct {
		isSecret bool
		autoName string
	}
	knownKeys := map[string]keyMeta{
		"url":    {isSecret: false, autoName: fmt.Sprintf("%s_URL", prefix)},
		"apikey": {isSecret: true, autoName: fmt.Sprintf("%s_API_KEY", prefix)},
		// The LLM provider's template handle (openai, anthropic, ...). Plain value, never a secret.
		"provider": {isSecret: false, autoName: fmt.Sprintf("%s_PROVIDER", prefix)},
	}

	// Build override map from user input; reject unknown keys
	overrideMap := make(map[string]string)
	seen := make(map[string]bool)
	for _, ov := range overrides {
		if _, known := knownKeys[ov.Key]; !known {
			return nil, fmt.Errorf("unknown environment variable key %q: must be one of url, apikey, provider", ov.Key)
		}
		if seen[ov.Key] {
			return nil, fmt.Errorf("duplicate environment variable key %q", ov.Key)
		}
		seen[ov.Key] = true
		overrideMap[ov.Key] = ov.Name
	}

	// With no explicit provider name, follow the prefix of the URL / API key names (see
	// siblingProviderVarName) instead of the current config name.
	if _, ok := overrideMap["provider"]; !ok {
		if name, ok := siblingProviderVarName(overrideMap["url"], overrideMap["apikey"]); ok {
			knownKeys["provider"] = keyMeta{isSecret: false, autoName: name}
		}
	}

	// Determine final name for each key (override wins, then auto-generate).
	// Iterate in a fixed order so the returned slice is deterministic.
	envConfigTemplates := make([]EnvConfigTemplate, 0, len(keyOrder))
	usedNames := make(map[string]string) // name -> key, for duplicate detection
	for _, key := range keyOrder {
		meta := knownKeys[key]
		name := meta.autoName
		if customName, ok := overrideMap[key]; ok {
			name = customName
		}
		if err := utils.ValidateEnvironmentVariableName(name); err != nil {
			return nil, fmt.Errorf("invalid environment variable name %q for key %q: %w", name, key, err)
		}
		if conflictKey, exists := usedNames[name]; exists {
			return nil, fmt.Errorf("duplicate environment variable name %q for keys %q and %q", name, conflictKey, key)
		}
		usedNames[name] = key
		envConfigTemplates = append(envConfigTemplates, EnvConfigTemplate{
			Key:             key,
			Name:            name,
			IsSecret:        meta.isSecret,
			Value:           "",
			SecretReference: "",
		})
	}

	return envConfigTemplates, nil
}

// buildMCPMappingEnvironmentVariables produces the URL and API key env var templates for an MCP mapping.
func (s *agentConfigurationService) buildMCPMappingEnvironmentVariables(mappingName string, overrides []models.EnvironmentVariableConfig) ([]EnvConfigTemplate, error) {
	prefix := strings.Map(func(r rune) rune {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			return r
		}
		return '_'
	}, mappingName)
	prefix = strings.ToUpper(prefix)
	if len(prefix) > 0 && prefix[0] >= '0' && prefix[0] <= '9' {
		prefix = "_" + prefix
	}

	type keyMeta struct {
		isSecret bool
		autoName string
	}
	knownKeys := map[string]keyMeta{
		"url":    {isSecret: false, autoName: fmt.Sprintf("%s_URL", prefix)},
		"apikey": {isSecret: true, autoName: fmt.Sprintf("%s_API_KEY", prefix)},
	}
	overrideMap := make(map[string]string)
	seen := make(map[string]bool)
	for _, ov := range overrides {
		if _, known := knownKeys[ov.Key]; !known {
			return nil, fmt.Errorf("unknown environment variable key %q for mapping %q: must be one of url, apikey", ov.Key, mappingName)
		}
		if seen[ov.Key] {
			return nil, fmt.Errorf("duplicate environment variable key %q", ov.Key)
		}
		seen[ov.Key] = true
		overrideMap[ov.Key] = ov.Name
	}

	keyOrder := []string{"url", "apikey"}
	envConfigTemplates := make([]EnvConfigTemplate, 0, len(keyOrder))
	usedNames := make(map[string]string)
	for _, key := range keyOrder {
		meta := knownKeys[key]
		name := meta.autoName
		if customName, ok := overrideMap[key]; ok {
			name = customName
		}
		if err := utils.ValidateEnvironmentVariableName(name); err != nil {
			return nil, fmt.Errorf("invalid environment variable name %q for key %q: %w", name, key, err)
		}
		if conflictKey, exists := usedNames[name]; exists {
			return nil, fmt.Errorf("duplicate environment variable name %q for keys %q and %q", name, conflictKey, key)
		}
		usedNames[name] = key
		envConfigTemplates = append(envConfigTemplates, EnvConfigTemplate{
			Key:      key,
			Name:     name,
			IsSecret: meta.isSecret,
		})
	}
	return envConfigTemplates, nil
}

func buildAgentMCPConfigProxy(
	config *models.AgentConfiguration,
	mapping *models.EnvAgentMCPMapping,
	source *models.MCPProxy,
	envName string,
	ouID string,
	handle string,
) *models.MCPProxy {
	// The agent configuration no longer deploys its own artifact: it reuses the single
	// gateway artifact the proxy deployed for this environment. That artifact lives at the
	// proxy's base context, so the injected proxy URL derived from this value is the shared
	// per-environment URL (identical for every agent that references the proxy).
	// A project proxy is served at /<project><context>, so the URL injected into the agent must
	// carry the project prefix; an org proxy's context is used as is.
	context := mcpGatewayContext(source, "")
	name := handle
	version := source.Version
	if source.Artifact != nil && source.Artifact.Version != "" {
		version = source.Artifact.Version
	}
	if version == "" {
		version = source.Configuration.Version
	}

	// The source proxy groups one or more endpoints; each endpoint is bound to at most
	// one environment (uq_proxy_env_single). Flatten the endpoint bound to this mapping's
	// environment into the flat, single-environment config that the deployment YAML
	// builder consumes. If no endpoint is bound to this environment the upstream stays
	// empty and deployment fails clearly ("upstream URL is required").
	endpoint, _ := resolveMCPEndpointForEnv(source, mapping.EnvironmentUUID.String())
	var upstream models.UpstreamConfig
	var resilience *models.Resilience
	var policies []models.MCPPolicy
	var capabilities *models.MCPProxyCapabilities
	var security *models.SecurityConfig
	var specVersions []string
	if endpoint != nil {
		cfg := endpoint.Configuration
		if cfg.Upstream != nil {
			upstreamEndpoint := *cfg.Upstream
			upstream.Main = &upstreamEndpoint
		}
		resilience = cfg.Resilience
		policies = cfg.Policies
		capabilities = cfg.Capabilities
		security = cfg.Security
		specVersions = cfg.SpecVersions
	}

	return &models.MCPProxy{
		UUID:        mapping.ArtifactUUID,
		Description: config.Description,
		Status:      source.Status,
		Configuration: models.MCPProxyConfig{
			Name:         name,
			Version:      version,
			Context:      &context,
			Vhost:        source.Configuration.Vhost,
			SpecVersion:  source.Configuration.SpecVersion,
			SpecVersions: specVersions,
			Upstream:     upstream,
			Resilience:   resilience,
			Policies:     policies,
			Capabilities: capabilities,
			Security:     security,
		},
		OrganizationName: ouID,
		ID:               handle,
		Name:             name,
		Handle:           handle,
		Version:          version,
	}
}

// resolveMCPEndpointForEnv finds the endpoint bound to the given environment on a
// preloaded source proxy, returning that endpoint and its environment-binding join row.
// The uq_proxy_env_single constraint guarantees at most one endpoint per environment, so
// the first match is the only match. Returns (nil, nil) when the proxy has no endpoint
// bound to that environment (or the proxy / its Endpoints graph was not preloaded).
func resolveMCPEndpointForEnv(proxy *models.MCPProxy, envID string) (*models.MCPProxyEndpoint, *models.MCPProxyEndpointEnvironment) {
	if proxy == nil {
		return nil, nil
	}
	envID = strings.TrimSpace(envID)
	if envID == "" {
		return nil, nil
	}
	for i := range proxy.Endpoints {
		endpoint := &proxy.Endpoints[i]
		for j := range endpoint.Environments {
			ee := &endpoint.Environments[j]
			if ee.EnvironmentUUID.String() == envID {
				return endpoint, ee
			}
		}
	}
	return nil, nil
}

func buildMCPProxyMapping(sourceProxyUUID uuid.UUID, deployedProxy *models.MCPProxy) *models.MCPProxyMapping {
	return &models.MCPProxyMapping{
		UUID:               deployedProxy.UUID,
		SourceMCPProxyUUID: sourceProxyUUID,
		Description:        deployedProxy.Description,
		Status:             models.StatusCreated,
		Configuration:      deployedProxy.Configuration,
	}
}

// ensureMCPEnvVarRows creates the per-environment MCP env var name rows (with empty secret
// references) for a config/environment. The repository uses ON CONFLICT DO NOTHING on
// the config/environment/name/key unique constraint, so concurrent callers race safely.
func (s *agentConfigurationService) ensureMCPEnvVarRows(ctx context.Context, configUUID, envUUID uuid.UUID, envTemplates []EnvConfigTemplate) error {
	variables := make([]models.AgentEnvConfigVariable, 0, len(envTemplates))
	for _, envTemplate := range envTemplates {
		variables = append(variables, models.AgentEnvConfigVariable{
			ConfigUUID:      configUUID,
			EnvironmentUUID: envUUID,
			VariableName:    envTemplate.Name,
			VariableKey:     envTemplate.Key,
			SecretReference: "",
		})
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		return s.envVariableRepo.CreateBatch(ctx, tx, variables)
	})
}

// CleanupEnvironmentMCPArtifacts removes all MCP-proxy data tied to a deleted environment.
// (a) Every agent-scoped MCP mapping deployed into the env is fully torn down (gateway
// artifact deletion broadcast, credential/secret cleanup, and DB rows). (b) The env's block
// is stripped from every org-level MCP proxy blueprint. Best-effort: per-item transactions,
// errors aggregated and returned but never fatal to the caller.
func (s *agentConfigurationService) CleanupEnvironmentMCPArtifacts(ctx context.Context, ouID string, envUUID uuid.UUID, envName string) error {
	if s.envMCPMappingRepo == nil {
		return nil
	}

	var errs []error

	// (a) Agent-scoped mappings deployed into this environment.
	mappings, err := s.envMCPMappingRepo.ListByEnvironment(ctx, envUUID)
	if err != nil {
		errs = append(errs, fmt.Errorf("list MCP mappings for environment %s: %w", envUUID, err))
	}
	for i := range mappings {
		mapping := &mappings[i]
		config, err := s.agentConfigRepo.GetByUUID(ctx, mapping.ConfigUUID, ouID)
		if err != nil {
			errs = append(errs, fmt.Errorf("mapping %s: load config %s: %w", mapping.ArtifactUUID, mapping.ConfigUUID, err))
			continue
		}
		if config == nil {
			errs = append(errs, fmt.Errorf("mapping %s: config %s not found", mapping.ArtifactUUID, mapping.ConfigUUID))
			continue
		}

		policy := platformAgentPolicy
		if agentComp, agentErr := s.ocClient.GetComponent(ctx, ouID, config.ProjectName, config.AgentID); agentErr != nil {
			s.logger.Warn("failed to determine agent type during MCP env cleanup, assuming internal", "configUUID", config.UUID, "err", agentErr)
		} else {
			policy = placementPolicyFor(agentComp)
		}

		existingVarNames, err := s.loadExistingVarNames(ctx, config.UUID)
		if err != nil {
			errs = append(errs, fmt.Errorf("mapping %s: load env var names: %w", mapping.ArtifactUUID, err))
			continue
		}
		envTemplates, err := s.buildMCPMappingEnvironmentVariables(config.Name, varNamesToOverrides(existingVarNames))
		if err != nil {
			errs = append(errs, fmt.Errorf("mapping %s: build env vars: %w", mapping.ArtifactUUID, err))
			continue
		}

		// isLastEnv: only strip the shared Component-CR env vars when this env was the
		// config's last remaining MCP mapping.
		isLastEnv := true
		if siblings, listErr := s.envMCPMappingRepo.ListByConfig(ctx, config.UUID); listErr != nil {
			s.logger.Warn("failed to list sibling MCP mappings during env cleanup; treating as last env", "configUUID", config.UUID, "err", listErr)
		} else {
			for j := range siblings {
				if siblings[j].EnvironmentUUID != envUUID {
					isLastEnv = false
					break
				}
			}
		}

		if err := s.removeMCPMappingEnvironment(ctx, config, mapping, envName, ouID, config.ProjectName, config.AgentID, envTemplates, policy, isLastEnv); err != nil {
			errs = append(errs, fmt.Errorf("mapping %s: teardown: %w", mapping.ArtifactUUID, err))
		}
	}

	// (b) Org-level MCP proxies — remove the vanished environment's endpoint bindings.
	if s.mcpProxyRepo != nil && s.mcpProxyService != nil {
		const pageSize = 100
		for offset := 0; ; offset += pageSize {
			proxies, _, listErr := s.mcpProxyRepo.List(ctx, ouID, repositories.MCPProxyListFilter{AllProjects: true, Limit: pageSize, Offset: offset})
			if listErr != nil {
				errs = append(errs, fmt.Errorf("list MCP proxies (offset %d): %w", offset, listErr))
				break
			}
			for _, proxy := range proxies {
				if proxy == nil {
					continue
				}
				if err := s.mcpProxyService.RemoveEnvironmentFromEndpoints(ctx, proxy, envUUID, ouID); err != nil {
					errs = append(errs, fmt.Errorf("remove env %s from proxy %s: %w", envUUID, proxy.UUID, err))
				}
			}
			if len(proxies) < pageSize {
				break
			}
		}
	}

	return errors.Join(errs...)
}

// varNamesToOverrides converts a key→name map to a slice of EnvironmentVariableConfig.
// Used when passing existing DB names as overrides to buildEnvironmentVariables.
func varNamesToOverrides(names map[string]string) []models.EnvironmentVariableConfig {
	if len(names) == 0 {
		return nil
	}
	overrides := make([]models.EnvironmentVariableConfig, 0, len(names))
	for key, name := range names {
		overrides = append(overrides, models.EnvironmentVariableConfig{Key: key, Name: name})
	}
	return overrides
}

// mcpEnvTemplatesForConfig rebuilds the config's MCP env var templates from the variable
// names currently persisted for it, so the names the agent already runs with (including user
// overrides) survive instead of being re-derived from the config name.
func (s *agentConfigurationService) mcpEnvTemplatesForConfig(
	ctx context.Context, config *models.AgentConfiguration,
) ([]EnvConfigTemplate, error) {
	vars, err := s.envVariableRepo.ListByConfig(ctx, config.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to load existing variable names: %w", err)
	}
	return s.mcpEnvTemplatesFromVars(config, vars)
}

// mcpEnvTemplatesFromVars is mcpEnvTemplatesForConfig for callers that already hold the
// config's variable rows.
func (s *agentConfigurationService) mcpEnvTemplatesFromVars(
	config *models.AgentConfiguration, vars []models.AgentEnvConfigVariable,
) ([]EnvConfigTemplate, error) {
	envTemplates, err := s.buildMCPMappingEnvironmentVariables(config.Name, varNamesToOverrides(s.variableNameMap(config.UUID, vars)))
	if err != nil {
		return nil, errors.Join(utils.ErrInvalidInput, err)
	}
	return envTemplates, nil
}

// resolveEnvironmentUUID resolves an environment name to its UUID.
func (s *agentConfigurationService) resolveEnvironmentUUID(
	ctx context.Context, ouID, environmentName string,
) (uuid.UUID, error) {
	env, err := s.ocClient.GetEnvironment(ctx, ouID, environmentName)
	if err != nil {
		return uuid.Nil, fmt.Errorf("failed to get environment %q: %w", environmentName, err)
	}
	envUUID, err := uuid.Parse(env.UUID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("invalid environment UUID %q: %w", env.UUID, err)
	}
	return envUUID, nil
}

// loadExistingVarNames loads the variable key→name mapping from DB for a config.
// Names are config-level (identical across all environments). The first occurrence per key
// is used; a warning is logged if divergence is detected (indicates a data integrity problem).
func (s *agentConfigurationService) loadExistingVarNames(ctx context.Context, configUUID uuid.UUID) (map[string]string, error) {
	vars, err := s.envVariableRepo.ListByConfig(ctx, configUUID)
	if err != nil {
		return nil, fmt.Errorf("failed to load existing variable names: %w", err)
	}
	return s.variableNameMap(configUUID, vars), nil
}

func (s *agentConfigurationService) variableNameMap(configUUID uuid.UUID, vars []models.AgentEnvConfigVariable) map[string]string {
	result := make(map[string]string)
	for _, v := range vars {
		if existing, already := result[v.VariableKey]; already {
			if existing != v.VariableName {
				s.logger.Warn(
					"environment variable name diverged across environments — using first-occurrence value",
					"configUUID", configUUID,
					"key", v.VariableKey,
					"firstValue", existing,
					"divergedValue", v.VariableName,
				)
			}
		} else {
			result[v.VariableKey] = v.VariableName
		}
	}
	return result
}

func (s *agentConfigurationService) loadSecretRefForConfigEnv(ctx context.Context, configUUID, envUUID uuid.UUID) (string, error) {
	vars, err := s.envVariableRepo.ListByConfigAndEnv(ctx, configUUID, envUUID)
	if err != nil {
		return "", fmt.Errorf("failed to load environment variables for SecretReference lookup: %w", err)
	}
	for _, v := range vars {
		if v.SecretReference != "" {
			return v.SecretReference, nil
		}
	}
	return "", nil
}

func (s *agentConfigurationService) updateMCPMappingSecretReference(ctx context.Context, configUUID, envUUID uuid.UUID, secretRefName string) error {
	result := s.db.WithContext(ctx).Model(&models.AgentEnvConfigVariable{}).
		Where("config_uuid = ? AND environment_uuid = ? AND variable_key = ?", configUUID, envUUID, "apikey").
		Update("secret_reference", secretRefName)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		return nil
	}
	var count int64
	if err := s.db.WithContext(ctx).Model(&models.AgentEnvConfigVariable{}).
		Where("config_uuid = ? AND environment_uuid = ? AND variable_key = ?", configUUID, envUUID, "apikey").
		Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return fmt.Errorf("apikey environment variable row not found")
	}
	return nil
}

func (s *agentConfigurationService) removeMCPMappingAPIKeyEnvVar(ctx context.Context, config *models.AgentConfiguration, envName string, envTemplates []EnvConfigTemplate, firstEnvName string) {
	var keysToRemove []string
	for _, t := range envTemplates {
		if t.Key == "apikey" && strings.TrimSpace(t.Name) != "" {
			keysToRemove = append(keysToRemove, t.Name)
		}
	}
	if len(keysToRemove) == 0 {
		return
	}
	if err := s.ocClient.RemoveReleaseBindingEnvVars(ctx, config.OUID, config.ProjectName, config.AgentID, envName, keysToRemove); err != nil {
		s.logger.Warn("failed to remove MCP API key env var from ReleaseBinding", "environment", envName, "err", err)
	}
	if firstEnvName != "" && envName == firstEnvName {
		if err := s.ocClient.RemoveComponentEnvironmentVariables(ctx, config.OUID, config.ProjectName, config.AgentID, keysToRemove); err != nil {
			s.logger.Warn("failed to remove MCP API key env var from Component CR", "environment", envName, "err", err)
		}
	}
}

func (s *agentConfigurationService) ensureMCPMappingCredentials(ctx context.Context, config *models.AgentConfiguration, mapping *models.EnvAgentMCPMapping, envName, ouID string) (string, error) {
	keyName := mcpMappingAPIKeyName(config, envName)
	// storageUUID scopes the key to this agent (persistence + listing); apiID is the shared
	// per-environment proxy artifact the gateway validates the key against.
	storageUUID := mapping.ArtifactUUID
	apiID := s.resolveMCPMappingAPIID(ctx, mapping, ouID)
	if apiID == uuid.Nil {
		return "", fmt.Errorf("MCP proxy shared artifact not found for environment %s", envName)
	}
	secretRefName, err := s.loadSecretRefForConfigEnv(ctx, config.UUID, mapping.EnvironmentUUID)
	if err != nil {
		return "", err
	}
	keyExists, err := s.mcpMappingAPIKeyExists(storageUUID, keyName)
	if err != nil {
		return "", fmt.Errorf("failed to inspect MCP API key for environment %s: %w", envName, err)
	}
	if secretRefName != "" && keyExists {
		if err := s.revokeStaleMCPMappingAPIKeys(ctx, ouID, config, envName, apiID, storageUUID, keyName); err != nil {
			return "", fmt.Errorf("failed to revoke stale MCP API keys for environment %s: %w", envName, err)
		}
		return secretRefName, nil
	}

	proxyAPIKey, err := s.createMCPMappingAPIKey(ctx, ouID, config, envName, apiID, storageUUID, keyName)
	if err != nil {
		return "", fmt.Errorf("failed to generate MCP API key for environment %s: %w", envName, err)
	}
	createdKeyName := proxyAPIKey.KeyID

	agentAppHandle := agentAppIdentifier(config.ProjectName, config.AgentID, envName)
	_, createdApp, err := s.aiApplicationService.EnsureAndBind(
		ctx, ouID, config.ProjectName, config.AgentID, envName,
		agentAppHandle,
		fmt.Sprintf("%s Application", config.AgentID),
	)
	// undo revokes the key and removes the application if this call created it (createdApp is valid even
	// when err is set) and nothing else uses it. It must also finish when the request was cancelled.
	undo := func(cause string) {
		undoCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mcpActivationCleanupTimeout)
		defer cancel()
		if revokeErr := s.revokeMCPMappingAPIKey(undoCtx, ouID, config, envName, apiID, storageUUID, createdKeyName); revokeErr != nil {
			s.logger.Warn("failed to revoke MCP API key after "+cause, "environment", envName, "err", revokeErr)
		}
		if !createdApp {
			return
		}
		if delErr := s.aiApplicationService.DeleteIfUnused(undoCtx, ouID, config.ProjectName, config.AgentID, envName, mapping.EnvironmentUUID); delErr != nil {
			s.logger.Warn("failed to delete AI application after "+cause, "environment", envName, "err", delErr)
		}
	}
	if err != nil {
		undo("AI application failure")
		return "", fmt.Errorf("failed to ensure AI application for MCP environment %s: %w", envName, err)
	}

	secretLoc := mcpMappingSecretLocation(config, ouID, envName)
	newSecretRefName, err := s.secretClient.CreateSecret(ctx, secretLoc,
		map[string]string{secretmanagersvc.SecretKeyAPIKey: proxyAPIKey.APIKey})
	if err != nil {
		undo("secret persistence failure")
		return "", fmt.Errorf("failed to store MCP API key in KV for environment %s: %w", envName, err)
	}

	if err := s.updateMCPMappingSecretReference(ctx, config.UUID, mapping.EnvironmentUUID, newSecretRefName); err != nil {
		if delErr := s.secretClient.DeleteSecret(ctx, secretLoc, newSecretRefName); delErr != nil {
			s.logger.Warn("failed to delete MCP API key secret after env var update failure", "environment", envName, "err", delErr)
		}
		undo("env var update failure")
		return "", fmt.Errorf("failed to update MCP API key env reference for %s: %w", envName, err)
	}
	if secretRefName != "" && secretRefName != newSecretRefName {
		s.logger.Info("MCP mapping SecretReference replaced", "environment", envName, "oldSecretRef", secretRefName, "newSecretRef", newSecretRefName)
	}
	if err := s.revokeStaleMCPMappingAPIKeys(ctx, ouID, config, envName, apiID, storageUUID, keyName); err != nil {
		return "", fmt.Errorf("failed to revoke stale MCP API keys for environment %s: %w", envName, err)
	}
	return newSecretRefName, nil
}

func (s *agentConfigurationService) reconcileMCPMappingCredentials(ctx context.Context, config *models.AgentConfiguration, mapping *models.EnvAgentMCPMapping, sourceProxy *models.MCPProxy, envName, ouID string, envTemplates []EnvConfigTemplate, policy placementPolicy, firstEnvName string) error {
	if mcpProxyAPIKeySecurityEnabled(sourceProxy, mapping.EnvironmentUUID.String()) {
		if _, err := s.ensureMCPMappingCredentials(ctx, config, mapping, envName, ouID); err != nil {
			return err
		}
		return nil
	}

	if err := s.cleanupMCPMappingCredentials(ctx, config, mapping, envName, ouID); err != nil {
		return err
	}
	if err := s.updateMCPMappingSecretReference(ctx, config.UUID, mapping.EnvironmentUUID, ""); err != nil {
		return fmt.Errorf("failed to clear MCP API key env reference for %s: %w", envName, err)
	}
	if !policy.external() {
		s.removeMCPMappingAPIKeyEnvVar(ctx, config, envName, envTemplates, firstEnvName)
	}
	return nil
}

// cleanupNewMCPMapping tears a partially created binding back down. deleteEnvVars must be
// false when the environment's env var rows predate this attempt — a backfill binds an
// environment that was already promoted, and dropping its variable rows would strip the
// agent's MCP variable names entirely, leaving it worse off than the failed binding.
//
// When the key revoke cannot be recorded the binding is left in place, so its key stays
// stored and revocable instead of being deleted with the artifact unrecorded.
func (s *agentConfigurationService) cleanupNewMCPMapping(ctx context.Context, config *models.AgentConfiguration, mapping *models.EnvAgentMCPMapping, envName, ouID string, deleteEnvVars bool) {
	if err := s.cleanupMCPMappingCredentials(ctx, config, mapping, envName, ouID); err != nil {
		s.logger.Error("kept a partially created MCP mapping: its API key revoke could not be recorded",
			"environment", envName, "artifactUUID", mapping.ArtifactUUID, "err", err)
		return
	}
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if deleteEnvVars {
			if err := s.envVariableRepo.DeleteByConfigAndEnv(ctx, tx, config.UUID, mapping.EnvironmentUUID); err != nil {
				return err
			}
		}
		if mapping.ID != 0 {
			if err := s.envMCPMappingRepo.Delete(ctx, tx, mapping.ID); err != nil {
				return err
			}
		}
		return s.deleteMCPMappingArtifacts(ctx, tx, ouID, mapping.ArtifactUUID)
	}); err != nil {
		s.logger.Warn("failed to clean up new MCP mapping after partial failure", "environment", envName, "artifactUUID", mapping.ArtifactUUID, "err", err)
	}
}

func uniqueVariableNames(vars []models.AgentEnvConfigVariable) []string {
	seen := make(map[string]struct{}, len(vars))
	names := make([]string, 0, len(vars))
	for _, v := range vars {
		if strings.TrimSpace(v.VariableName) == "" {
			continue
		}
		if _, ok := seen[v.VariableName]; ok {
			continue
		}
		seen[v.VariableName] = struct{}{}
		names = append(names, v.VariableName)
	}
	return names
}

func variableNamesForEnv(vars []models.AgentEnvConfigVariable, envUUID uuid.UUID) []string {
	filtered := make([]models.AgentEnvConfigVariable, 0, len(vars))
	for _, v := range vars {
		if v.EnvironmentUUID == envUUID {
			filtered = append(filtered, v)
		}
	}
	return uniqueVariableNames(filtered)
}

// dedupeEnvVariablesByKey collapses per-environment DB rows into config-level entries.
// Rows are stored per-environment but the variable name is config-level — agent source code
// reads url/apikey by the same env var name regardless of which provider is bound to a given
// environment. First occurrence per key wins.
func (s *agentConfigurationService) dedupeEnvVariablesByKey(configUUID uuid.UUID, vars []models.AgentEnvConfigVariable) []models.EnvironmentVariableConfig {
	seen := make(map[string]string)
	result := make([]models.EnvironmentVariableConfig, 0, len(vars))
	for _, v := range vars {
		if existing, already := seen[v.VariableKey]; already {
			if existing != v.VariableName {
				s.logger.Warn(
					"environment variable name differs across environments — using first-occurrence value",
					"configUUID", configUUID,
					"key", v.VariableKey,
					"firstValue", existing,
					"otherValue", v.VariableName,
				)
			}
			continue
		}
		seen[v.VariableKey] = v.VariableName
		result = append(result, models.EnvironmentVariableConfig{Name: v.VariableName, Key: v.VariableKey})
	}
	return result
}

// undeployAndDeleteDeployment removes a deployment created during a failed
// operation. DeleteLLMProxyDeployment rejects deployments still in the
// Deployed state (ErrDeploymentIsDeployed), so an active deployment must be
// undeployed first — mirroring the post-success cleanup path in Update().
// gatewayID may be empty for older rollback resources that predate gateway
// tracking; the undeploy step is skipped in that case and only delete is
// attempted (best-effort, matching the rest of this rollback path).
func (s *agentConfigurationService) undeployAndDeleteDeployment(ctx context.Context, proxyHandle string, deploymentID uuid.UUID, gatewayID, ouID string) {
	if gatewayID != "" {
		if _, err := s.llmProxyDeploymentService.UndeployLLMProxyDeployment(ctx, proxyHandle, deploymentID.String(), gatewayID, ouID); err != nil &&
			!errors.Is(err, utils.ErrDeploymentNotActive) {
			s.logger.Error(
				"Failed to undeploy deployment during rollback",
				"proxyHandle", proxyHandle,
				"deploymentID", deploymentID,
				"error", err,
			)
		}
	}
	if err := s.llmProxyDeploymentService.DeleteLLMProxyDeployment(proxyHandle, deploymentID.String(), ouID); err != nil {
		s.logger.Error(
			"Failed to delete deployment during rollback",
			"proxyHandle", proxyHandle,
			"deploymentID", deploymentID,
			"error", err,
		)
	}
}

// restorePriorDeployment points the gateway back at res.restoreDeploymentID and deletes the deployment it
// replaced. The replaced one is kept when the restore fails, so the proxy is never left with nothing.
func (s *agentConfigurationService) restorePriorDeployment(res rollbackResource, ouID string) {
	if res.restoreDeploymentID == uuid.Nil {
		return
	}
	_, err := s.llmProxyDeploymentService.RestoreLLMProxyDeployment(
		res.proxyHandle, res.restoreDeploymentID.String(), res.gatewayID, ouID)
	if err != nil && !errors.Is(err, utils.ErrDeploymentAlreadyDeployed) {
		s.logger.Error("Failed to restore prior deployment during rollback",
			"proxyHandle", res.proxyHandle, "deploymentID", res.restoreDeploymentID,
			"supersededDeploymentID", res.supersededDeploymentID, "error", err)
		return
	}
	outcome := "Restored prior deployment during rollback"
	if err != nil {
		outcome = "Prior deployment was already deployed during rollback"
	}
	s.logger.Info(outcome, "proxyHandle", res.proxyHandle, "deploymentID", res.restoreDeploymentID)

	if res.supersededDeploymentID == uuid.Nil || res.supersededDeploymentID == res.restoreDeploymentID {
		return
	}
	if err := s.llmProxyDeploymentService.DeleteLLMProxyDeployment(
		res.proxyHandle, res.supersededDeploymentID.String(), ouID); err != nil {
		s.logger.Error("Failed to delete superseded deployment during rollback",
			"proxyHandle", res.proxyHandle, "deploymentID", res.supersededDeploymentID, "error", err)
	}
}

// rollbackProxies cleans up created proxies, deployments, and API keys on failure
func (s *agentConfigurationService) rollbackProxies(ctx context.Context, resources []rollbackResource, ouID string) {
	s.logger.Warn("Rolling back created proxies and API keys", "count", len(resources))

	// Track unique proxies to delete
	proxyHandles := make(map[string]bool)

	// Clean up each resource
	for _, res := range resources {
		// Delete provider API key from KV and SecretReference
		if res.providerSecretLoc != nil {
			if err := s.secretClient.DeleteSecret(ctx, *res.providerSecretLoc, res.secretRefName); err != nil {
				kvPath, _ := res.providerSecretLoc.KVPath()
				s.logger.Error("Failed to delete provider API key during rollback",
					"kvPath", kvPath, "error", err)
			}
		}
		// Delete proxy API key from KV and SecretReference
		if res.proxySecretLoc != nil {
			if err := s.secretClient.DeleteSecret(ctx, *res.proxySecretLoc, res.secretRefName); err != nil {
				kvPath, _ := res.proxySecretLoc.KVPath()
				s.logger.Error("Failed to delete proxy API key during rollback",
					"kvPath", kvPath, "error", err)
			}
		}

		// Revoke the proxy API key if one was created
		if res.proxyAPIKeyID != "" {
			if err := s.llmProxyAPIKeyService.RevokeAPIKey(ctx, ouID, res.proxyHandle, res.proxyAPIKeyID); err != nil {
				s.logger.Error(
					"Failed to revoke proxy API key during rollback",
					"proxyHandle", res.proxyHandle,
					"apiKeyID", res.proxyAPIKeyID,
					"error", err,
				)
			} else {
				s.logger.Info(
					"Revoked proxy API key during rollback",
					"proxyHandle", res.proxyHandle,
					"apiKeyID", res.proxyAPIKeyID,
				)
			}
		}

		// Delete the AI application only if this operation created it and nothing uses it by now.
		// Application resources come last, so this operation's own keys are already revoked.
		if res.createdNewApp {
			if err := s.aiApplicationService.DeleteIfUnused(ctx, ouID, res.appProjectName, res.appAgentID, res.appEnvName, res.appEnvUUID); err != nil {
				s.logger.Warn("Failed to delete AI application during rollback (best-effort)",
					"agentID", res.appAgentID, "envName", res.appEnvName, "error", err)
			}
		}

		// Undeploy deployment — only if a deployment was actually created.
		if res.proxyHandle != "" && res.deploymentID != uuid.Nil {
			s.undeployAndDeleteDeployment(ctx, res.proxyHandle, res.deploymentID, res.gatewayID, ouID)
		}

		// Revoke provider API key if one was created (CRIT-3).
		if res.providerAPIKeyID != "" && res.providerUUID != "" {
			if err := s.llmProviderAPIKeyService.RevokeAPIKey(ctx, ouID, res.providerUUID, res.providerAPIKeyID); err != nil {
				s.logger.Error(
					"Failed to revoke provider API key during rollback",
					"providerAPIKeyID", res.providerAPIKeyID,
					"providerUUID", res.providerUUID,
					"error", err,
				)
			} else {
				s.logger.Info(
					"Revoked provider API key during rollback",
					"providerAPIKeyID", res.providerAPIKeyID,
				)
			}
		}

		// Scenario B (in-place proxy update) rollback: the proxy pre-existed this
		// operation, so restore its prior configuration, then point the gateway back at
		// the old deployment without undeploying — the generic full-proxy teardown below
		// assumes the proxy was newly created.
		if res.priorProxyConfig != nil {
			if _, err := s.llmProxyService.Update(res.proxyHandle, ouID, res.priorProxyConfig); err != nil {
				s.logger.Error("Failed to restore prior proxy configuration during rollback",
					"proxyHandle", res.proxyHandle, "error", err)
			} else {
				s.logger.Info("Restored prior proxy configuration during rollback",
					"proxyHandle", res.proxyHandle)
			}
			s.restorePriorDeployment(res, ouID)
			continue
		}

		if res.proxyHandle != "" {
			proxyHandles[res.proxyHandle] = true
		}
	}

	// Revert DB mappings for Scenario A BEFORE deleting the replacement proxy
	// below (HIGH-4): the mapping's llm_proxy_uuid FK still points at the new
	// proxy at this point (processEnvProviderChange already committed that
	// repoint), and fk_env_mapping_proxy is ON DELETE CASCADE — deleting the
	// new proxy first would cascade-delete the mapping row outright, leaving
	// the environment with no LLM mapping at all instead of one merely
	// pointing at the old proxy. Reverting first repoints the FK away from the
	// new proxy so its deletion below only removes the orphaned proxy row.
	for _, res := range resources {
		if res.mappingID != 0 && res.oldProxyUUID != uuid.Nil {
			revertErr := s.db.Transaction(func(tx *gorm.DB) error {
				result := tx.Model(&models.EnvAgentModelMapping{}).
					Where("id = ?", res.mappingID).
					Update("llm_proxy_uuid", res.oldProxyUUID)
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected == 0 {
					return fmt.Errorf("mapping %d not found", res.mappingID)
				}
				return nil
			})
			if revertErr != nil {
				s.logger.Error(
					"Failed to revert DB mapping to old proxy UUID during rollback — mapping may be dangling",
					"mappingID", res.mappingID,
					"oldProxyUUID", res.oldProxyUUID,
					"error", revertErr,
				)
			}
		}
	}

	// Delete all unique proxies
	for handle := range proxyHandles {
		if err := s.llmProxyService.Delete(ctx, handle, ouID, s.llmProxyDeploymentService); err != nil {
			s.logger.Error(
				"Failed to delete proxy during rollback",
				"handle", handle,
				"error", err,
			)
		}
	}
}

// buildConfigResponse builds the full configuration response
func (s *agentConfigurationService) buildConfigResponse(ctx context.Context, config *models.AgentConfiguration, policy placementPolicy) (*models.AgentModelConfigResponse, error) {
	// Get environment names from OpenChoreo
	envs, err := s.infraResourceManager.ListOrgEnvironments(ctx, config.OUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}
	envMap := make(map[string]string)
	for _, env := range envs {
		envMap[env.UUID] = env.Name
	}

	s.logger.Info("Building config response", "configUUID", config.UUID, "envCount", len(envs))

	// Build environment model config map
	envModelConfig := make(map[string]models.EnvModelConfigResponse)
	for _, mapping := range config.EnvMappings {
		envName := envMap[mapping.EnvironmentUUID.String()]
		// Fall back to UUID if environment was deleted
		if envName == "" {
			envName = mapping.EnvironmentUUID.String()
		}

		var proxyInfo *models.LLMProxyInfo = nil
		if mapping.LLMProxy != nil {
			providerUUID := mapping.LLMProxy.ProviderUUID.String()
			authName, authIn := llmProxyAPIKeySecurity(mapping.LLMProxy)
			proxyInfo = &models.LLMProxyInfo{
				ProxyUUID:      utils.StrAsStrPointer(mapping.LLMProxy.UUID.String()),
				ProxyName:      utils.StrAsStrPointer(mapping.LLMProxy.Handle),
				ProviderUUID:   utils.StrAsStrPointer(providerUUID),
				AuthHeaderName: utils.StrAsStrPointer(authName),
				AuthIn:         utils.StrAsStrPointer(authIn),
				Policies:       mapping.PolicyConfiguration,
				Resilience:     mapping.LLMProxy.Configuration.Resilience,
			}
			if provider, err := s.llmProviderRepo.GetByUUID(providerUUID, config.OUID); err == nil {
				if provider.Artifact != nil {
					proxyInfo.ProviderName = utils.StrAsStrPointer(provider.Artifact.Handle)
				}
				proxyInfo.ProviderPolicies = provider.Configuration.Policies
			}

			// Add proxy URL for external agents (subsequent GET calls)
			if policy.external() {
				gateway, err := s.llmProxyGateway(ctx, policy, mapping.LLMProxy.Handle, config.OUID, mapping.EnvironmentUUID)
				if err == nil {
					url := buildPublicProxyURL(gateway, mapping.LLMProxy.Configuration.Context)
					proxyInfo.URL = &url
				}
			}
		}

		envModelConfig[envName] = models.EnvModelConfigResponse{
			EnvironmentName: envName,
			LLMProxy:        proxyInfo,
		}
	}
	for _, mapping := range config.EnvMCPMappings {
		envName := envMap[mapping.EnvironmentUUID.String()]
		if envName == "" {
			envName = mapping.EnvironmentUUID.String()
		}
		var proxyInfo *models.LLMProxyInfo
		if mapping.MCPProxy != nil {
			proxyName := ""
			if mapping.MCPProxy.Artifact != nil {
				proxyName = mapping.MCPProxy.Artifact.Handle
			}
			if proxyName == "" {
				proxyName = mapping.MCPProxy.Configuration.Name
			}
			proxyInfo = &models.LLMProxyInfo{
				ProxyUUID:      utils.StrAsStrPointer(mapping.ArtifactUUID.String()),
				ProviderName:   utils.StrAsStrPointer(proxyName),
				AuthHeaderName: utils.StrAsStrPointer(mcpProxyAPIKeyHeaderName(mapping.MCPProxy, mapping.EnvironmentUUID.String())),
			}
			sharedArtifactUUID := s.resolveMCPMappingAPIID(ctx, &mapping, config.OUID)
			if gateway, err := s.mcpArtifactGateway(ctx, policy, mapping.MCPProxy, sharedArtifactUUID, config.OUID, mapping.EnvironmentUUID); err == nil && sharedArtifactUUID != uuid.Nil {
				deployedProxy := buildAgentMCPConfigProxy(config, &mapping, mapping.MCPProxy, envName, config.OUID,
					mcpMappingProxyName(config.ProjectName, config.AgentID, config.Name, envName))
				// User-facing invoke URL in the config response: externally-reachable vhost.
				url := buildMCPProxyURL(gateway, deployedProxy.Configuration)
				proxyInfo.URL = &url
			}
		}
		envModelConfig[envName] = models.EnvModelConfigResponse{
			EnvironmentName: envName,
			LLMProxy:        proxyInfo,
		}
	}

	// Variable rows are stored per-environment but names are config-level — collapse to one entry per key.
	envVars := s.dedupeEnvVariablesByKey(config.UUID, config.EnvVariables)

	return &models.AgentModelConfigResponse{
		UUID:                 config.UUID.String(),
		Name:                 config.Name,
		Description:          config.Description,
		AgentID:              config.AgentID,
		Type:                 models.AgentConfigTypeFromID(config.TypeID),
		ProjectName:          config.ProjectName,
		EnvModelConfig:       envModelConfig,
		EnvironmentVariables: envVars,
		CreatedAt:            config.CreatedAt,
		UpdatedAt:            config.UpdatedAt,
	}, nil
}

// envCredentialKeys returns the keys (environment UUIDs) of the credential map, for safe logging.
func envCredentialKeys(m map[string]envCredentialData) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// buildExternalAgentConfigResponse builds response with one-time credentials for external agents
func (s *agentConfigurationService) buildExternalAgentConfigResponse(
	ctx context.Context,
	config *models.AgentConfiguration,
	envCredentials map[string]envCredentialData,
) (*models.AgentModelConfigResponse, error) {
	// Reload configuration with relationships (EnvMappings, LLMProxy, etc.)
	reloadedConfig, err := s.agentConfigRepo.GetByUUID(ctx, config.UUID, config.OUID)
	if err != nil {
		return nil, fmt.Errorf("failed to reload configuration: %w", err)
	}

	s.logger.Info(
		"Building external agent config response",
		"configUUID", config.UUID,
		"envMappingCount", len(reloadedConfig.EnvMappings),
		"envMCPMappingCount", len(reloadedConfig.EnvMCPMappings),
		"envCredentialCount", len(envCredentials),
	)

	// Get environment names
	envs, err := s.infraResourceManager.ListOrgEnvironments(ctx, config.OUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}
	envMap := make(map[string]string)
	for _, env := range envs {
		envMap[env.UUID] = env.Name
	}

	// Build environment model config map WITH credentials
	envModelConfig := make(map[string]models.EnvModelConfigResponse)
	for _, mapping := range reloadedConfig.EnvMappings {
		envUUID := mapping.EnvironmentUUID.String()
		envName := envMap[envUUID]
		if envName == "" {
			envName = envUUID
		}

		var proxyInfo *models.LLMProxyInfo
		if mapping.LLMProxy != nil {
			providerUUID := mapping.LLMProxy.ProviderUUID.String()
			authName, authIn := llmProxyAPIKeySecurity(mapping.LLMProxy)
			proxyInfo = &models.LLMProxyInfo{
				ProxyUUID:      utils.StrAsStrPointer(mapping.LLMProxy.UUID.String()),
				ProxyName:      utils.StrAsStrPointer(mapping.LLMProxy.Handle),
				ProviderUUID:   utils.StrAsStrPointer(providerUUID),
				AuthHeaderName: utils.StrAsStrPointer(authName),
				AuthIn:         utils.StrAsStrPointer(authIn),
				Policies:       mapping.PolicyConfiguration,
				Resilience:     mapping.LLMProxy.Configuration.Resilience,
			}
			if provider, err := s.llmProviderRepo.GetByUUID(providerUUID, config.OUID); err == nil {
				if provider.Artifact != nil {
					proxyInfo.ProviderName = utils.StrAsStrPointer(provider.Artifact.Handle)
				}
				proxyInfo.ProviderPolicies = provider.Configuration.Policies
			}

			// Add credentials for external agents
			if creds, ok := envCredentials[envUUID]; ok {
				proxyInfo.URL = &creds.proxyURL
				proxyInfo.APIKey = &creds.apiKey
				s.logger.Info(
					"Added credentials for external agent",
					"envUUID", envUUID,
					"hasProxyURL", creds.proxyURL != "",
					"hasAPIKey", creds.apiKey != "",
				)
			} else {
				s.logger.Warn(
					"No credentials found for environment",
					"envUUID", envUUID,
					"availableEnvUUIDs", envCredentialKeys(envCredentials),
				)
			}
		}

		envModelConfig[envName] = models.EnvModelConfigResponse{
			EnvironmentName: envName,
			LLMProxy:        proxyInfo,
		}
	}
	for _, mapping := range reloadedConfig.EnvMCPMappings {
		envUUID := mapping.EnvironmentUUID.String()
		envName := envMap[envUUID]
		if envName == "" {
			envName = envUUID
		}

		var proxyInfo *models.LLMProxyInfo
		if mapping.MCPProxy != nil {
			proxyName := ""
			if mapping.MCPProxy.Artifact != nil {
				proxyName = mapping.MCPProxy.Artifact.Handle
			}
			if proxyName == "" {
				proxyName = mapping.MCPProxy.Configuration.Name
			}
			proxyInfo = &models.LLMProxyInfo{
				ProxyUUID:      utils.StrAsStrPointer(mapping.ArtifactUUID.String()),
				ProviderName:   utils.StrAsStrPointer(proxyName),
				AuthHeaderName: utils.StrAsStrPointer(mcpProxyAPIKeyHeaderName(mapping.MCPProxy, mapping.EnvironmentUUID.String())),
			}
			sharedArtifactUUID := s.resolveMCPMappingAPIID(ctx, &mapping, config.OUID)
			var gateway *models.Gateway
			var gwErr error
			if sharedArtifactUUID != uuid.Nil {
				gateway, gwErr = s.mcpArtifactGateway(ctx, externalAgentPolicy, mapping.MCPProxy, sharedArtifactUUID, config.OUID, mapping.EnvironmentUUID)
			} else {
				gwErr = errNoGatewayForEnvironment
			}
			if creds, ok := envCredentials[envUUID]; ok {
				proxyInfo.URL = &creds.proxyURL
				if creds.apiKey != "" {
					proxyInfo.APIKey = &creds.apiKey
				}
				s.logger.Info(
					"Added MCP credentials for external agent",
					"envUUID", envUUID,
					"hasProxyURL", creds.proxyURL != "",
					"hasAPIKey", creds.apiKey != "",
				)
			} else if gwErr == nil {
				deployedProxy := buildAgentMCPConfigProxy(reloadedConfig, &mapping, mapping.MCPProxy, envName, config.OUID,
					mcpMappingProxyName(config.ProjectName, config.AgentID, config.Name, envName))
				// External agent's invoke URL: externally-reachable vhost.
				url := buildMCPProxyURL(gateway, deployedProxy.Configuration)
				proxyInfo.URL = &url
			} else {
				s.logger.Warn(
					"No MCP credentials found for environment",
					"envUUID", envUUID,
					"availableEnvUUIDs", envCredentialKeys(envCredentials),
				)
			}
		}

		envModelConfig[envName] = models.EnvModelConfigResponse{
			EnvironmentName: envName,
			LLMProxy:        proxyInfo,
		}
	}

	// Variable rows are stored per-environment but names are config-level — collapse to one entry per key.
	envVars := s.dedupeEnvVariablesByKey(reloadedConfig.UUID, reloadedConfig.EnvVariables)

	return &models.AgentModelConfigResponse{
		UUID:                 reloadedConfig.UUID.String(),
		Name:                 reloadedConfig.Name,
		Description:          reloadedConfig.Description,
		AgentID:              reloadedConfig.AgentID,
		Type:                 models.AgentConfigTypeFromID(reloadedConfig.TypeID),
		ProjectName:          reloadedConfig.ProjectName,
		EnvModelConfig:       envModelConfig,
		EnvironmentVariables: envVars,
		CreatedAt:            reloadedConfig.CreatedAt,
		UpdatedAt:            reloadedConfig.UpdatedAt,
	}, nil
}

func (s *agentConfigurationService) processRollBack(ctx context.Context, rollbackResources []rollbackResource, ouID string, configUUID uuid.UUID) {
	s.logger.Error("Rolling back created proxies and API keys", "count", len(rollbackResources))
	s.rollbackProxies(ctx, rollbackResources, ouID)
	s.compensatingDeleteConfig(ctx, configUUID, ouID)
	s.logger.Error("Rolled back created proxies and API keys", "count", len(rollbackResources))
}

// cleanupMCPConfig deletes a configuration whose create failed part way, with every mapping
// and artifact it made so far and each mapping's key secret. Deleting an artifact deletes its
// stored keys too, so every key is first revoked and recorded through revokeMCPMappingKeys.
// When that refuses, or the rows cannot be deleted, the error is returned and no secret is
// deleted: the configuration stays, with its keys stored and revocable, until it is deleted
// again. envMap names the environments in the records and the secrets' locations.
func (s *agentConfigurationService) cleanupMCPConfig(ctx context.Context, config *models.AgentConfiguration, ouID string,
	envMap map[string]*models.EnvironmentResponse,
) error {
	var mappings []models.EnvAgentMCPMapping
	if s.envMCPMappingRepo != nil {
		var err error
		if mappings, err = s.envMCPMappingRepo.ListByConfig(ctx, config.UUID); err != nil {
			s.logger.Warn("failed to clean up MCP configuration", "configUUID", config.UUID, "error", err)
			return fmt.Errorf("failed to list MCP environment mappings: %w", err)
		}
	}
	envNames := make(map[uuid.UUID]string, len(envMap))
	for name, env := range envMap {
		if id, err := uuid.Parse(env.UUID); err == nil {
			envNames[id] = name
		}
	}
	for i := range mappings {
		if err := s.revokeMCPMappingKeys(ctx, config, &mappings[i], envNames[mappings[i].EnvironmentUUID], ouID); err != nil {
			s.logger.Error("kept a partially created MCP configuration: its API key revoke could not be recorded",
				"configUUID", config.UUID, "error", err)
			return err
		}
	}
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.agentConfigRepo.Delete(ctx, tx, config.UUID, ouID); err != nil {
			return err
		}
		return s.deleteMCPMappingArtifacts(ctx, tx, ouID, mcpMappingArtifacts(mappings)...)
	}); err != nil {
		s.logger.Warn("failed to clean up MCP configuration", "configUUID", config.UUID, "error", err)
		return fmt.Errorf("failed to delete MCP configuration: %w", err)
	}
	for i := range mappings {
		s.deleteMCPMappingKeySecret(ctx, config, &mappings[i], envNames[mappings[i].EnvironmentUUID], ouID)
	}
	return nil
}

func (s *agentConfigurationService) ListAgentLLMConfigSecretReferences(ctx context.Context, agentID, ouID, environmentName string) (map[string]struct{}, error) {
	envUUID, err := s.resolveEnvironmentUUID(ctx, ouID, environmentName)
	if err != nil {
		return nil, err
	}
	refs, err := s.envVariableRepo.ListSecretReferencesByAgentAndEnv(ctx, agentID, ouID, envUUID)
	if err != nil {
		return nil, err
	}
	result := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		result[ref] = struct{}{}
	}
	return result, nil
}

func (s *agentConfigurationService) ListSystemManagedEnvVarKeys(
	ctx context.Context, agentID, ouID, projectName, environmentName string,
) (map[string]bool, error) {
	configured, err := s.listConfigsWithEnvVars(ctx, agentID, ouID, projectName, environmentName)
	if err != nil {
		return nil, err
	}

	keys := make(map[string]bool)
	for _, entry := range configured {
		for _, v := range entry.vars {
			keys[v.VariableName] = true
		}
	}
	return keys, nil
}

func (s *agentConfigurationService) ListSystemManagedConfigs(
	ctx context.Context, agentID, ouID, projectName, environmentName string,
) ([]SystemManagedConfigRef, error) {
	configured, err := s.listConfigsWithEnvVars(ctx, agentID, ouID, projectName, environmentName)
	if err != nil {
		return nil, err
	}

	refs := make([]SystemManagedConfigRef, 0, len(configured))
	for _, entry := range configured {
		refs = append(refs, SystemManagedConfigRef{Name: entry.config.Name, TypeID: entry.config.TypeID})
	}
	return refs, nil
}

// configWithEnvVars is one agent configuration together with the variable rows it
// injects into a single environment.
type configWithEnvVars struct {
	config *models.AgentConfiguration
	vars   []models.AgentEnvConfigVariable
}

// listConfigsWithEnvVars returns the agent's configurations that are set up for
// environmentName, each with its variable rows there. A configuration with no rows in
// the environment was never set up for it and is left out, which is the single
// definition of "system-managed here" that both ListSystemManagedEnvVarKeys and
// ListSystemManagedConfigs project from — the promotion block decides on the keys and
// words its refusal from the configurations, so the two must not be able to disagree.
func (s *agentConfigurationService) listConfigsWithEnvVars(
	ctx context.Context, agentID, ouID, projectName, environmentName string,
) ([]configWithEnvVars, error) {
	envUUID, err := s.resolveEnvironmentUUID(ctx, ouID, environmentName)
	if err != nil {
		return nil, err
	}

	configs, err := s.agentConfigRepo.ListByAgent(ctx, ouID, projectName, agentID, agentConfigListAll, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to list agent configurations: %w", err)
	}

	configured := make([]configWithEnvVars, 0, len(configs))
	for i := range configs {
		config := &configs[i]
		vars, err := s.envVariableRepo.ListByConfigAndEnv(ctx, config.UUID, envUUID)
		if err != nil {
			return nil, fmt.Errorf("failed to list env config variables for config %s: %w", config.UUID, err)
		}
		if len(vars) == 0 {
			continue
		}
		configured = append(configured, configWithEnvVars{config: config, vars: vars})
	}
	return configured, nil
}

// BuildSystemManagedEnvVarsFromConfig constructs system-managed env vars for a given
// agent and environment from every DB-backed agent config. Used during promotion when
// the target environment's ReleaseBinding doesn't have these vars yet, and when building
// a kind-sourced agent's Workload CR at creation. Returns no vars for an agent with no
// configs, so callers need not pre-check which config types the agent has.
func (s *agentConfigurationService) BuildSystemManagedEnvVarsFromConfig(
	ctx context.Context, agentID, ouID, projectName, environmentName string,
) ([]client.EnvVar, error) {
	configs, err := s.agentConfigRepo.ListByAgent(ctx, ouID, projectName, agentID, agentConfigListAll, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to list agent configurations: %w", err)
	}
	// Resolve the environment only once we know there is a config to build vars for.
	// This keeps the no-config case free of a remote environment lookup, so callers can
	// invoke this unconditionally instead of pre-checking which config types exist.
	if len(configs) == 0 {
		return nil, nil
	}

	envUUID, err := s.resolveEnvironmentUUID(ctx, ouID, environmentName)
	if err != nil {
		return nil, err
	}

	var result []client.EnvVar
	for i := range configs {
		config := &configs[i]
		vars, err := s.envVariableRepo.ListByConfigAndEnv(ctx, config.UUID, envUUID)
		if err != nil {
			return nil, fmt.Errorf("failed to list env config variables for config %s: %w", config.UUID, err)
		}
		if len(vars) == 0 {
			continue
		}

		urlValue := ""
		providerValue := ""
		switch config.TypeID {
		case models.AgentConfigTypeIDLLM:
			urlValue, providerValue, err = s.systemManagedLLMURL(ctx, config, ouID, environmentName, envUUID)
		case models.AgentConfigTypeIDMCP:
			urlValue, err = s.systemManagedMCPURL(ctx, config, ouID, environmentName, envUUID)
		default:
			err = nil
		}
		if err != nil {
			return nil, err
		}

		for _, v := range vars {
			envVar := client.EnvVar{Key: v.VariableName}
			switch {
			case v.SecretReference != "":
				envVar.ValueFrom = &client.EnvVarValueFrom{
					SecretKeyRef: &client.SecretKeyRef{
						Name: v.SecretReference,
						Key:  secretmanagersvc.SecretKeyAPIKey,
					},
				}
			case v.VariableKey == "url":
				envVar.Value = urlValue
			case v.VariableKey == "provider":
				if providerValue == "" {
					// Unresolved handle: leave the variable out, as buildLLMEnvVars does.
					continue
				}
				envVar.Value = providerValue
			default:
				envVar.Value = ""
			}
			result = append(result, envVar)
		}
	}

	return result, nil
}

// systemManagedLLMURL returns the gateway's IN-CLUSTER address for the config's LLM proxy.
// Its only consumer builds Workload/ReleaseBinding CRs, i.e. addresses read by an agent pod.
// Do not reuse it for an API response — see systemManagedMCPURL for the public counterpart.
// It also returns the LLM provider's template handle ("" when it cannot be resolved) for the
// optional provider env var.
func (s *agentConfigurationService) systemManagedLLMURL(
	ctx context.Context, config *models.AgentConfiguration, ouID, environmentName string, envUUID uuid.UUID,
) (string, string, error) {
	mapping, err := s.envMappingRepo.GetByConfigAndEnv(ctx, config.UUID, envUUID)
	if err != nil {
		return "", "", fmt.Errorf("failed to get LLM env mapping for %s: %w", environmentName, err)
	}
	if mapping.LLMProxy == nil {
		return "", "", fmt.Errorf("LLM proxy not found for mapping in environment %s", environmentName)
	}

	proxyHandle := strings.TrimSpace(mapping.LLMProxy.Handle)
	if proxyHandle == "" {
		proxyHandle = strings.TrimSpace(mapping.LLMProxy.Configuration.Name)
	}
	if proxyHandle == "" {
		return "", "", fmt.Errorf("LLM proxy handle not found for mapping in environment %s", environmentName)
	}

	gateway, err := s.llmProxyGateway(ctx, platformAgentPolicy, proxyHandle, ouID, envUUID)
	if err != nil {
		return "", "", fmt.Errorf("failed to resolve gateway for LLM proxy in %s: %w", environmentName, err)
	}
	proxyURL, err := buildInternalProxyURL(gateway, mapping.LLMProxy.Configuration.Context)
	if err != nil {
		return "", "", err
	}
	return proxyURL, s.providerTemplateHandle(mapping.LLMProxy.Configuration.Provider, ouID), nil
}

// systemManagedMCPURL returns the PUBLIC address for the config's MCP proxy. Unlike its LLM
// counterpart it must stay public: the same URL is the OAuth resource identifier, so an
// in-cluster address here would put an unroutable audience in every AgentID token.
func (s *agentConfigurationService) systemManagedMCPURL(
	ctx context.Context, config *models.AgentConfiguration, ouID, environmentName string, envUUID uuid.UUID,
) (string, error) {
	mappings, err := s.envMCPMappingRepo.ListByConfig(ctx, config.UUID)
	if err != nil {
		return "", fmt.Errorf("failed to list MCP env mappings for config %s: %w", config.UUID, err)
	}
	for i := range mappings {
		mapping := &mappings[i]
		if mapping.EnvironmentUUID != envUUID {
			continue
		}
		if mapping.MCPProxy == nil {
			return "", fmt.Errorf("MCP proxy not found for mapping in environment %s", environmentName)
		}
		sharedArtifactUUID := s.resolveMCPMappingAPIID(ctx, mapping, ouID)
		if sharedArtifactUUID == uuid.Nil {
			return "", fmt.Errorf("MCP proxy shared artifact not found for mapping in environment %s", environmentName)
		}
		gateway, err := s.mcpArtifactGateway(ctx, platformAgentPolicy, mapping.MCPProxy, sharedArtifactUUID, ouID, envUUID)
		if errors.Is(err, errMCPGatewayNotManaged) {
			return "", nil
		}
		if err != nil {
			return "", fmt.Errorf("failed to resolve gateway for MCP proxy in %s: %w", environmentName, err)
		}
		handle := mcpMappingProxyName(config.ProjectName, config.AgentID, config.Name, environmentName)
		deployedProxy := buildAgentMCPConfigProxy(config, mapping, mapping.MCPProxy, environmentName, ouID, handle)
		return buildMCPProxyURL(gateway, deployedProxy.Configuration), nil
	}
	return "", nil
}

// mcpProxyBindableFromProject reports whether an agent in the project with agentProjectUUID may bind
// the proxy as a tool. An org proxy must be published to the catalog; a project proxy must belong to
// the agent's own project, and any other project's proxy is reported as not found so its existence
// isn't leaked.
func mcpProxyBindableFromProject(proxy *models.MCPProxy, agentProjectUUID string) error {
	if proxy.ProjectUUID != nil {
		if *proxy.ProjectUUID != agentProjectUUID {
			return fmt.Errorf("MCP proxy %s not found: %w", proxyHandleOf(proxy), utils.ErrMCPProxyNotFound)
		}
		return nil
	}
	if proxy.Artifact == nil || !proxy.Artifact.InCatalog {
		return fmt.Errorf("%w: MCP proxy %s must be in catalog", utils.ErrInvalidInput, proxyHandleOf(proxy))
	}
	return nil
}

// requireProjectProxyInProject enforces only the project-proxy rule for createMCPConfig/updateMCPConfig: a
// project proxy must belong to the agent's project (else not found). An org proxy is not checked here, as
// before; the catalog requirement for org proxies lives in ValidateMCPProxiesInCatalog.
func (s *agentConfigurationService) requireProjectProxyInProject(
	ctx context.Context, proxy *models.MCPProxy, ouID, projectName string,
) error {
	if proxy.ProjectUUID == nil {
		return nil
	}
	return s.requireMCPProxyBindable(ctx, proxy, ouID, projectName)
}

// requireMCPProxyBindable applies mcpProxyBindableFromProject for an agent in projectName. The
// project's UUID is only looked up for a project proxy; an org proxy doesn't need it.
func (s *agentConfigurationService) requireMCPProxyBindable(
	ctx context.Context, proxy *models.MCPProxy, ouID, projectName string,
) error {
	agentProjectUUID := ""
	if proxy.ProjectUUID != nil {
		project, err := s.ocClient.GetProject(ctx, ouID, projectName)
		if err != nil {
			return fmt.Errorf("failed to resolve project %s: %w", projectName, err)
		}
		agentProjectUUID = project.UUID
	}
	return mcpProxyBindableFromProject(proxy, agentProjectUUID)
}
