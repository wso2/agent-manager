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

package wiring

import (
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/secretmanagersvc"
	"github.com/wso2/agent-manager/agent-manager-service/clients/thundersvc"
	"github.com/wso2/agent-manager/agent-manager-service/internal/managed"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/controllers"
	"github.com/wso2/agent-manager/agent-manager-service/events"
	"github.com/wso2/agent-manager/agent-manager-service/fileauth"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
	"github.com/wso2/agent-manager/agent-manager-service/vault"

	_ "github.com/wso2/agent-manager/agent-manager-service/vault/hashicorp" // Register the HashiCorp Vault provider.
	_ "github.com/wso2/agent-manager/agent-manager-service/vault/openbao"   // Register the standalone vault provider.
)

// AppParams contains all wired application dependencies
type AppParams struct {
	// SecretVaults are checked by the health probe.
	SecretVaults *vault.Vaults
	// Middleware
	AuthMiddleware jwtassertion.Middleware
	Logger         *slog.Logger
	OrgResolver    middleware.OrgResolver
	AuditRecorder  audit.Recorder
	// OUHandleLookup maps an OU ID to its handle for middleware.ApplyOrgOverride.
	OUHandleLookup middleware.OUHandleLookup

	// Controllers
	AgentController            controllers.AgentController
	InfraResourceController    controllers.InfraResourceController
	AgentTokenController       controllers.AgentTokenController
	EnvironmentController      controllers.EnvironmentController
	IdentityProviderController controllers.IdentityProviderController
	SettingsController         controllers.SettingsController
	OAuth2KeyController        controllers.OAuth2KeyController
	IdentityController         controllers.IdentityController
	EventsController           controllers.EventsController
	// LLMProviderTemplateController serves the LLM provider templates.
	LLMProviderTemplateController controllers.LLMProviderTemplateController
	// LLMProviderController serves the LLM providers.
	LLMProviderController controllers.LLMProviderController
	// ModelController serves the Models and model endpoints.
	ModelController controllers.ModelController
	// MCPServerController serves the MCP servers.
	MCPServerController controllers.MCPServerController
	// CatalogController serves the organization's catalog.
	CatalogController controllers.CatalogController
	// SubscriptionPlanController serves the subscription plans.
	SubscriptionPlanController controllers.SubscriptionPlanController
	AgentThunderReconciler     services.AgentThunderReconcilerService
	SecretJobWorker            services.SecretJobWorker

	// Services
	InfraResourceManager     services.InfraResourceManager
	AgentManagerService      services.AgentManagerService
	AgentTokenManagerService services.AgentTokenManagerService
	EnvironmentService       services.EnvironmentService
	EventDispatcher          services.EventDispatcherService
	// LLMProviderService and MCPServerService back the core's MCP tools on providers and servers.
	LLMProviderService services.LLMProviderService
	MCPServerService   services.MCPServerService
	// LLMProviderTemplateService backs the core's LLM provider template MCP tools.
	LLMProviderTemplateService services.LLMProviderTemplateService
	// SubscriptionPlanService backs the core's subscription plan MCP tools.
	SubscriptionPlanService services.SubscriptionPlanService
	// EventsCleaner drops a deleted project's or agent's event subscriptions
	// when the MCP delete tools remove it, as the REST deletes do.
	EventsCleaner services.EventsCleaner
	// ManagedResources writes the core resources modules manage (CoreAPI.Managed).
	ManagedResources *managed.Service
	// ManagedLookup reports which rows modules manage; StartModules gives it the module host.
	ManagedLookup *managed.Lookup

	// FileAuthService backs the file-based login endpoint. It is always
	// constructed; it reports itself disabled unless AUTH_MODE=file.
	FileAuthService fileauth.Service

	// Events
	EventBus       events.Bus
	EventPublisher events.Publisher

	// PlatformRepository stores organizations, projects, environments and agents.
	PlatformRepository repositories.PlatformRepository

	// Settings and clients the core services use.
	Config                       *config.Config
	EncryptionKey                []byte
	SecretRefKeys                utils.SecretRefKeys
	SecretManagementClient       secretmanagersvc.SecretManagementClient
	SecretStore                  *repositories.SecretStore
	IdentityClient               thundersvc.IdentityClient
	EnvThunderResolver           thundersvc.EnvThunderResolver
	AgentThunderClientRepository repositories.AgentThunderClientRepository
	AgentThunderProvisioning     services.AgentThunderProvisioningService

	// Database
	DB *gorm.DB
}

// TestClients contains all mock clients needed for testing
type TestClients struct {
	PlatformRepository repositories.PlatformRepository
	SecretMgmtClient   secretmanagersvc.SecretManagementClient
	// OUHandleLookup replaces the Thunder-backed OU ID → handle lookup when set.
	OUHandleLookup middleware.OUHandleLookup
	// MCPServerProbe replaces the MCP server probe when set, for a test whose MCP server listens on a loopback
	// address.
	MCPServerProbe *services.MCPServerProbe
}

func ProvideConfigFromPtr(config *config.Config) config.Config {
	return *config
}

func ProvideAuthMiddleware(config config.Config) jwtassertion.Middleware {
	var apiResourceMetadataURL, mcpResourceMetadataURL string
	// The metadata document answers 503 without an authorization server to
	// name (file sign-in has none), so a 401 that pointed at it would send the
	// client to a dead end. resource_metadata is optional (RFC 9728 §5.1).
	if config.ServerPublicURL != "" && len(config.OAuthAuthorizationServers) > 0 {
		baseURL := strings.TrimRight(config.ServerPublicURL, "/")
		apiResourceMetadataURL = baseURL + "/.well-known/oauth-protected-resource"
		mcpResourceMetadataURL = apiResourceMetadataURL + "/mcp"
	}
	return jwtassertion.JWTAuthMiddlewareWithResourceMetadataResolver(config.AuthHeader, func(r *http.Request) string {
		if r.URL.Path == "/mcp" || strings.HasPrefix(r.URL.Path, "/mcp/") {
			return mcpResourceMetadataURL
		}
		return apiResourceMetadataURL
	})
}

func ProvideJWTSigningConfig(config config.Config) config.JWTSigningConfig {
	return config.JWTSigning
}

// ProvideEncryptionKey decodes the hex-encoded encryption key from config.
func ProvideEncryptionKey(cfg config.Config) ([]byte, error) {
	return decodeEncryptionKey("ENCRYPTION_KEY", cfg.EncryptionKey)
}

func decodeEncryptionKey(name, value string) ([]byte, error) {
	key, err := hex.DecodeString(strings.TrimSpace(value))
	if err != nil {
		return nil, fmt.Errorf("failed to decode %s: %w", name, err)
	}
	if len(key) != vault.KeySize {
		return nil, fmt.Errorf("%s must decode to exactly %d bytes (got %d)", name, vault.KeySize, len(key))
	}
	return key, nil
}

// ProvideSecretRefKeys decodes the key ring the local vault opens values with.
func ProvideSecretRefKeys(cfg config.Config, encryptionKey []byte) (utils.SecretRefKeys, error) {
	keys := utils.SecretRefKeys{encryptionKey}
	for _, value := range strings.Split(cfg.PreviousEncryptionKeys, ",") {
		if strings.TrimSpace(value) == "" {
			continue
		}
		key, err := decodeEncryptionKey("ENCRYPTION_KEY_PREVIOUS", value)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, nil
}

// ProvideSecretVaults builds the active writer and keeps configured readers available for stored values and jobs.
func ProvideSecretVaults(cfg config.Config, keys utils.SecretRefKeys) (*vault.Vaults, error) {
	vaultCfg := vault.Config{EncryptionKey: keys[0], PreviousKeys: keys[1:], LegacyLocalWrites: !cfg.SecretManager.VaultBindLocalRows}
	return vault.Open(cfg.SecretManager.VaultProvider, vaultCfg, strings.Split(cfg.SecretManager.VaultReaders, ",")...)
}
