// Copyright (c) 2025, WSO2 LLC. (https://www.wso2.com).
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

package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/sync/errgroup"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/client"
	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/gen"
	"github.com/wso2/agent-manager/agent-manager-service/clients/secretmanagersvc"
	"github.com/wso2/agent-manager/agent-manager-service/clients/thundersvc"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/instrumentation"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
	"gorm.io/gorm"
)

type AgentManagerService interface {
	ListAgents(ctx context.Context, ouID string, projName string, labelFilter map[string]string, limit int32, offset int32) ([]*models.AgentResponse, int32, error)
	ListOrgAgents(ctx context.Context, ouID string) ([]*models.AgentSummary, error)
	// ListOrgAgentRegistry is ListOrgAgents with each agent's registry record attached
	// (GET /orgs/{org}/agents?view=registry).
	ListOrgAgentRegistry(ctx context.Context, ouID string) ([]*models.AgentSummary, error)
	// GetAgentWithRegistry returns the agent with its registry record, including its governance
	// in each environment, for the org-level agent overview.
	GetAgentWithRegistry(ctx context.Context, ouID string, projectName string, agentName string) (*models.AgentResponse, error)
	CreateAgent(ctx context.Context, ouID string, projectName string, req *spec.CreateAgentRequest) error
	// SetEntitlementChecker installs an optional subscription check for agent
	// creates. It is called once during startup, before the HTTP server begins serving.
	SetEntitlementChecker(checker EntitlementChecker)
	// SetComponentImageCleaner installs an optional cleanup of a deleted agent's build
	// images. It is called once during startup, before the HTTP server begins serving.
	SetComponentImageCleaner(cleaner ComponentImageCleaner)
	UpdateAgentBasicInfo(ctx context.Context, ouID string, projectName string, agentName string, req *spec.UpdateAgentBasicInfoRequest) (*models.AgentResponse, error)
	UpdateAgentBuildParameters(ctx context.Context, ouID string, projectName string, agentName string, req *spec.UpdateAgentBuildParametersRequest) (*models.AgentResponse, error)
	BuildAgent(ctx context.Context, ouID string, projectName string, agentName string, commitId string) (*models.BuildResponse, error)
	// DeleteAgent returns warnings for follow-up the user must do after a successful delete.
	DeleteAgent(ctx context.Context, ouID string, projectName string, agentName string) ([]AgentDeleteWarning, error)
	DeployAgent(ctx context.Context, ouID string, projectName string, agentName string, req *spec.DeployAgentRequest) (string, error)
	GetAgent(ctx context.Context, ouID string, projectName string, agentName string) (*models.AgentResponse, error)
	ListAgentBuilds(ctx context.Context, ouID string, projectName string, agentName string, limit int32, offset int32) ([]*models.BuildResponse, int32, error)
	GetBuild(ctx context.Context, ouID string, projectName string, agentName string, buildName string) (*models.BuildDetailsResponse, error)
	GetAgentDeployments(ctx context.Context, ouID string, projectName string, agentName string) ([]*models.DeploymentResponse, error)
	UpdateAgentDeploymentState(ctx context.Context, ouID string, projectName string, agentName string, environment string, state string) error
	GetAgentEndpoints(ctx context.Context, ouID string, projectName string, agentName string, environmentName string) (map[string]models.EndpointsResponse, error)
	GetAgentConfigurations(ctx context.Context, ouID string, projectName string, agentName string, environment string) ([]models.EnvVars, error)
	GetAgentFileMounts(ctx context.Context, ouID string, projectName string, agentName string, environment string) ([]models.FileMountEntry, error)
	GetAgentEnvConfig(ctx context.Context, ouID string, projectName string, agentName string, environment string) (*models.AgentConfig, error)
	GenerateName(ctx context.Context, ouID string, payload spec.ResourceNameRequest) (string, error)
	GetAgentResourceConfigs(ctx context.Context, ouID string, projectName string, agentName string, environment string) (*spec.AgentResourceConfigsResponse, error)
	UpdateAgentResourceConfigs(ctx context.Context, ouID string, projectName string, agentName string, environment string, req *spec.UpdateAgentResourceConfigsRequest) (*spec.AgentResourceConfigsResponse, error)
	PromoteAgent(ctx context.Context, ouID string, projectName string, agentName string, req *spec.PromoteAgentRequest) error
	UpdateAgentDeploySettings(ctx context.Context, ouID string, projectName string, agentName string, req *spec.UpdateAgentDeploySettingsRequest) error
	UpdateAgentConfigurations(ctx context.Context, ouID string, projectName string, agentName string, req *spec.UpdateAgentConfigurationsRequest) error
	RegenerateAgentTracingToken(ctx context.Context, ouID string, projectName string, agentName string, environmentName string, expiresIn string) (*TracingTokenRotationResult, error)
	GetAgentIdentity(ctx context.Context, ouID string, projectName string, agentName string) ([]models.AgentIdentityEnvironmentView, error)
	RegenerateAgentIdentitySecret(ctx context.Context, ouID string, projectName string, agentName string, environmentName string) (*models.AgentRegenerateSecretResponse, error)
	RevokeAgentIdentitySecret(ctx context.Context, ouID string, projectName string, agentName string, environmentName string) (models.AgentRevokeSecretResponse, error)
	ProvisionAgentIdentity(ctx context.Context, ouID string, projectName string, agentName string, environmentName string) (view models.AgentIdentityEnvironmentView, alreadyExisted bool, err error)
	RetryAgentIdentityProvisioning(ctx context.Context, ouID string, projectName string, agentName string, environmentName string) (models.AgentIdentityEnvironmentView, error)
	GetAgentRoles(ctx context.Context, ouID string, projectName string, agentName string, environmentName string) ([]thundersvc.ThunderRole, error)
	GetAgentGroups(ctx context.Context, ouID string, projectName string, agentName string, environmentName string) ([]thundersvc.ThunderGroup, error)
}

type agentManagerService struct {
	db                        *gorm.DB
	ocClient                  client.OpenChoreoClient
	secretMgmtClient          secretmanagersvc.SecretManagementClient
	gitRepositoryService      RepositoryService
	tokenManagerService       AgentTokenManagerService
	agentConfigRepo           repositories.AgentConfigRepository
	agentConfigurationService AgentConfigurationService
	agentKindService          AgentKindService
	artifactRepo              repositories.ArtifactRepository
	aiApplicationService      *AIApplicationService
	gatewayRepo               repositories.GatewayRepository
	agentThunderProvisioning  AgentThunderProvisioningService
	monitorManagerService     MonitorManagerService
	agentIdentityInjection    AgentIdentityInjectionService
	identityClient            thundersvc.IdentityClient
	buildSecretProvisioner    BuildSecretProvisioner
	entitlementChecker        EntitlementChecker
	imageCleaner              ComponentImageCleaner
	buildTokens               BuildTokenIssuer
	a2aPublisher              *A2APublisher
	a2aCardRepo               repositories.A2AAgentCardRepository
	deploymentRepo            repositories.DeploymentRepository
	gatewayEventsService      *GatewayEventsService
	exposure                  *AgentExposurePublisher
	restAgentKind             *RestAgentKind
	// shadowAgentRepo unlinks Shadow Agent Discovery findings onboarded as an
	// agent once the agent is deleted. Nil when the service has no database.
	shadowAgentRepo repositories.ShadowAgentRepository
	logger          *slog.Logger
	// registryRequests limits the Agent Registry requests of each organization.
	registryRequests registryRequestCount
	// userDisplays keeps the names of agent creators for a few minutes, so the
	// Agent Registry does not look up the same user in Thunder on every request.
	userDisplays userDisplayCache
}

func NewAgentManagerService(
	db *gorm.DB,
	OpenChoreoClient client.OpenChoreoClient,
	secretMgmtClient secretmanagersvc.SecretManagementClient,
	gitRepositoryService RepositoryService,
	tokenManagerService AgentTokenManagerService,
	agentConfigRepo repositories.AgentConfigRepository,
	agentConfigurationService AgentConfigurationService,
	agentKindService AgentKindService,
	artifactRepo repositories.ArtifactRepository,
	aiApplicationService *AIApplicationService,
	gatewayRepo repositories.GatewayRepository,
	agentThunderProvisioning AgentThunderProvisioningService,
	monitorManagerService MonitorManagerService,
	agentIdentityInjection AgentIdentityInjectionService,
	identityClient thundersvc.IdentityClient,
	buildSecretProvisioner BuildSecretProvisioner,
	buildTokens BuildTokenIssuer,
	a2aPublisher *A2APublisher,
	a2aCardRepo repositories.A2AAgentCardRepository,
	deploymentRepo repositories.DeploymentRepository,
	gatewayEventsService *GatewayEventsService,
	exposure *AgentExposurePublisher,
	restAgentKind *RestAgentKind,
	logger *slog.Logger,
) AgentManagerService {
	s := &agentManagerService{
		db:                        db,
		ocClient:                  OpenChoreoClient,
		secretMgmtClient:          secretMgmtClient,
		gitRepositoryService:      gitRepositoryService,
		tokenManagerService:       tokenManagerService,
		agentConfigRepo:           agentConfigRepo,
		agentConfigurationService: agentConfigurationService,
		agentKindService:          agentKindService,
		agentThunderProvisioning:  agentThunderProvisioning,
		monitorManagerService:     monitorManagerService,
		agentIdentityInjection:    agentIdentityInjection,
		identityClient:            identityClient,
		buildSecretProvisioner:    buildSecretProvisioner,
		buildTokens:               buildTokens,
		a2aPublisher:              a2aPublisher,
		a2aCardRepo:               a2aCardRepo,
		deploymentRepo:            deploymentRepo,
		gatewayEventsService:      gatewayEventsService,
		exposure:                  exposure,
		restAgentKind:             restAgentKind,
		artifactRepo:              artifactRepo,
		aiApplicationService:      aiApplicationService,
		gatewayRepo:               gatewayRepo,
		logger:                    logger,
	}
	// Built here rather than injected, so the exported constructor and the
	// wiring stay as they are.
	if db != nil {
		s.shadowAgentRepo = repositories.NewShadowAgentRepository(db)
	}
	return s
}

// -----------------------------------------------------------------------------
// Error Translation Helpers
// -----------------------------------------------------------------------------

// translateOrgError translates a generic ErrNotFound to ErrOrganizationNotFound
func translateOrgError(err error) error {
	if err != nil && errors.Is(err, utils.ErrNotFound) {
		return utils.ErrOrganizationNotFound
	}
	return err
}

// translateProjectError translates a generic ErrNotFound to ErrProjectNotFound
func translateProjectError(err error) error {
	if err != nil && errors.Is(err, utils.ErrNotFound) {
		return utils.ErrProjectNotFound
	}
	return err
}

// translateAgentError translates a generic ErrNotFound to ErrAgentNotFound
func translateAgentError(err error) error {
	if err != nil && errors.Is(err, utils.ErrNotFound) {
		return utils.ErrAgentNotFound
	}
	return err
}

// translateBuildError translates a generic ErrNotFound to ErrBuildNotFound
func translateBuildError(err error) error {
	if err != nil && errors.Is(err, utils.ErrNotFound) {
		return utils.ErrBuildNotFound
	}
	return err
}

// translateEnvironmentError translates a generic ErrNotFound to ErrEnvironmentNotFound
func translateEnvironmentError(err error) error {
	if err != nil && errors.Is(err, utils.ErrNotFound) {
		return utils.ErrEnvironmentNotFound
	}
	return err
}

// requireIngressGateway refuses an environment that has no INGRESS or BOTH gateway to expose an API agent through.
func (s *agentManagerService) requireIngressGateway(ouID string, env *models.EnvironmentResponse) error {
	envUUID, err := uuid.Parse(env.UUID)
	if err != nil {
		return fmt.Errorf("environment %s has an invalid UUID %q: %w", env.Name, env.UUID, err)
	}
	gateway, err := findIngressGateway(s.gatewayRepo, ouID, envUUID)
	if err != nil {
		return err
	}
	if gateway == nil {
		return fmt.Errorf("%w: environment %s has no ingress gateway", utils.ErrEnvironmentHasNoGateway, env.Name)
	}
	return nil
}

// requireIngressGatewayInLowestEnvironment is requireIngressGateway for the environment a build releases into.
func (s *agentManagerService) requireIngressGatewayInLowestEnvironment(ctx context.Context, ouID, projectName string) error {
	pipeline, err := s.ocClient.GetProjectDeploymentPipeline(ctx, ouID, projectName)
	if err != nil {
		return translatePipelineError(err)
	}
	lowestEnv := findLowestEnvironment(pipeline.PromotionPaths)
	if lowestEnv == "" {
		return fmt.Errorf("no environment found in deployment pipeline")
	}
	env, err := s.ocClient.GetEnvironment(ctx, ouID, lowestEnv)
	if err != nil {
		return translateEnvironmentError(err)
	}
	return s.requireIngressGateway(ouID, env)
}

// translatePipelineError translates a generic ErrNotFound to ErrDeploymentPipelineNotFound
func translatePipelineError(err error) error {
	if err != nil && errors.Is(err, utils.ErrNotFound) {
		return utils.ErrDeploymentPipelineNotFound
	}
	return err
}

// requiresGitSecretValidation reports whether the repository names a git secret that
// has to exist. Two different states both mean "no PAT-backed secret" and must not be
// validated: an absent secretRef (public repository) and an explicitly empty one, which
// prepareGitHubAppSource sets so the checkout workflow skips the ExternalSecret while
// the build secret provisioner writes the per-run secret itself.
func requiresGitSecretValidation(repository *spec.RepositoryConfig) bool {
	return repository != nil && repository.GetSecretRef() != ""
}

// validateGitSecretExists checks if the specified git secret exists in the organization
func (s *agentManagerService) validateGitSecretExists(ctx context.Context, ouID string, secretRef string) error {
	if secretRef == "" {
		return fmt.Errorf("git secret reference is empty")
	}

	secrets, err := s.ocClient.ListGitSecrets(ctx, ouID)
	if err != nil {
		s.logger.Error("Failed to list git secrets for validation", "ouID", ouID, "error", err)
		return fmt.Errorf("failed to validate git secret: %w", err)
	}

	for _, secret := range secrets {
		if secret.Name == secretRef {
			return nil
		}
	}

	s.logger.Error("Git secret not found", "ouID", ouID, "secretRef", secretRef)
	return utils.ErrGitSecretNotFound
}

// Build type constants
const (
	BuildTypeBuildpack = "buildpack"
	BuildTypeDocker    = "docker"
)

// -----------------------------------------------------------------------------
// Mapping Helper Functions
// -----------------------------------------------------------------------------

// mapBuildConfig converts spec.Build to client.BuildConfig
func mapBuildConfig(specBuild *spec.Build) *client.BuildConfig {
	if specBuild == nil {
		return nil
	}

	if specBuild.BuildpackBuild != nil {
		return &client.BuildConfig{
			Type: BuildTypeBuildpack,
			Buildpack: &client.BuildpackConfig{
				Language:        specBuild.BuildpackBuild.Buildpack.Language,
				LanguageVersion: utils.StrPointerAsStr(specBuild.BuildpackBuild.Buildpack.LanguageVersion, ""),
				RunCommand:      utils.StrPointerAsStr(specBuild.BuildpackBuild.Buildpack.RunCommand, ""),
			},
		}
	}

	if specBuild.DockerBuild != nil {
		return &client.BuildConfig{
			Type: BuildTypeDocker,
			Docker: &client.DockerConfig{
				DockerfilePath: specBuild.DockerBuild.Docker.DockerfilePath,
			},
		}
	}

	return nil
}

// mapConfigurationsWithSecrets converts spec.Configurations to client.Configurations
// handling secret env vars and file mounts by using secretKeyRef pointing to the K8s Secret created by SecretReference
func mapConfigurationsWithSecrets(specConfigs *spec.Configurations, secretReference string) *client.Configurations {
	if specConfigs == nil || (len(specConfigs.Env) == 0 && len(specConfigs.Files) == 0) {
		return nil
	}

	configs := &client.Configurations{}

	if len(specConfigs.Env) > 0 {
		configs.Env = make([]client.EnvVar, len(specConfigs.Env))
		for i, env := range specConfigs.Env {
			if env.GetIsSensitive() {
				configs.Env[i] = client.EnvVar{
					Key: env.Key,
					ValueFrom: &client.EnvVarValueFrom{
						SecretKeyRef: &client.SecretKeyRef{
							Name: secretReference,
							Key:  env.Key,
						},
					},
				}
			} else {
				configs.Env[i] = client.EnvVar{Key: env.Key, Value: env.GetValue()}
			}
		}
	}

	if len(specConfigs.Files) > 0 {
		configs.Files = make([]client.FileVar, len(specConfigs.Files))
		for i, f := range specConfigs.Files {
			if f.GetIsSensitive() {
				configs.Files[i] = client.FileVar{
					Key:       f.Key,
					MountPath: f.MountPath,
					ValueFrom: &client.EnvVarValueFrom{
						SecretKeyRef: &client.SecretKeyRef{
							Name: secretReference,
							Key:  f.Key,
						},
					},
				}
			} else {
				configs.Files[i] = client.FileVar{Key: f.Key, MountPath: f.MountPath, Value: f.GetValue()}
			}
		}
	}

	return configs
}

// mapRepository converts spec.RepositoryConfig to client.RepositoryConfig
func mapRepository(specRepo *spec.RepositoryConfig) *client.RepositoryConfig {
	if specRepo == nil {
		return nil
	}
	repo := &client.RepositoryConfig{
		URL:     specRepo.Url,
		Branch:  specRepo.Branch,
		AppPath: specRepo.AppPath,
	}
	if specRepo.SecretRef.Get() != nil {
		repo.SecretRef = *specRepo.SecretRef.Get()
	}
	return repo
}

// mapInputInterface converts spec.InputInterface to client.InputInterfaceConfig
func mapInputInterface(specInterface *spec.InputInterface) *client.InputInterfaceConfig {
	if specInterface == nil {
		return nil
	}

	config := &client.InputInterfaceConfig{
		Type: specInterface.Type,
	}

	if specInterface.Port != nil {
		config.Port = *specInterface.Port
	}
	if specInterface.BasePath != nil {
		config.BasePath = *specInterface.BasePath
	}
	if specInterface.Schema != nil {
		config.SchemaPath = utils.StrPointerAsStr(specInterface.Schema.Path, "")
		config.SchemaContent = utils.StrPointerAsStr(specInterface.Schema.Content, "")
	}

	return config
}

// mapHealthChecks converts the request's health checks for the client, which saves them in
// the build parameters. Nil stays nil, meaning "not sent".
func mapHealthChecks(specHealthChecks *spec.HealthChecks) *client.HealthChecksConfig {
	if specHealthChecks == nil {
		return nil
	}
	return &client.HealthChecksConfig{
		Startup:   mapHealthCheck(specHealthChecks.Startup),
		Readiness: mapHealthCheck(specHealthChecks.Readiness),
		Liveness:  mapHealthCheck(specHealthChecks.Liveness),
	}
}

// mapImageScan converts the request's image scan setting for the client, which saves it in
// the build parameters. Nil stays nil, keeping the saved setting.
func mapImageScan(specImageScan *spec.ImageScan) *client.ImageScanConfig {
	if specImageScan == nil {
		return nil
	}
	return &client.ImageScanConfig{
		FailBuild: specImageScan.FailBuild,
		Severity:  specImageScan.Severity,
	}
}

func mapHealthCheck(specHealthCheck *spec.HealthCheck) *client.HealthCheckConfig {
	if specHealthCheck == nil {
		return nil
	}
	return &client.HealthCheckConfig{
		Enabled:             specHealthCheck.Enabled,
		Type:                specHealthCheck.Type,
		Path:                specHealthCheck.Path,
		Port:                specHealthCheck.Port,
		InitialDelaySeconds: specHealthCheck.InitialDelaySeconds,
		PeriodSeconds:       specHealthCheck.PeriodSeconds,
		TimeoutSeconds:      specHealthCheck.TimeoutSeconds,
		FailureThreshold:    specHealthCheck.FailureThreshold,
	}
}

// resolveResilienceTimeoutSeconds resolves the effective resilience timeout from
// (in precedence order) an explicit request value, the persisted config, and the
// default. An explicitly requested value outside [MinResilienceTimeoutSeconds,
// MaxResilienceTimeoutSeconds] is rejected rather than silently discarded — unlike
// an omitted (nil) request, which falls through to the existing/default value.
func resolveResilienceTimeoutSeconds(existingConfig *models.AgentConfig, requested *int32, withDefaults bool) (int32, error) {
	resolved := int32(0)
	if withDefaults {
		resolved = client.DefaultResilienceTimeoutSeconds
	}
	if existingConfig != nil && existingConfig.ResilienceTimeoutSeconds != nil {
		resolved = *existingConfig.ResilienceTimeoutSeconds
	}
	if requested != nil {
		if *requested < client.MinResilienceTimeoutSeconds || *requested > client.MaxResilienceTimeoutSeconds {
			return 0, fmt.Errorf("%w: resilienceTimeoutSeconds must be between %d and %d seconds, got %d",
				utils.ErrInvalidInput, client.MinResilienceTimeoutSeconds, client.MaxResilienceTimeoutSeconds, *requested)
		}
		resolved = *requested
	}
	return resolved, nil
}

// buildCreateTraitRequests collects all traits needed during agent creation into a single
// list so they can be attached in one GET-UPDATE cycle, avoiding resource version conflicts.
// An API agent gets no route trait: it is served only through its environment's ingress gateway.
//
// It also returns the agent API key env var for the first environment. The key is
// delivered by SecretReference name through the agent's env vars, not by the
// env-injection trait: a trait can only take a remote store path, which the
// platform does not expose.
func (s *agentManagerService) buildCreateTraitRequests(ctx context.Context, ouID, projectName, envName string, req *spec.CreateAgentRequest) ([]client.TraitRequest, []client.EnvVar, error) {
	var traits []client.TraitRequest
	var apiKeyEnvVars []client.EnvVar

	// Determine instrumentation settings
	autoInstrumentation := req.Configurations == nil || req.Configurations.EnableAutoInstrumentation == nil || *req.Configurations.EnableAutoInstrumentation
	isAPIAgent := req.AgentType != nil && req.AgentType.Type == string(utils.AgentTypeAPI)

	isPythonBuildpack := req.Build != nil && req.Build.BuildpackBuild != nil && req.Build.BuildpackBuild.Buildpack.Language == string(utils.LanguagePython)
	isBallerinaBuildpack := req.Build != nil && req.Build.BuildpackBuild != nil && req.Build.BuildpackBuild.Buildpack.Language == string(utils.LanguageBallerina)
	isDocker := req.Build != nil && req.Build.DockerBuild != nil

	// Attach instrumentation traits at creation.
	// env-injection is always attached for all API agents — it is the sole injector of
	// AMP_OTEL_ENDPOINT, and of the agent API key under a language-specific name such as
	// Ballerina's (includeWhen on patches is not supported).
	// python-otel-instrumentation-trait is only attached for Python buildpack agents with
	// auto-instrumentation enabled; it handles the init container, SDK volume, and PYTHONPATH.
	if isAPIAgent && isPythonBuildpack {
		apiKeyEnvVar, err := s.provisionAgentAPIKeyEnvVar(ctx, ouID, projectName, req.Name, envName)
		if err != nil {
			return nil, nil, err
		}
		apiKeyEnvVars = append(apiKeyEnvVars, apiKeyEnvVar)

		// Always attach OTEL trait; patches are gated by instrumentationEnabled via 'where' on target,
		// enabling per-environment control through traitEnvironmentConfigs.
		otelOpts := []client.TraitOption{
			client.WithInstrumentationEnabled(autoInstrumentation),
		}
		lv := req.Build.BuildpackBuild.Buildpack.GetLanguageVersion()
		otelOpts = append(otelOpts, client.WithLanguageVersion(lv))
		if req.Configurations != nil {
			if v := req.Configurations.InstrumentationVersion.Get(); v != nil {
				otelOpts = append(otelOpts, client.WithInstrumentationVersion(v))
			}
		}
		traits = append(traits, client.TraitRequest{
			TraitKind: client.TraitKindTrait,
			TraitType: client.TraitOTELInstrumentation,
			Opts:      otelOpts,
		})

		traits = append(traits, client.TraitRequest{
			TraitKind: client.TraitKindTrait,
			TraitType: client.TraitEnvInjection,
			Opts:      []client.TraitOption{},
		})
	} else if isAPIAgent && isBallerinaBuildpack {
		apiKeyEnvVar, err := s.provisionAgentAPIKeyEnvVar(ctx, ouID, projectName, req.Name, envName)
		if err != nil {
			return nil, nil, err
		}
		apiKeyEnvVars = append(apiKeyEnvVars, apiKeyEnvVar)
		// Gate env injection on the same autoInstrumentation flag as the Ballerina
		// OTEL trait, so when instrumentation is disabled the OTEL endpoint and API
		// key env vars are not injected either. Patches are gated by the 'where'
		// clause and per-environment overridable via traitEnvironmentConfigs.
		traits = append(traits, client.TraitRequest{
			TraitKind: client.TraitKindTrait,
			TraitType: client.TraitEnvInjection,
			Opts: []client.TraitOption{
				client.WithOtelEndpointEnvName(client.BalConfigVarOTELEndpoint),
				client.WithApiKeyEnvName(client.BalConfigVarAgentAPIKey),
				client.WithEnvInjectionEnabled(autoInstrumentation),
			},
		})
		traits = append(traits, client.TraitRequest{
			TraitKind: client.TraitKindTrait,
			TraitType: client.TraitBallerinaOTELInstrumentation,
			Opts: []client.TraitOption{
				client.WithInstrumentationEnabled(autoInstrumentation),
			},
		})
	} else if isAPIAgent && isDocker {
		// Docker: attach only env-injection trait (no init container needed)
		apiKeyEnvVar, err := s.provisionAgentAPIKeyEnvVar(ctx, ouID, projectName, req.Name, envName)
		if err != nil {
			return nil, nil, err
		}
		apiKeyEnvVars = append(apiKeyEnvVars, apiKeyEnvVar)
		traits = append(traits, client.TraitRequest{
			TraitKind: client.TraitKindTrait,
			TraitType: client.TraitEnvInjection,
			Opts:      []client.TraitOption{},
		})
	}

	return traits, apiKeyEnvVars, nil
}

// requireImageOwnedByAgent rejects a deploy whose image this agent has no claim
// to. Without it, a caller with deploy rights in their own org could run another
// tenant's image (secrets, prompts and code baked in) or any image the cluster's
// pull credentials reach, bypassing the build pipeline.
//
// An image is the agent's when any one of these holds:
//   - a published version of the agent's kind carries it. A kind-sourced agent
//     never builds; its image was built by the kind's source agent, and a deploy
//     may move it to another version of the same kind;
//   - one of the agent's own builds produced it;
//   - it is already deployed for the agent in some environment, so a redeploy
//     still works after the build that produced it has been cleaned up.
//
// Matching is exact: a looser comparison (tag vs digest, prefixes) is the hole
// this closes. Lookup failures reject rather than allow — a check that passes
// whenever OpenChoreo is unreachable is not a check.
func (s *agentManagerService) requireImageOwnedByAgent(ctx context.Context, ouID, projectName, pipelineName, agentName, kindName, imageID string) error {
	// Request validation already rejects an empty imageId; this keeps a build or
	// deployment record with no image from ever matching one.
	if imageID == "" {
		return utils.NewInvalidInputError("imageId is required", "imageId is empty")
	}

	// Read the kind directly, so a lookup failure is not mistaken for "no match" —
	// that would reject a valid kind image as the caller's fault. A kind that no
	// longer exists has no versions to match.
	//
	// Any one source is enough to prove ownership, so a failed lookup is held
	// rather than returned: the remaining sources may still prove it. Only when
	// none does is a held failure reported, as a failure to verify rather than an
	// unowned image.
	var lookupErr error
	if kindName != "" {
		kind, err := s.agentKindService.GetKind(ctx, ouID, kindName)
		if err != nil && !errors.Is(err, utils.ErrAgentKindNotFound) {
			s.logger.Error("Failed to read agent kind while checking deploy image ownership",
				"agentName", agentName, "kindName", kindName, "ouID", ouID, "error", err)
			lookupErr = errors.Join(lookupErr, err)
		}
		if err == nil && kind != nil {
			for _, v := range kind.Versions {
				if v.ImageId == imageID {
					return nil
				}
			}
		}
	}

	builds, err := s.ocClient.ListBuilds(ctx, ouID, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to list builds while checking deploy image ownership",
			"agentName", agentName, "ouID", ouID, "projectName", projectName, "error", err)
		lookupErr = errors.Join(lookupErr, err)
	}
	for _, b := range builds {
		if b != nil && b.ImageId == imageID {
			return nil
		}
	}

	deployments, err := s.ocClient.GetDeployments(ctx, ouID, pipelineName, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to read deployments while checking deploy image ownership",
			"agentName", agentName, "ouID", ouID, "projectName", projectName, "error", err)
		lookupErr = errors.Join(lookupErr, err)
	}
	for _, d := range deployments {
		if d != nil && d.ImageId == imageID {
			return nil
		}
	}

	if lookupErr != nil {
		return fmt.Errorf("failed to verify image for agent %s: %w", agentName, lookupErr)
	}

	s.logger.Warn("Rejected deploy of an image not owned by the agent",
		"agentName", agentName, "ouID", ouID, "projectName", projectName, "imageId", imageID)
	// The deploy's own audit record is only opened after this check, so without
	// this event a rejected image would reach the trail as a bare failed
	// agent:deploy with no image on it — and repeated attempts at other tenants'
	// images are exactly what someone reviewing the trail needs to see.
	// RecordAncillary keeps the request's envelope, as the tier denial does.
	audit.RecordAncillary(
		ctx, audit.ActionAuthzDeny,
		audit.Org(ouID),
		audit.Project(projectName),
		audit.ResourceNamed(audit.ResourceAgent, "", agentName),
		audit.OutcomeOpt(audit.OutcomeDeny),
		audit.Detail("reason", "image-not-owned-by-agent"),
		audit.Detail("imageId", imageID),
	)

	// A kind-sourced agent never builds, so pointing its caller at builds would
	// send them looking for something that does not exist.
	hint := "Deploy an image from one of the agent's builds."
	if kindName != "" {
		hint = fmt.Sprintf("Deploy a published version of agent kind %q, or an image from one of the agent's builds.", kindName)
	}
	return utils.NewInvalidInputError(
		"The image does not belong to this agent. "+hint,
		fmt.Sprintf("imageId %q is not a build, kind version or current deployment of agent %q", imageID, agentName))
}

// healthChecksForDeploy returns the health checks to write onto the environment when deploying
// the image: those of the build that produced it (nil means the defaults).
//
// If the build can't be looked up (e.g. OpenChoreo's build list is unavailable), a redeploy of
// the image the environment already runs must still work, as the ownership check allows, and the
// environment's current health checks are that image's: keepCurrent is true and they are left as
// they are. Any other image would run with another build's checks, so an error is returned and
// the deploy fails before anything is written.
func (s *agentManagerService) healthChecksForDeploy(ctx context.Context, ouID, projectName, pipelineName, agentName, kindName, environment, imageID string) (healthChecks *models.HealthChecks, keepCurrent bool, err error) {
	healthChecks, lookupErr := s.healthChecksOfImageBuild(ctx, ouID, projectName, agentName, kindName, imageID)
	if lookupErr == nil {
		return healthChecks, false, nil
	}
	if !s.environmentRunsImage(ctx, ouID, projectName, pipelineName, agentName, environment, imageID) {
		return nil, false, fmt.Errorf("failed to read the health checks of image %s: %w", imageID, lookupErr)
	}
	s.logger.Warn("Could not find the deployed build's health checks; the environment keeps its current ones, as it already runs this image",
		"agentName", agentName, "imageId", imageID, "error", lookupErr)
	return nil, true, nil
}

// environmentRunsImage reports whether the environment's current deployment of the agent runs
// the image. A failed read counts as no: the caller only uses a yes to let a deploy through.
func (s *agentManagerService) environmentRunsImage(ctx context.Context, ouID, projectName, pipelineName, agentName, environment, imageID string) bool {
	deployments, err := s.ocClient.GetDeployments(ctx, ouID, pipelineName, projectName, agentName)
	if err != nil {
		s.logger.Warn("Could not read the agent's deployments to compare images",
			"agentName", agentName, "environment", environment, "error", err)
		return false
	}
	for _, deployment := range deployments {
		if deployment != nil && deployment.Environment == environment && deployment.ImageId == imageID {
			return true
		}
	}
	return false
}

// healthChecksOfImageBuild returns the health checks recorded by the build that produced the
// image being deployed, so an environment runs each build with that build's own checks.
// A deploy names only the image, so the build is found from it:
//
//  1. one of the agent's own builds produced the image: that build's checks;
//  2. the agent was created from a catalog version with this image: the checks of the
//     build the version was published from;
//  3. no build is found (e.g. its record was deleted): nil, so the environment uses the
//     default checks rather than keeping another build's.
//
// Nil also means the build itself recorded no health checks. A lookup failure is returned
// rather than treated as "no build", which would quietly switch the environment to the
// defaults; the caller decides what a failed lookup means.
func (s *agentManagerService) healthChecksOfImageBuild(ctx context.Context, ouID, projectName, agentName, kindName, imageID string) (*models.HealthChecks, error) {
	build, err := imageBuilds{ocClient: s.ocClient, kinds: s.agentKindService}.
		find(ctx, ouID, projectName, agentName, kindName, imageID)
	if err != nil {
		return nil, fmt.Errorf("failed to find the deployed image's health checks: %w", err)
	}
	if build != nil {
		return build.HealthChecks, nil
	}

	s.logger.Warn("No build found for the deployed image; the environment uses the default health checks",
		"agentName", agentName, "ouID", ouID, "projectName", projectName, "imageId", imageID)
	return nil, nil //nolint:nilnil // documented contract: nil means the default health checks
}

// kindAgentFirstBindingComponentTypeConfigs returns the component-type configs for the first
// binding of an agent created from a kind version: the health checks of the build the version
// was published from, as deploy writes them, or an explicit nil (the defaults) when that build
// has none. If the build can't be looked up the agent is still created, with the default health
// checks; a later deploy of the version writes the right ones. Nil for an agent that is not an
// API agent (firstEnv is nil), which writes no component-type configs, as before.
//
// When there are health checks, the map also carries the first environment's runtimeClassName:
// a non-nil map is authoritative for it, so without it a binding that already exists (an agent
// recreated under the same name, or adopted on a 409) in a gVisor environment would lose it.
func (s *agentManagerService) kindAgentFirstBindingComponentTypeConfigs(ctx context.Context, ouID, projectName, agentName, kindName, imageID string, firstEnv *models.EnvironmentResponse) map[string]interface{} {
	// Only API agents get component-type configs, as on deploy; firstEnv is only read for them.
	if firstEnv == nil {
		return nil
	}
	configs := buildComponentTypeEnvConfigs(firstEnv)
	healthChecks, err := s.healthChecksOfImageBuild(ctx, ouID, projectName, agentName, kindName, imageID)
	if err != nil {
		s.logger.Warn("Could not find the kind version build's health checks; the agent starts with the default ones",
			"agentName", agentName, "imageId", imageID, "error", err)
	}
	// An explicit (untyped) nil removes any health checks a binding of the same name already
	// holds, so the agent starts with the defaults; a typed nil pointer would not match that rule.
	if err != nil || healthChecks == nil {
		configs["healthChecks"] = nil
		return configs
	}
	configs["healthChecks"] = healthChecks
	return configs
}

// kindVersionBuild reads the build that produced a kind version's image. Returns nil when the version names no
// build or its build is gone, so the caller falls back to the source agent; any other failure is returned, since a
// guess would build the agent's routes from the wrong interface.
func (s *agentManagerService) kindVersionBuild(ctx context.Context, ouID string, kindVersion *models.AgentKindVersion) (*models.BuildDetailsResponse, error) {
	if kindVersion == nil || kindVersion.Kind == nil || kindVersion.BuildName == "" {
		return nil, nil //nolint:nilnil // documented contract: nil means no build, so the source agent stands in
	}
	// A version's build may come from an agent other than the kind's own (see
	// AddVersion), and the version records only the build name.
	build, err := s.ocClient.GetBuildByName(ctx, ouID, kindVersion.BuildName)
	if errors.Is(err, utils.ErrNotFound) {
		s.logger.Warn("A kind version's build is gone; the source agent's input interface stands in",
			"kindName", kindVersion.Kind.Name, "kindVersion", kindVersion.Version, "buildName", kindVersion.BuildName)
		return nil, nil //nolint:nilnil // documented contract: nil means no build, so the source agent stands in
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read build %q of kind version %q: %w", kindVersion.BuildName, kindVersion.Version, err)
	}
	return build, nil
}

// kindAgentInputInterface is the input interface an agent created from a kind version gets: the one recorded on the
// build that produced the version's image or, when that build is gone, the source agent's. An A2A agent's base path
// is the build's a2aBasePath, never its endpoint basePath, which is "/" for every A2A agent.
func kindAgentInputInterface(subType string, build *models.BuildDetailsResponse, source *models.AgentResponse) *spec.InputInterface {
	var iface *models.InputInterface
	var a2aBasePath string
	switch {
	case build != nil && build.InputInterface != nil:
		iface, a2aBasePath = build.InputInterface, build.A2ABasePath
	case source != nil && source.InputInterface != nil:
		iface, a2aBasePath = source.InputInterface, source.A2ABasePath
	default:
		return nil
	}
	port := iface.Port
	basePath := iface.BasePath
	if utils.IsA2AAgentSubType(subType) {
		basePath = a2aBasePath
	}
	result := &spec.InputInterface{Type: iface.Type, Port: &port, BasePath: &basePath}
	if iface.Schema != nil && iface.Schema.Path != "" {
		schemaPath := iface.Schema.Path
		result.Schema = &spec.InputInterfaceSchema{Path: &schemaPath}
	}
	return result
}

// kindAgentLegacyA2AEndpointPath is the endpoint path a kind agent keeps from a build that predates the A2A base path:
// that build recorded no a2aBasePath and served at its endpoint's path, so the agent must too. When the build is gone
// (a version can be published from another agent's build, which can be deleted on its own), the source agent's legacy
// endpoint path stands in. Empty for any other agent.
func kindAgentLegacyA2AEndpointPath(subType string, build *models.BuildDetailsResponse, source *models.AgentResponse) string {
	if !utils.IsA2AAgentSubType(subType) {
		return ""
	}
	if build == nil || build.InputInterface == nil {
		if source == nil {
			return ""
		}
		return source.A2ALegacyEndpointPath
	}
	if build.A2ABasePath != "" || build.InputInterface.BasePath == "/" {
		return ""
	}
	return build.InputInterface.BasePath
}

// ErrInstrumentationVersionNotPinned indicates an agent has no pinned AMP
// instrumentation version: no row in agent_configs yet, no project pipeline,
// or the column is NULL. Callers should treat it as "fall back to the platform
// default" rather than a real error. It is intentionally distinct from real
// errors (DB read failures, deployment pipeline lookup failures) so a transient
// failure can't silently swap a customer's pinned version for the default.
var ErrInstrumentationVersionNotPinned = errors.New("agent has no pinned instrumentation version")

// lookupAgentAutoInstrumentation returns the agent's persisted
// EnableAutoInstrumentation setting from agent_configs. Defaults to
// true when there is no row yet (matching the configurations default).
// Errors only on genuine DB failures; missing config is not an error.
func (s *agentManagerService) lookupAgentAutoInstrumentation(ctx context.Context, ouID, projectName, agentName string) (bool, error) {
	pipeline, err := s.ocClient.GetProjectDeploymentPipeline(ctx, ouID, projectName)
	if err != nil {
		return true, fmt.Errorf("failed to get deployment pipeline: %w", err)
	}
	if len(pipeline.PromotionPaths) == 0 {
		return true, nil
	}
	lowestEnv := findLowestEnvironment(pipeline.PromotionPaths)
	if lowestEnv == "" {
		return true, nil
	}
	cfg, err := s.agentConfigRepo.Get(ctx, ouID, projectName, agentName, lowestEnv)
	if errors.Is(err, repositories.ErrAgentConfigNotFound) {
		return true, nil
	}
	if err != nil {
		return true, fmt.Errorf("failed to read agent config: %w", err)
	}
	if cfg == nil {
		return true, nil
	}
	return cfg.EnableAutoInstrumentation, nil
}

// lookupAgentInstrumentationVersion returns the agent's pinned AMP instrumentation
// version (from agent_configs.instrumentation_version). It returns
// ErrInstrumentationVersionNotPinned when there's genuinely no pin to honour,
// and a wrapped real error for transient failures.
func (s *agentManagerService) lookupAgentInstrumentationVersion(ctx context.Context, ouID, projectName, agentName string) (*string, error) {
	pipeline, err := s.ocClient.GetProjectDeploymentPipeline(ctx, ouID, projectName)
	if err != nil {
		return nil, fmt.Errorf("failed to get deployment pipeline: %w", err)
	}
	if len(pipeline.PromotionPaths) == 0 {
		return nil, ErrInstrumentationVersionNotPinned
	}
	lowestEnv := findLowestEnvironment(pipeline.PromotionPaths)
	if lowestEnv == "" {
		return nil, ErrInstrumentationVersionNotPinned
	}
	cfg, err := s.agentConfigRepo.Get(ctx, ouID, projectName, agentName, lowestEnv)
	if errors.Is(err, repositories.ErrAgentConfigNotFound) {
		return nil, ErrInstrumentationVersionNotPinned
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read agent config: %w", err)
	}
	if cfg == nil || cfg.InstrumentationVersion == nil {
		return nil, ErrInstrumentationVersionNotPinned
	}
	return cfg.InstrumentationVersion, nil
}

// validateInstrumentationVersion checks the AMP instrumentation version against
// the deployment's effective catalog. Unsupported values return ErrInvalidInput.
func (s *agentManagerService) validateInstrumentationVersion(version string) error {
	cat := instrumentation.GetCatalog()
	if cat.Has(version) {
		return nil
	}
	supported := make([]string, 0, len(cat.All()))
	for _, v := range cat.All() {
		supported = append(supported, v.Version)
	}
	return fmt.Errorf("%w: instrumentationVersion %q is not supported by this deployment; supported: %v", utils.ErrInvalidInput, version, supported)
}

// buildpackPythonVersion returns the buildpack-configured Python version
// normalised to bare-minor ("3.11"), matching the shape stored in the
// instrumentation catalog. Returns "" when the build is not a python
// buildpack build, when LanguageVersion is unset, or when the value
// normalises to empty.
//
// Normalisation:
//   - Language comparison is exact (matches the case-sensitive ==
//     comparison used elsewhere in this file, e.g. isPythonBuildpack at
//     line ~320, so a request with "Python" doesn't take a different
//     branch here than in the trait-attach logic).
//   - LanguageVersion is trimmed, then truncated to the first two
//     dot-separated components so "3.11", "3.11.4", and "3.11.x" all
//     collapse to "3.11" (the form the catalog uses).
func buildpackPythonVersion(b *spec.Build) string {
	if b == nil || b.BuildpackBuild == nil {
		return ""
	}
	bp := b.BuildpackBuild.Buildpack
	if bp.Language != string(utils.LanguagePython) {
		return ""
	}
	if bp.LanguageVersion == nil {
		return ""
	}
	// Single source of the major.minor normalisation rule.
	return normalizePythonMinor(*bp.LanguageVersion)
}

// validateEffectivePythonInstrumentationPair resolves the instrumentation
// version that will actually apply to the agent (the request's explicit
// pin if non-nil, otherwise the platform default from the catalog) and
// pair-checks it against pythonVersion. An empty pythonVersion means the
// agent isn't a python-buildpack build and the check is a no-op.
func (s *agentManagerService) validateEffectivePythonInstrumentationPair(pythonVersion string, requestedVersion *string) error {
	if pythonVersion == "" {
		return nil
	}
	effective := instrumentation.GetCatalog().Default()
	if requestedVersion != nil {
		effective = *requestedVersion
	}
	return s.validatePythonInstrumentationPair(pythonVersion, effective)
}

// validatePythonInstrumentationPair rejects an agent whose instrumentation
// version doesn't cover the chosen Python version. Both values are assumed
// to have passed their individual validations already; this exists because
// each catalog entry's pythonVersions field constrains which Python a
// version supports (the image tag is python-ABI-locked).
func (s *agentManagerService) validatePythonInstrumentationPair(pythonVersion, instrumentationVersion string) error {
	entry, ok := instrumentation.GetCatalog().Get(instrumentationVersion)
	if !ok {
		// Should have been caught by validateInstrumentationVersion;
		// defensive only.
		return fmt.Errorf("%w: instrumentationVersion %q not in catalog", utils.ErrInvalidInput, instrumentationVersion)
	}
	for _, p := range entry.PythonVersions {
		if p == pythonVersion {
			return nil
		}
	}
	return fmt.Errorf("%w: instrumentation %q does not support python %q (supports: %v)",
		utils.ErrInvalidInput, instrumentationVersion, pythonVersion, entry.PythonVersions)
}

// normalizePythonMinor collapses a Python runtime version to its bare
// major.minor form ("3.11.4" -> "3.11"), matching the shape stored in the
// instrumentation catalog. Returns "" when the value has fewer than two
// dot-separated components.
func normalizePythonMinor(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parts := strings.SplitN(raw, ".", 3)
	if len(parts) < 2 {
		return ""
	}
	major, minor := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	if major == "" || minor == "" {
		return ""
	}
	return major + "." + minor
}

// resolveInstrumentationImageOverride resolves the per-environment
// instrumentationImage override for a Python buildpack agent. Precedence for the
// effective version is: request override -> existing pin. When a version is
// requested it is validated against the deployment catalog and the agent's Python
// version; the existing pin is trusted (it validated at creation) so a redeploy
// never fails on a catalog that has since changed.
//
// It returns the version to persist (nil when nothing is pinned) and the image to
// write into the OTEL trait's per-environment config ("" when no version is
// pinned, meaning the Component's create-time default stands). For non-Python
// agents it is a no-op that echoes the existing pin.
func (s *agentManagerService) resolveInstrumentationImageOverride(isPythonBuildpack bool, languageVersion string, requested, existing *string) (*string, string, error) {
	if !isPythonBuildpack {
		return existing, "", nil
	}
	pyMinor := normalizePythonMinor(languageVersion)
	version := existing
	if requested != nil {
		if err := s.validateInstrumentationVersion(*requested); err != nil {
			return nil, "", err
		}
		if err := s.validateEffectivePythonInstrumentationPair(pyMinor, requested); err != nil {
			return nil, "", err
		}
		version = requested
	}
	if version == nil || *version == "" {
		return version, "", nil
	}
	// For an existing (not freshly-requested) pin, guard against a Python
	// version that changed since the pin was set — build-parameters only
	// re-validates the lowest environment's pin, so a non-lowest env's pin can
	// silently become Python-incompatible. Building the image from an
	// incompatible pair (or an unparseable Python version) would yield an
	// init-container tag that doesn't exist (ImagePullBackOff). Keep the
	// persisted pin but skip the per-env image override so the deployment falls
	// back to the Component's image instead of a broken tag. A freshly-requested
	// version is already strictly validated above.
	if requested == nil {
		if pyMinor == "" {
			s.logger.Warn("Cannot determine Python version for instrumentation image; keeping component default",
				"languageVersion", languageVersion, "instrumentationVersion", *version)
			return version, "", nil
		}
		if err := s.validatePythonInstrumentationPair(pyMinor, *version); err != nil {
			s.logger.Warn("Pinned instrumentation version is not compatible with the current Python version; keeping component default",
				"languageVersion", languageVersion, "instrumentationVersion", *version, "error", err)
			return version, "", nil
		}
	}
	image, err := client.BuildInstrumentationImage(languageVersion, *version)
	if err != nil {
		if requested != nil {
			return nil, "", fmt.Errorf("%w: %s", utils.ErrInvalidInput, err.Error())
		}
		// Defensive: the compatibility guard above should already have caught
		// this; keep the Component default rather than failing a valid redeploy.
		s.logger.Warn("Failed to build instrumentation image from existing pin; keeping component default",
			"languageVersion", languageVersion, "instrumentationVersion", *version, "error", err)
		return version, "", nil
	}
	return version, image, nil
}

// persistInstrumentationConfig saves the instrumentation config to the database.
// instrumentationVersion is nil when the caller did not pin a specific version —
// the column stays NULL and the resolver falls back to the platform default.
func (s *agentManagerService) persistInstrumentationConfig(ctx context.Context, ouID, projectName, agentName string, enableAutoInstrumentation bool, instrumentationVersion *string) {
	// Get the first/lowest environment
	pipeline, err := s.ocClient.GetProjectDeploymentPipeline(ctx, ouID, projectName)
	if err != nil {
		s.logger.Warn("Failed to get deployment pipeline for config persistence", "agentName", agentName, "error", err)
		return
	}

	lowestEnv := findLowestEnvironment(pipeline.PromotionPaths)
	if lowestEnv == "" {
		s.logger.Warn("No environment found for config persistence", "agentName", agentName)
		return
	}

	targetEnv, err := s.ocClient.GetEnvironment(ctx, ouID, lowestEnv)
	if err != nil {
		s.logger.Warn("Failed to get environment details for config persistence", "agentName", agentName, "environment", lowestEnv, "error", err)
		return
	}

	defaultCORS := config.GetAgentWorkloadConfig().CORS
	agentConfig := &models.AgentConfig{
		OUID:                      ouID,
		ProjectName:               projectName,
		AgentName:                 agentName,
		EnvironmentName:           targetEnv.Name,
		EnableAutoInstrumentation: enableAutoInstrumentation,
		InstrumentationVersion:    instrumentationVersion,
		EnableApiKeySecurity:      true,
		CORSEnabled:               true,
		CORSAllowOrigins:          strings.Split(defaultCORS.AllowOrigin, ","),
		CORSAllowMethods:          strings.Split(defaultCORS.AllowMethods, ","),
		CORSAllowHeaders:          strings.Split(defaultCORS.AllowHeaders, ","),
		CORSAllowCredentials:      defaultCORS.AllowCredentials,
		// OAuth off by default; header columns are NOT NULL so set the defaults
		// explicitly (the Select("*") Upsert would otherwise write empty strings).
		EnableOAuthSecurity:   false,
		OAuthHeaderName:       models.DefaultOAuthHeaderName,
		OAuthAuthHeaderPrefix: models.DefaultOAuthAuthHeaderPrefix,
	}

	if err := s.agentConfigRepo.Upsert(ctx, agentConfig); err != nil {
		s.logger.Warn("Failed to persist instrumentation config to database", "agentName", agentName, "error", err)
	} else {
		s.logger.Debug("Persisted instrumentation config to database", "agentName", agentName, "environment", lowestEnv, "enableAutoInstrumentation", enableAutoInstrumentation, "instrumentationVersion", instrumentationVersion)
	}
}

// generateAgentAPIKey generates an agent API key (JWT token) for the agent
// This is a common utility used by both buildpack and docker agent instrumentation
func (s *agentManagerService) generateAgentAPIKey(ctx context.Context, ouID, projectName, agentName, envName string) (string, error) {
	// Extract OrgId from the caller's JWT claims
	callerClaims := jwtassertion.GetTokenClaims(ctx)
	if callerClaims == nil || callerClaims.OuId == "" {
		s.logger.Error("GenerateToken: missing organization identity in caller token")
		return "", utils.ErrForbidden
	}
	// Generate agent API key using the token manager service. Leaving ExpiresIn empty
	// routes through the configured default (JWT_SIGNING_DEFAULT_EXPIRY) rather than a
	// hardcoded value, so the deploy/create/promote expiry stays in sync with config.
	tokenReq := GenerateTokenRequest{
		OrgName:     ouID,
		ProjectName: projectName,
		AgentName:   agentName,
		Environment: envName,
		OrgId:       callerClaims.OuId,
	}
	tokenResp, err := s.tokenManagerService.GenerateToken(ctx, tokenReq)
	if err != nil {
		s.logger.Error("Failed to generate agent API key", "agentName", agentName, "error", err)
		return "", fmt.Errorf("failed to generate agent API key: %w", err)
	}

	s.logger.Debug("Generated agent API key", "agentName", agentName)
	return tokenResp.Token, nil
}

// agentAPIKeySecretLocation returns the KV store location for an agent's API key in a
// given environment. The key is scoped per environment so each environment materializes
// its own ExternalSecret via the env-injection trait.
func agentAPIKeySecretLocation(ouID, projectName, agentName, envName string) secretmanagersvc.SecretLocation {
	return secretmanagersvc.SecretLocation{
		OrgName:         ouID,
		ProjectName:     projectName,
		EnvironmentName: envName,
		AgentName:       agentName,
		EntityName:      agentName + "-agent-api-key",
	}
}

// storeAgentAPIKey stores the agent API key (JWT) in the secret store and returns the name
// of the SecretReference that holds it. The raw key never reaches the control plane, and
// neither does its remote store path: the agent receives the key through
// agentAPIKeyEnvVar, which references the SecretReference by name and leaves resolving it
// to OpenChoreo.
func (s *agentManagerService) storeAgentAPIKey(ctx context.Context, ouID, projectName, agentName, envName, apiKey string) (string, error) {
	if s.secretMgmtClient == nil {
		return "", fmt.Errorf("secret management is not initialized; cannot store agent API key")
	}
	location := agentAPIKeySecretLocation(ouID, projectName, agentName, envName)
	secretRefName, err := s.secretMgmtClient.CreateSecret(ctx, location, map[string]string{
		secretmanagersvc.SecretKeyAPIKey: apiKey,
	})
	if err != nil {
		return "", fmt.Errorf("failed to store agent API key in secret store: %w", err)
	}
	s.logger.Debug("Stored agent API key in secret store", "agentName", agentName, "environment", envName,
		"secretRefName", secretRefName)
	return secretRefName, nil
}

// provisionAgentAPIKeyEnvVar generates an agent API key for one environment, stores it, and
// returns the env var that delivers it to the agent.
func (s *agentManagerService) provisionAgentAPIKeyEnvVar(ctx context.Context, ouID, projectName, agentName, envName string) (client.EnvVar, error) {
	apiKey, err := s.generateAgentAPIKey(ctx, ouID, projectName, agentName, envName)
	if err != nil {
		return client.EnvVar{}, fmt.Errorf("failed to generate agent API key: %w", err)
	}
	secretRefName, err := s.storeAgentAPIKey(ctx, ouID, projectName, agentName, envName, apiKey)
	if err != nil {
		return client.EnvVar{}, fmt.Errorf("failed to store agent API key: %w", err)
	}
	return agentAPIKeyEnvVar(secretRefName), nil
}

// agentAPIKeyEnvVar is the AMP_AGENT_API_KEY env var, read from the SecretReference that
// storeAgentAPIKey returned. It is per environment and system-owned: deploys and
// configuration updates carry it forward (getSystemManagedEnvVars) and drop user-echoed
// copies (mergeAgentAPIKeyEnvVarKey). Agents that read the key under another name, such
// as Ballerina, get it copied there by the env-injection trait.
func agentAPIKeyEnvVar(secretRefName string) client.EnvVar {
	return client.EnvVar{
		Key: client.EnvVarAgentAPIKey,
		ValueFrom: &client.EnvVarValueFrom{
			SecretKeyRef: &client.SecretKeyRef{
				Name: secretRefName,
				Key:  secretmanagersvc.SecretKeyAPIKey,
			},
		},
	}
}

// isSystemAgentAPIKeyEnvVar reports whether an env var is the agent API key the platform
// issued (agentAPIKeyEnvVar), as opposed to a user's own variable of the same name, which
// reads its value under the variable's name.
func isSystemAgentAPIKeyEnvVar(key, secretKey string) bool {
	return key == client.EnvVarAgentAPIKey && secretKey == secretmanagersvc.SecretKeyAPIKey
}

// mergeAgentAPIKeyEnvVarKey marks the agent API key env var as system-managed in dst,
// allocating it first if nil, so callers that rewrite env vars from user input drop
// user-echoed copies of it. Only call it for agents that receive a system key.
func mergeAgentAPIKeyEnvVarKey(dst map[string]bool) map[string]bool {
	if dst == nil {
		dst = make(map[string]bool, 1)
	}
	dst[client.EnvVarAgentAPIKey] = true
	return dst
}

// setTraitAgentAPIKeySecretRef sets the env-injection trait's agentApiKeySecretRef (and property)
// for the environment these trait configs are written to, preserving any config already set for
// that trait instance. An empty secretRef stops the trait from delivering the key there, leaving
// it to the agent's AMP_AGENT_API_KEY env var. Without it, an agent created before the key moved
// to the env var would still get the path from the trait's parameters, which overrides the env var.
func setTraitAgentAPIKeySecretRef(traitEnvConfigs map[string]interface{}, agentName, secretRef, secretProperty string) {
	envInjKey := agentName + "-" + string(client.TraitEnvInjection)
	envInjCfg, _ := traitEnvConfigs[envInjKey].(map[string]interface{})
	if envInjCfg == nil {
		envInjCfg = map[string]interface{}{}
	}
	envInjCfg["agentApiKeySecretRef"] = secretRef
	if secretProperty != "" {
		envInjCfg["agentApiKeySecretProperty"] = secretProperty
	}
	traitEnvConfigs[envInjKey] = envInjCfg
}

// promoteAgentAPIKey issues the promotion target its own agent API key, appending its env var to
// envOverrides and telling the env-injection trait how to deliver it. releaseTrait is the source
// release's env-injection trait (GetReleaseAgentAPIKeyTrait); agents whose source release has none
// get no key, as at creation.
//
// A promotion binds the source environment's release, whose trait is frozen as it was when that
// release was cut. One cut before the trait could leave the key to the env var fetches the key
// from agentApiKeySecretRef whatever its value. PromoteAgent refuses to promote such a release
// unless the target has a path of its own, so here the trait config is left unset and the binding
// update carries that path forward. It now holds the key just issued.
func (s *agentManagerService) promoteAgentAPIKey(
	ctx context.Context, ouID, projectName, agentName, targetEnv string,
	releaseTrait client.ReleaseAgentAPIKeyTrait, envOverrides *[]client.EnvVar, traitEnvConfigs map[string]interface{},
) error {
	if !releaseTrait.Attached {
		return nil
	}
	apiKeyEnvVar, err := s.provisionAgentAPIKeyEnvVar(ctx, ouID, projectName, agentName, targetEnv)
	if err != nil {
		return fmt.Errorf("failed to issue agent API key for environment %q: %w", targetEnv, err)
	}
	*envOverrides = append(*envOverrides, apiKeyEnvVar)

	if releaseTrait.TakesEnvVarKey {
		setTraitAgentAPIKeySecretRef(traitEnvConfigs, agentName, "", "")
	}
	return nil
}

// TracingTokenRotationResult is the outcome of a tracing-token regeneration. The raw JWT is never
// returned — it reaches the agent only through the secret store.
type TracingTokenRotationResult struct {
	EnvironmentName string
	ExpiresAt       int64
	RotatedAt       int64
}

// RegenerateAgentTracingToken mints a fresh tracing API key and upserts it into the secret store
// under the agent's stable secret reference. It does NOT restart the workload: the running pod
// picks up the new key on the next rollout, which the caller triggers via the standard Apply
// (UpdateAgentConfigurations) path — the same ExternalSecret + restartedAt mechanism used for every
// other secret. The new key is stored where the old one was, so it also forces the environment's
// ExternalSecret to re-sync (forceAgentAPIKeySecretSync); otherwise that rollout could still read
// the old key. Rotating the key never invalidates previously issued ones; they remain valid until
// their own expiry.
func (s *agentManagerService) RegenerateAgentTracingToken(ctx context.Context, ouID, projectName, agentName, environmentName, expiresIn string) (*TracingTokenRotationResult, error) {
	s.logger.Info("Regenerating agent tracing token", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", environmentName)

	if environmentName == "" {
		return nil, fmt.Errorf("%w: environmentName is required", utils.ErrInvalidInput)
	}

	// Org identity comes from the caller's JWT claims, same as generateAgentAPIKey.
	callerClaims := jwtassertion.GetTokenClaims(ctx)
	if callerClaims == nil || callerClaims.OuId == "" {
		s.logger.Error("RegenerateAgentTracingToken: missing organization identity in caller token")
		return nil, utils.ErrForbidden
	}

	// Validate org/agent/env exist. GetComponent resolves the OpenChoreo namespace from the OU id,
	// so pass ouID (matching GenerateToken's GenerateTokenRequest{OrgName: ouID}), not org.Name.
	if _, err := s.ocClient.GetOrganization(ctx, ouID); err != nil {
		return nil, translateOrgError(err)
	}
	if _, err := s.ocClient.GetComponent(ctx, ouID, projectName, agentName); err != nil {
		return nil, translateAgentError(err)
	}
	if _, err := s.ocClient.GetEnvironment(ctx, ouID, environmentName); err != nil {
		return nil, translateEnvironmentError(err)
	}

	tokenResp, err := s.tokenManagerService.GenerateToken(ctx, GenerateTokenRequest{
		OrgName:     ouID,
		ProjectName: projectName,
		AgentName:   agentName,
		Environment: environmentName,
		ExpiresIn:   expiresIn, // empty → configured default
		OrgId:       callerClaims.OuId,
	})
	if err != nil {
		s.logger.Error("Failed to generate agent tracing token", "agentName", agentName, "environment", environmentName, "error", err)
		return nil, fmt.Errorf("failed to generate agent tracing token: %w", err)
	}

	if _, err := s.storeAgentAPIKey(ctx, ouID, projectName, agentName, environmentName, tokenResp.Token); err != nil {
		s.logger.Error("Failed to store rotated agent tracing token", "agentName", agentName, "environment", environmentName, "error", err)
		return nil, fmt.Errorf("failed to store agent tracing token: %w", err)
	}
	s.forceAgentAPIKeySecretSync(ctx, ouID, projectName, agentName, environmentName)

	return &TracingTokenRotationResult{
		EnvironmentName: environmentName,
		ExpiresAt:       tokenResp.ExpiresAt,
		RotatedAt:       time.Now().Unix(),
	}, nil
}

// tracingTokenForceSyncTimeout bounds how long a tracing-token regeneration waits for the
// environment's ExternalSecret to pick up the force-sync revision. The caller is waiting on the
// request, so it is much shorter than the identity service's background wait.
const tracingTokenForceSyncTimeout = 30 * time.Second

// tracingTokenForceSyncPollInterval is how often the regeneration checks the force-sync revision.
// It is shorter than the identity service's interval because the caller is waiting.
const tracingTokenForceSyncPollInterval = 1 * time.Second

// forceAgentAPIKeySecretSync makes the environment's secret-env ExternalSecret re-fetch the agent
// API key just stored at its existing location. Without it the ExternalSecret keeps the old value
// until its refresh interval passes, and a restart in the meantime starts the agent with the old
// key. It writes a fresh secretSyncRevision to the release binding and waits, bounded, until the
// live ExternalSecret carries it. The key is already stored, so this is best-effort: a failure or
// timeout is logged and the key reaches the agent at the next refresh instead.
//
// Only an environment whose binding carries the AMP_AGENT_API_KEY env var reads the key through
// that ExternalSecret. Agents created before the key moved to the env var get it from the
// env-injection trait's own ExternalSecret, which has no force-sync annotation, so waiting for
// one would only run out the timeout.
func (s *agentManagerService) forceAgentAPIKeySecretSync(ctx context.Context, ouID, projectName, agentName, envName string) {
	const fallback = "the agent picks up the new key after the ExternalSecret's refresh interval"

	syncCtx, cancel := context.WithTimeout(ctx, tracingTokenForceSyncTimeout)
	defer cancel()

	configs, err := s.ocClient.GetComponentConfigurations(syncCtx, ouID, projectName, agentName, envName)
	if err != nil {
		s.logger.Warn("Could not tell how the agent receives its API key; "+fallback,
			"agentName", agentName, "environment", envName, "error", err)
		return
	}
	if !slices.ContainsFunc(configs, func(c models.EnvVars) bool { return isSystemAgentAPIKeyEnvVar(c.Key, c.SecretKey) }) {
		s.logger.Debug("The environment does not receive the agent API key by env var; skipping the force-sync",
			"agentName", agentName, "environment", envName)
		return
	}

	declared, err := s.ocClient.ComponentTypeDeclaresEnvironmentConfig(syncCtx, ouID, agentName, client.SecretSyncRevisionField)
	switch {
	case err != nil:
		s.logger.Warn("Could not tell whether the ComponentType supports force-syncing the agent API key ExternalSecret; "+fallback,
			"agentName", agentName, "environment", envName, "error", err)
		return
	case !declared:
		s.logger.Info("The installed ComponentType does not declare "+client.SecretSyncRevisionField+"; "+fallback,
			"agentName", agentName, "environment", envName)
		return
	}

	revision := strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := withReleaseBindingRetry(syncCtx, func() error {
		return s.ocClient.SetReleaseBindingSecretSyncRevision(syncCtx, ouID, agentName, envName, revision)
	}); err != nil {
		if errors.Is(err, utils.ErrNotFound) {
			// Not deployed in this environment yet: the first deploy renders the ExternalSecret
			// with the new key, so there is nothing to re-sync.
			s.logger.Debug("No release binding to force-sync the agent API key for", "agentName", agentName, "environment", envName)
			return
		}
		s.logger.Warn("Could not force the agent API key ExternalSecret to re-sync; "+fallback,
			"agentName", agentName, "environment", envName, "error", err)
		return
	}

	ticker := time.NewTicker(tracingTokenForceSyncPollInterval)
	defer ticker.Stop()
	var lastErr error
	for {
		applied, err := s.ocClient.IsSecretSyncRevisionApplied(syncCtx, ouID, agentName, envName, revision)
		if err == nil && applied {
			return
		}
		lastErr = err
		select {
		case <-ticker.C:
		case <-syncCtx.Done():
			s.logger.Warn("The force-sync revision was not seen applied to the agent API key ExternalSecret in time; "+fallback,
				"agentName", agentName, "environment", envName, "timeout", tracingTokenForceSyncTimeout.String(), "lastError", lastErr)
			return
		}
	}
}

func (s *agentManagerService) GetAgent(ctx context.Context, ouID string, projectName string, agentName string) (*models.AgentResponse, error) {
	s.logger.Info("Getting agent", "agentName", agentName, "ouID", ouID, "projectName", projectName)
	// Validate organization exists
	_, err := s.ocClient.GetOrganization(ctx, ouID)
	if err != nil {
		s.logger.Error("Failed to find organization", "ouID", ouID, "error", err)
		return nil, translateOrgError(err)
	}
	agent, err := s.ocClient.GetComponent(ctx, ouID, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to fetch agent from OpenChoreo", "agentName", agentName, "ouID", ouID, "projectName", projectName, "error", err)
		return nil, translateAgentError(err)
	}

	// Populate per-environment agent configuration from database
	// Get the first/lowest environment to read the config
	pipeline, pipelineErr := s.ocClient.GetProjectDeploymentPipeline(ctx, ouID, projectName)
	if pipelineErr == nil && len(pipeline.PromotionPaths) > 0 {
		lowestEnv := findLowestEnvironment(pipeline.PromotionPaths)
		if lowestEnv != "" {
			agentConfig, configErr := s.agentConfigRepo.Get(ctx, ouID, projectName, agentName, lowestEnv)
			if errors.Is(configErr, repositories.ErrAgentConfigNotFound) {
				// No config in DB - use defaults for display purposes
				defaultEnabled := true
				defaultCORSEnabled := true
				defaultOAuthDisabled := false
				defCORS := config.GetAgentWorkloadConfig().CORS
				defaultResilience := client.DefaultResilienceTimeoutSeconds
				agent.Configurations = &models.Configurations{
					EnableAutoInstrumentation: &defaultEnabled,
					EnableApiKeySecurity:      &defaultEnabled,
					CorsConfig: &models.CorsConfig{
						Enabled:          &defaultCORSEnabled,
						AllowOrigin:      strings.Split(defCORS.AllowOrigin, ","),
						AllowMethods:     strings.Split(defCORS.AllowMethods, ","),
						AllowHeaders:     strings.Split(defCORS.AllowHeaders, ","),
						AllowCredentials: &defCORS.AllowCredentials,
					},
					EnableOAuthSecurity:      &defaultOAuthDisabled,
					ResilienceTimeoutSeconds: &defaultResilience,
				}
			} else if configErr != nil {
				s.logger.Error("Failed to read agent config from database", "agentName", agentName, "environment", lowestEnv, "error", configErr)
				return nil, fmt.Errorf("failed to read agent config for environment %q: %w", lowestEnv, configErr)
			} else {
				agent.Configurations = &models.Configurations{
					EnableAutoInstrumentation: &agentConfig.EnableAutoInstrumentation,
					InstrumentationVersion:    agentConfig.InstrumentationVersion,
					EnableApiKeySecurity:      &agentConfig.EnableApiKeySecurity,
					CorsConfig: &models.CorsConfig{
						Enabled:          &agentConfig.CORSEnabled,
						AllowOrigin:      agentConfig.CORSAllowOrigins,
						AllowMethods:     agentConfig.CORSAllowMethods,
						AllowHeaders:     agentConfig.CORSAllowHeaders,
						AllowCredentials: &agentConfig.CORSAllowCredentials,
					},
					EnableOAuthSecurity:      &agentConfig.EnableOAuthSecurity,
					OAuthConfig:              oauthConfigFromAgentConfig(agentConfig),
					ResilienceTimeoutSeconds: agentConfig.ResilienceTimeoutSeconds,
				}
			}

			// Populate env vars for internal agents (non-fatal if it fails)
			if agent.Provisioning.Type == string(utils.InternalAgent) {
				if envConfigs, envErr := s.ocClient.GetComponentConfigurations(ctx, ouID, projectName, agentName, lowestEnv); envErr == nil {
					var envVars []models.EnvVars
					for _, ev := range envConfigs {
						if _, isSystem := client.SystemInjectedEnvVars[ev.Key]; !isSystem {
							envVars = append(envVars, ev)
						}
					}
					if agent.Configurations != nil {
						agent.Configurations.Env = envVars
					} else {
						agent.Configurations = &models.Configurations{Env: envVars}
					}
				}
			}
		}
	}

	s.populateCreatedBy(ctx, ouID, projectName, agentName, agent)

	s.logger.Info("Fetched agent successfully from oc", "agentName", agent.Name, "ouID", ouID, "projectName", projectName, "provisioningType", agent.Provisioning.Type)
	return agent, nil
}

// populateCreatedBy best-effort resolves and attaches who created this agent.
func (s *agentManagerService) populateCreatedBy(ctx context.Context, ouID, projectName, agentName string, agent *models.AgentResponse) {
	if s.agentThunderProvisioning == nil || s.identityClient == nil {
		return
	}
	views, err := s.agentThunderProvisioning.GetIdentityViews(ctx, ouID, projectName, agentName)
	if err != nil {
		s.logger.Warn("Failed to fetch agent identity views for createdBy", "agentName", agentName, "ouID", ouID, "error", err)
		return
	}
	agent.CreatedBy = s.agentCreator(ctx, ouID, views)
}

// agentCreator returns who created the agent, from its identity records: the requester of the
// oldest one, which is written when the agent is created, with the user's name when it can be
// looked up. A later record, written when someone promotes the agent to another environment or
// repairs its identity, carries that person instead, who must not be shown as the creator; this
// is the same rule the identity provisioning uses for the agent's owner. Nil when the oldest
// record has no requester (for example, an agent created by a system).
func (s *agentManagerService) agentCreator(
	ctx context.Context, ouID string, views []models.AgentIdentityEnvironmentView,
) *models.AgentCreatedBy {
	if len(views) == 0 {
		return nil
	}
	oldest := views[0]
	for _, v := range views[1:] {
		if v.CreatedAt.Before(oldest.CreatedAt) {
			oldest = v
		}
	}
	if oldest.RequestedBy == "" {
		return nil
	}
	return &models.AgentCreatedBy{ID: oldest.RequestedBy, Display: s.resolveUserDisplay(ctx, ouID, oldest.RequestedBy)}
}

func (s *agentManagerService) ListAgents(ctx context.Context, ouID string, projName string, labelFilter map[string]string, limit int32, offset int32) ([]*models.AgentResponse, int32, error) {
	s.logger.Info("Listing agents", "ouID", ouID, "projectName", projName, "limit", limit, "offset", offset)
	// Validate organization exists
	_, err := s.ocClient.GetOrganization(ctx, ouID)
	if err != nil {
		s.logger.Error("Failed to find organization", "ouID", ouID, "error", err)
		return nil, 0, translateOrgError(err)
	}

	// Fetch all agent components
	agents, err := s.ocClient.ListComponents(ctx, ouID, projName)
	if err != nil {
		s.logger.Error("Failed to list agents from repository", "ouID", ouID, "projectName", projName, "error", err)
		return nil, 0, fmt.Errorf("failed to list agents: %w", err)
	}

	// Filter before computing total and paginating so both stay correct.
	// agent.Labels already arrives populated from the component's own
	// metadata (see convertComponentFromTyped), no separate fetch needed.
	if len(labelFilter) > 0 {
		filtered := make([]*models.AgentResponse, 0, len(agents))
		for _, agent := range agents {
			if utils.LabelsMatch(agent.Labels, labelFilter) {
				filtered = append(filtered, agent)
			}
		}
		agents = filtered
	}

	total := int32(len(agents))
	paginatedAgents := paginateSlice(agents, offset, limit)
	s.logger.Info("Listed agents successfully", "ouID", ouID, "projName", projName, "totalAgents", total, "returnedAgents", len(paginatedAgents))
	return paginatedAgents, total, nil
}

// ListOrgAgents returns every agent across all projects in the organization, unpaginated,
// with each agent's project name and display name attached.
func (s *agentManagerService) ListOrgAgents(ctx context.Context, ouID string) ([]*models.AgentSummary, error) {
	s.logger.Info("Listing all agents in organization", "ouID", ouID)

	projects, agents, err := s.listOrgProjectsAndAgents(ctx, ouID)
	if err != nil {
		return nil, err
	}
	summaries := agentSummaries(projects, agents)

	s.logger.Info("Listed org agents successfully", "ouID", ouID, "totalAgents", len(summaries))
	return summaries, nil
}

// ListOrgAgentRegistry returns every agent across all projects in the organization, like
// ListOrgAgents, with each agent's registry record attached.
func (s *agentManagerService) ListOrgAgentRegistry(ctx context.Context, ouID string) ([]*models.AgentSummary, error) {
	// Limit how often the registry is read, before the Platform API and the
	// identity provider are called.
	if err := s.registryRequests.take(ouID, time.Now()); err != nil {
		return nil, err
	}
	s.logger.Info("Listing the agent registry of organization", "ouID", ouID)

	// Step 1: read everything at once. The org-wide reads and the creators do not depend on
	// the projects, so they do not wait for them. The deployments do: only the agents'
	// release bindings are read, by name.
	var (
		projects    []*models.ProjectResponse
		agents      []*models.AgentResponse
		projectsErr error
		deployments []models.AgentDeploymentState
		orgData     registryOrgData
		creators    map[string]*models.AgentCreatedBy
	)
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		projects, agents, projectsErr = s.listOrgProjectsAndAgents(gctx, ouID)
		if projectsErr != nil {
			return projectsErr
		}
		agentNames := make([]string, len(agents))
		for i, a := range agents {
			agentNames[i] = a.Name
		}
		var err error
		deployments, err = s.ocClient.ListAgentDeploymentStates(gctx, ouID, agentNames)
		if err != nil {
			s.logger.Error("Failed to read agent deployments", "ouID", ouID, "error", err)
			return fmt.Errorf("failed to list agent deployments: %w", err)
		}
		return nil
	})
	g.Go(func() error {
		var err error
		orgData, err = s.readRegistryOrgData(gctx, ouID)
		if err != nil {
			s.logger.Error("Failed to read the organization's environments and agent configurations", "ouID", ouID, "error", err)
		}
		return err
	})
	g.Go(func() error {
		// Best-effort, like GetAgent's createdBy: never fails the listing.
		creators = s.readRegistryCreators(gctx, ouID)
		return nil
	})
	if err := g.Wait(); err != nil {
		// A missing organization is reported as such, whichever read failed first. Any other
		// error is the first one: a later read may only have been cancelled by it.
		if errors.Is(projectsErr, utils.ErrOrganizationNotFound) {
			return nil, projectsErr
		}
		return nil, err
	}
	orgData.deployments = deployments
	summaries := agentSummaries(projects, agents)

	// Step 2: what each agent is, from its component, and who created it.
	for i, a := range agents {
		summaries[i].Registry = registryRecordFromComponent(a)
		summaries[i].Registry.CreatedBy = creators[summaries[i].ProjectName+"/"+summaries[i].Name]
	}

	// Step 3: each agent's deployment in every environment of its project's pipeline.
	attachRegistryEnvironments(orgData, projects, summaries)

	s.logger.Info("Listed org agent registry successfully", "ouID", ouID, "totalAgents", len(summaries))
	return summaries, nil
}

func (s *agentManagerService) GetAgentWithRegistry(ctx context.Context, ouID, projectName, agentName string) (*models.AgentResponse, error) {
	// Limit how often the registry is read, before the Platform API and the
	// identity provider are called.
	if err := s.registryRequests.take(ouID, time.Now()); err != nil {
		return nil, err
	}
	// Step 1: read everything at once: the organization and the agent's component (what it
	// is), its deployments, and its governance in every environment. Not GetAgent: the
	// registry does not show the agent page's configuration, and the creator is read with the
	// identities below.
	// The organization, component, environments and deployments are required: without them
	// there is nothing to show, so their failure fails the request. Governance reads are
	// best-effort: a failure is logged and its section marked unavailable, so one broken table
	// does not hide the agent.
	var (
		agent        *models.AgentResponse
		orgErr       error
		agentErr     error
		creator      *models.AgentCreatedBy
		project      *models.ProjectResponse
		environments []*models.EnvironmentResponse
		deployments  []*models.DeploymentResponse
		identities   []models.AgentIdentityEnvironmentView
		resources    map[string]*models.AgentEnvironmentResources
		monitors     []models.MonitorResponse
		cards        []models.A2AAgentCard
		endpoints    []models.AgentConfig
		unavailable  registryUnavailable
	)
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		if _, err := s.ocClient.GetOrganization(gctx, ouID); err != nil {
			orgErr = translateOrgError(err)
			return orgErr
		}
		return nil
	})
	g.Go(func() error {
		// Only for the project's display name, so the console needs no separate request.
		// Best-effort: without it the page shows the project's name.
		var err error
		project, err = s.ocClient.GetProject(gctx, ouID, projectName)
		if err != nil && !errors.Is(err, context.Canceled) {
			s.logger.Warn("Failed to read the agent's project for its display name", "projectName", projectName, "error", err)
		}
		return nil
	})
	g.Go(func() error {
		var err error
		agent, err = s.ocClient.GetComponent(gctx, ouID, projectName, agentName)
		if err != nil {
			agentErr = translateAgentError(err)
			return agentErr
		}
		return nil
	})
	g.Go(func() error {
		var err error
		environments, err = s.ocClient.ListEnvironments(gctx, ouID)
		if err != nil {
			return fmt.Errorf("failed to list environments: %w", err)
		}
		return nil
	})
	g.Go(func() error {
		var err error
		// The full deployment status: unlike the registry list, it reads each binding's runtime
		// state. GetDeployments reads the project's pipeline itself; its pipeline name argument
		// is unused, so no project read is needed for it.
		deployments, err = s.ocClient.GetDeployments(gctx, ouID, "", projectName, agentName)
		if err != nil {
			return fmt.Errorf("failed to get deployments: %w", err)
		}
		return nil
	})
	optional := func(section string, read func() error) {
		g.Go(func() error {
			if err := read(); err != nil {
				s.logger.Warn("Failed to read part of the agent's registry record; showing it as unavailable",
					"agentName", agentName, "projectName", projectName, "section", section, "error", err)
				unavailable.mark(section)
			}
			return nil
		})
	}
	if s.agentThunderProvisioning != nil {
		optional(models.AgentRegistrySectionIdentity, func() (err error) {
			identities, err = s.agentThunderProvisioning.GetIdentityViews(gctx, ouID, projectName, agentName)
			if err != nil {
				return err
			}
			// Who created the agent, from the same records. Best-effort, like GetAgent's createdBy.
			if s.identityClient != nil {
				creator = s.agentCreator(gctx, ouID, identities)
			}
			return nil
		})
	}
	if s.agentConfigurationService != nil {
		optional(models.AgentRegistrySectionLLMsAndMCPServers, func() (err error) {
			resources, err = s.agentConfigurationService.ListAgentEnvironmentResources(gctx, ouID, projectName, agentName)
			return err
		})
	}
	if s.monitorManagerService != nil {
		optional(models.AgentRegistrySectionMonitors, func() (err error) {
			monitors, err = s.monitorManagerService.ListMonitorStatuses(gctx, ouID, projectName, agentName)
			return err
		})
	}
	if s.a2aCardRepo != nil {
		optional(models.AgentRegistrySectionA2ASkills, func() (err error) {
			cards, err = s.a2aCardRepo.ListForAgent(gctx, ouID, projectName, agentName)
			return err
		})
	}
	// Read for every agent, so the read need not wait for the component; an external agent's
	// is dropped below.
	if s.agentConfigRepo != nil {
		optional(models.AgentRegistrySectionEndpointSecurity, func() (err error) {
			// Every environment's saved endpoint security in one query.
			endpoints, err = s.agentConfigRepo.ListByAgent(gctx, ouID, projectName, agentName)
			return err
		})
	}
	if err := g.Wait(); err != nil {
		s.logger.Error("Failed to read the agent's registry record", "agentName", agentName, "projectName", projectName, "error", err)
		// A missing organization or agent is reported as such, whichever read failed first.
		// Any other error is the first one: a later read may only have been cancelled by it.
		switch {
		case errors.Is(orgErr, utils.ErrOrganizationNotFound):
			return nil, orgErr
		case errors.Is(agentErr, utils.ErrAgentNotFound):
			return nil, agentErr
		}
		return nil, err
	}
	// The component is looked up by name across the organization, so a URL naming another
	// project still finds it. Its project must be the one asked for: otherwise the page would show
	// this agent with the other project's (empty) governance.
	if agent.ProjectName != projectName {
		return nil, utils.ErrAgentNotFound
	}
	record := &models.AgentRegistryDetail{}
	if project != nil {
		record.ProjectDisplayName = project.DisplayName
	}
	agent.CreatedBy = creator
	// Agent Manager does not serve an external agent's endpoint, so it has no security to show.
	if agent.Provisioning.Type == string(utils.ExternalAgent) {
		endpoints = nil
		unavailable.unmark(models.AgentRegistrySectionEndpointSecurity)
	}

	environmentByName := make(map[string]*models.EnvironmentResponse, len(environments))
	for _, env := range environments {
		environmentByName[env.Name] = env
	}
	identityStatusByEnv := make(map[string]string, len(identities))
	for _, identity := range identities {
		identityStatusByEnv[identity.EnvironmentName] = string(identity.Status)
	}
	monitorsByEnv := make(map[string][]models.AgentRegistryMonitor)
	for _, m := range monitors {
		monitorsByEnv[m.EnvironmentName] = append(monitorsByEnv[m.EnvironmentName],
			models.AgentRegistryMonitor{Name: m.Name, DisplayName: m.DisplayName, Status: string(m.Status)})
	}
	skillsByEnv := make(map[string][]models.AgentRegistryA2ASkill, len(cards))
	for _, card := range cards {
		if skills, ok := a2aCardSkills(card.Card); ok {
			skillsByEnv[card.EnvironmentName] = skills
		}
	}
	// Nothing saved for an environment means nothing is shown for it: no assumption.
	inboundByEnv := make(map[string]*models.AgentRegistryInboundSecurity, len(endpoints))
	for _, cfg := range endpoints {
		inboundByEnv[cfg.EnvironmentName] = &models.AgentRegistryInboundSecurity{
			APIKey: cfg.EnableApiKeySecurity, OAuth: cfg.EnableOAuthSecurity,
		}
	}
	unavailableSections := unavailable.list()

	// Step 3: one entry per environment of the pipeline, in pipeline order.
	record.Environments = make([]models.AgentRegistryEnvironment, 0, len(deployments))
	for _, d := range deployments {
		// A kind-sourced agent with no pipeline is reported with no environment: nothing to show.
		if d == nil || d.Environment == "" {
			continue
		}
		entry := models.AgentRegistryEnvironment{
			Name:             d.Environment,
			DisplayName:      d.EnvironmentDisplayName,
			DeploymentStatus: d.Status,
			LastDeployedAt:   d.LastDeployedAt,
			LLMProviders:     []models.AgentRegistryResourceRef{},
			MCPServers:       []models.AgentRegistryResourceRef{},
		}
		if entry.DisplayName == "" {
			entry.DisplayName = d.Environment
		}
		if env, ok := environmentByName[d.Environment]; ok {
			entry.IsProduction = env.IsProduction
		}
		llmConfigurations := []models.AgentRegistryLLMConfiguration{}
		if r, ok := resources[d.EnvironmentUUID]; ok {
			entry.LLMProviders = r.LLMProviders()
			if r.MCPServers != nil {
				entry.MCPServers = r.MCPServers
			}
			if r.LLMConfigurations != nil {
				llmConfigurations = r.LLMConfigurations
			}
		}
		envMonitors := monitorsByEnv[d.Environment]
		if envMonitors == nil {
			envMonitors = []models.AgentRegistryMonitor{}
		}
		entry.Governance = &models.AgentRegistryGovernance{
			AgentIDStatus:     identityStatusByEnv[d.Environment],
			LLMConfigurations: llmConfigurations,
			Monitors:          envMonitors,
			InboundSecurity:   inboundByEnv[d.Environment],
			A2ASkills:         skillsByEnv[d.Environment],
			Unavailable:       unavailableSections,
		}
		record.Environments = append(record.Environments, entry)
	}

	agent.Registry = record
	return agent, nil
}

// registryUnavailable collects the governance sections of an agent's registry record that
// could not be read. The reads run concurrently, so it is guarded by a mutex.
type registryUnavailable struct {
	mu       sync.Mutex
	sections []string
}

func (u *registryUnavailable) mark(section string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.sections = append(u.sections, section)
}

// unmark removes a section that turned out not to apply to the agent.
func (u *registryUnavailable) unmark(section string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.sections = slices.DeleteFunc(u.sections, func(s string) bool { return s == section })
}

// list returns the sections in a fixed order, so the response does not depend on which read
// finished first; nil when every read succeeded.
func (u *registryUnavailable) list() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.sections) == 0 {
		return nil
	}
	out := slices.Clone(u.sections)
	slices.Sort(out)
	return out
}

// a2aCardSkills returns the skills on a stored A2A card; false when no card is stored or it
// has no skills array.
func a2aCardSkills(card json.RawMessage) ([]models.AgentRegistryA2ASkill, bool) {
	if len(card) == 0 {
		return nil, false
	}
	var parsed struct {
		Skills []models.AgentRegistryA2ASkill `json:"skills"`
	}
	if err := json.Unmarshal(card, &parsed); err != nil || parsed.Skills == nil {
		return nil, false
	}
	return parsed.Skills, true
}

// readRegistryOrgData reads what the registry list needs about the organization's environments
// and every agent's configuration: the environments, the pipelines, and the LLM providers and
// MCP servers each agent is configured with. It costs four org-wide reads, however many agents
// there are. The deployments are read separately, once the agents are known.
func (s *agentManagerService) readRegistryOrgData(ctx context.Context, ouID string) (registryOrgData, error) {
	var (
		environments []*models.EnvironmentResponse
		pipelines    []*models.DeploymentPipelineResponse
		llmProviders []repositories.AgentEnvironmentResource
		mcpServers   []repositories.AgentEnvironmentResource
	)
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		var err error
		environments, err = s.ocClient.ListEnvironments(gctx, ouID)
		if err != nil {
			return fmt.Errorf("failed to list environments: %w", err)
		}
		return nil
	})
	g.Go(func() error {
		var err error
		pipelines, err = s.ocClient.ListDeploymentPipelines(gctx, ouID)
		if err != nil {
			return fmt.Errorf("failed to list deployment pipelines: %w", err)
		}
		return nil
	})
	if s.agentConfigurationService != nil {
		g.Go(func() error {
			var err error
			llmProviders, err = s.agentConfigurationService.ListOrgAgentLLMProviders(gctx, ouID)
			if err != nil {
				return fmt.Errorf("failed to list agent LLM providers: %w", err)
			}
			return nil
		})
		g.Go(func() error {
			var err error
			mcpServers, err = s.agentConfigurationService.ListOrgAgentMCPServers(gctx, ouID)
			if err != nil {
				return fmt.Errorf("failed to list agent MCP servers: %w", err)
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return registryOrgData{}, err
	}
	return registryOrgData{
		environments: environments, pipelines: pipelines,
		llmProviders: llmProviders, mcpServers: mcpServers,
	}, nil
}

// registryOrgData is the organization-wide data the registry list is built from; deployments
// holds the agents' release bindings.
type registryOrgData struct {
	environments []*models.EnvironmentResponse
	pipelines    []*models.DeploymentPipelineResponse
	deployments  []models.AgentDeploymentState
	llmProviders []repositories.AgentEnvironmentResource
	mcpServers   []repositories.AgentEnvironmentResource
}

// attachRegistryEnvironments gives each agent one entry per environment of its project's
// pipeline, in pipeline order, from the organization-wide data.
func attachRegistryEnvironments(data registryOrgData, projects []*models.ProjectResponse, summaries []*models.AgentSummary) {
	environments, pipelines, deployments := data.environments, data.pipelines, data.deployments
	environmentByName := make(map[string]*models.EnvironmentResponse, len(environments))
	environmentNameByUUID := make(map[string]string, len(environments))
	for _, env := range environments {
		environmentByName[env.Name] = env
		environmentNameByUUID[env.UUID] = env.Name
	}
	pipelineOrder := make(map[string][]string, len(pipelines))
	for _, p := range pipelines {
		pipelineOrder[p.Name] = client.PipelineEnvironments(p.PromotionPaths)
	}
	projectPipeline := make(map[string]string, len(projects))
	for _, p := range projects {
		projectPipeline[p.Name] = p.DeploymentPipeline
	}
	deploymentByKey := make(map[string]models.AgentDeploymentState, len(deployments))
	for _, d := range deployments {
		deploymentByKey[agentEnvironmentKey(d.ProjectName, d.AgentName, d.EnvironmentName)] = d
	}
	llmProvidersByKey := registryResourcesByKey(data.llmProviders, environmentNameByUUID)
	mcpServersByKey := registryResourcesByKey(data.mcpServers, environmentNameByUUID)

	for _, summary := range summaries {
		order := pipelineOrder[projectPipeline[summary.ProjectName]]
		envs := make([]models.AgentRegistryEnvironment, 0, len(order))
		for _, envName := range order {
			entry := models.AgentRegistryEnvironment{
				Name:             envName,
				DisplayName:      envName,
				DeploymentStatus: client.DeploymentStatusNotDeployed,
				LLMProviders:     []models.AgentRegistryResourceRef{},
				MCPServers:       []models.AgentRegistryResourceRef{},
			}
			if env, ok := environmentByName[envName]; ok {
				if env.DisplayName != "" {
					entry.DisplayName = env.DisplayName
				}
				entry.IsProduction = env.IsProduction
			}
			// No binding in an environment means the agent was never deployed there.
			key := agentEnvironmentKey(summary.ProjectName, summary.Name, envName)
			if d, ok := deploymentByKey[key]; ok {
				entry.DeploymentStatus = d.Status
				entry.LastDeployedAt = d.LastDeployedAt
			}
			if refs, ok := llmProvidersByKey[key]; ok {
				entry.LLMProviders = refs
			}
			if refs, ok := mcpServersByKey[key]; ok {
				entry.MCPServers = refs
			}
			envs = append(envs, entry)
		}
		summary.Registry.Environments = envs
	}
}

// registryResourcesByKey groups LLM providers or MCP servers by agent and environment name.
// A row whose environment is not in the organization any more is dropped.
func registryResourcesByKey(
	rows []repositories.AgentEnvironmentResource, environmentNameByUUID map[string]string,
) map[string][]models.AgentRegistryResourceRef {
	byKey := make(map[string][]models.AgentRegistryResourceRef)
	for _, row := range rows {
		envName, ok := environmentNameByUUID[row.EnvironmentUUID.String()]
		if !ok {
			continue
		}
		key := agentEnvironmentKey(row.ProjectName, row.AgentID, envName)
		byKey[key] = append(byKey[key], models.AgentRegistryResourceRef{ID: row.Handle, DisplayName: row.Name})
	}
	return byKey
}

// readRegistryCreators returns each agent's creator, keyed by "project/agent", from its AgentID
// record, with the user's name looked up once per distinct user. Best-effort: an agent whose
// creator was not recorded is not in the map, and a user who cannot be looked up keeps only
// the id.
func (s *agentManagerService) readRegistryCreators(ctx context.Context, ouID string) map[string]*models.AgentCreatedBy {
	if s.agentThunderProvisioning == nil {
		return nil
	}
	creators, err := s.agentThunderProvisioning.ListAgentCreators(ctx, ouID)
	if err != nil {
		s.logger.Warn("Failed to list agent creators", "ouID", ouID, "error", err)
		return nil
	}
	creatorByAgent := make(map[string]string, len(creators))
	for _, c := range creators {
		creatorByAgent[c.ProjectName+"/"+c.AgentName] = c.RequestedBy
	}

	// Look up each distinct user once. The goroutines write only to their own slot of
	// displays, so nothing reads a map while another goroutine writes it.
	userIDs := make([]string, 0, len(creatorByAgent))
	seenUser := make(map[string]bool, len(creatorByAgent))
	for _, userID := range creatorByAgent {
		if !seenUser[userID] {
			seenUser[userID] = true
			userIDs = append(userIDs, userID)
		}
	}
	displays := make([]string, len(userIDs))
	if s.identityClient != nil {
		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(8)
		for i, userID := range userIDs {
			g.Go(func() error {
				displays[i] = s.resolveUserDisplay(gctx, ouID, userID)
				return nil
			})
		}
		_ = g.Wait() // the lookups never return an error
	}
	displayByUser := make(map[string]string, len(userIDs))
	for i, userID := range userIDs {
		displayByUser[userID] = displays[i]
	}

	createdBy := make(map[string]*models.AgentCreatedBy, len(creatorByAgent))
	for agentKey, userID := range creatorByAgent {
		createdBy[agentKey] = &models.AgentCreatedBy{ID: userID, Display: displayByUser[userID]}
	}
	return createdBy
}

// resolveUserDisplay returns the user's username, else their display name, else "" when the
// user cannot be looked up (for example, deleted). A name found is kept for
// userDisplayCacheTTL per organization and user; a failed lookup is not kept.
func (s *agentManagerService) resolveUserDisplay(ctx context.Context, ouID, userID string) string {
	if s.identityClient == nil {
		return ""
	}
	return s.userDisplays.get(ouID, userID, func() (string, bool) {
		// Every caller waiting for this user shares the lookup, so it must
		// not end with the request of the caller that started it.
		lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), userDisplayLookupTimeout)
		defer cancel()
		user, err := s.identityClient.GetUser(lookupCtx, userID)
		if err != nil || user == nil {
			// A caller whose request has ended is not a lookup failure.
			callerGone := ctx.Err() != nil && errors.Is(err, ctx.Err())
			if err != nil && !thundersvc.IsNotFound(err) && !callerGone {
				s.logger.Warn("Failed to resolve agent creator", "requestedBy", userID, "error", err)
			}
			return "", false
		}
		if username, ok := user.Attributes["username"].(string); ok && username != "" {
			return username, true
		}
		return user.Display, true
	})
}

// agentEnvironmentKey identifies one agent in one environment; agent names are unique only
// within a project.
func agentEnvironmentKey(projectName, agentName, environmentName string) string {
	return projectName + "/" + agentName + "/" + environmentName
}

// listOrgProjectsAndAgents checks the organization exists, then fetches its projects and
// every agent in them. Shared by the org-wide listings ListOrgAgents and ListOrgAgentRegistry.
func (s *agentManagerService) listOrgProjectsAndAgents(
	ctx context.Context, ouID string,
) ([]*models.ProjectResponse, []*models.AgentResponse, error) {
	// Validate organization exists
	if _, err := s.ocClient.GetOrganization(ctx, ouID); err != nil {
		s.logger.Error("Failed to find organization", "ouID", ouID, "error", err)
		return nil, nil, translateOrgError(err)
	}

	projects, err := listOrgProjects(ctx, s.ocClient, ouID)
	if err != nil {
		s.logger.Error("Failed to list projects", "ouID", ouID, "error", err)
		return nil, nil, err
	}

	agents, err := fetchAcrossOrgProjects(ctx, projects, ouID, s.ocClient.ListComponents)
	if err != nil {
		s.logger.Error("Failed to list agents across projects", "ouID", ouID, "error", err)
		return nil, nil, err
	}
	return projects, agents, nil
}

// agentSummaries builds one summary per agent, in the same order as agents.
func agentSummaries(projects []*models.ProjectResponse, agents []*models.AgentResponse) []*models.AgentSummary {
	// The project list is already in hand from the fan-out, so attaching each agent's
	// project display name costs an in-memory lookup, not another round trip.
	projectDisplayNames := make(map[string]string, len(projects))
	for _, p := range projects {
		projectDisplayNames[p.Name] = p.DisplayName
	}
	summaries := make([]*models.AgentSummary, len(agents))
	for i, a := range agents {
		summaries[i] = &models.AgentSummary{
			Name:               a.Name,
			DisplayName:        a.DisplayName,
			ProjectName:        a.ProjectName,
			ProjectDisplayName: projectDisplayNames[a.ProjectName],
		}
	}
	return summaries
}

// registryRecordFromComponent fills the registry fields the agent's component carries:
// description, hosting, interface, kind, labels and creation time. Environments start
// empty; the steps that read deployments and configurations fill them.
func registryRecordFromComponent(agent *models.AgentResponse) *models.AgentRegistryRecord {
	hosting := models.AgentRegistryHostingPlatform
	if agent.Provisioning.Type == string(utils.ExternalAgent) {
		hosting = models.AgentRegistryHostingExternal
	}
	labels := agent.Labels
	if labels == nil {
		labels = map[string]string{}
	}
	return &models.AgentRegistryRecord{
		Description:  agent.Description,
		Hosting:      hosting,
		Interface:    agent.Type.SubType,
		KindName:     agent.KindName,
		KindVersion:  agent.KindVersion,
		Labels:       labels,
		CreatedAt:    agent.CreatedAt,
		Environments: []models.AgentRegistryEnvironment{},
	}
}

// listOrgProjects fetches every project in the org, wrapping the error consistently for
// the two org-wide listings that need the project list itself (not just the fan-out
// over it): ListOrgAgents (for project display names) and ListKindAgents (as the
// fan-out target list).
func listOrgProjects(ctx context.Context, ocClient client.OpenChoreoClient, ouID string) ([]*models.ProjectResponse, error) {
	projects, err := ocClient.ListProjects(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list projects: %w", err)
	}
	return projects, nil
}

// maxConcurrentProjectReads caps how many projects an org-wide listing reads at once, so an
// organization with many projects does not send OpenChoreo a call per project all at once.
const maxConcurrentProjectReads = 10

// fetchAcrossOrgProjects concurrently invokes fetch for each of the given projects, at most
// maxConcurrentProjectReads at a time, and aggregates the results. Shared by any org-wide
// listing that fans out per-project (see also AgentKindService.ListKindAgents).
func fetchAcrossOrgProjects(
	ctx context.Context,
	projects []*models.ProjectResponse,
	ouID string,
	fetch func(ctx context.Context, ouID, projectName string) ([]*models.AgentResponse, error),
) ([]*models.AgentResponse, error) {
	results := make([][]*models.AgentResponse, len(projects))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(maxConcurrentProjectReads)
	for i, p := range projects {
		i, projectName := i, p.Name
		g.Go(func() error {
			agents, err := fetch(gctx, ouID, projectName)
			if err != nil {
				return err
			}
			results[i] = agents
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, fmt.Errorf("failed to list agents: %w", err)
	}

	all := make([]*models.AgentResponse, 0, len(projects))
	for _, agents := range results {
		all = append(all, agents...)
	}
	return all, nil
}

// paginateSlice returns items[offset:offset+limit], clamping both bounds defensively so
// negative values or out-of-range offsets never panic the slice expression.
func paginateSlice[T any](items []T, offset, limit int32) []T {
	total := int32(len(items))
	if offset < 0 {
		offset = 0
	}
	if limit < 0 {
		limit = 0
	}
	if offset >= total {
		return []T{}
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return items[offset:end]
}

// prepareGitHubAppSource validates the injected provider's source metadata against the normal
// repository configuration and normalizes the values persisted by the injected
// provider. The source metadata is intentionally absent from the OpenChoreo client
// request; OpenChoreo only receives the repository with an explicitly empty secretRef.
func (s *agentManagerService) prepareGitHubAppSource(req *spec.CreateAgentRequest) error {
	if req.GithubApp == nil {
		return nil
	}
	if s.buildSecretProvisioner == nil {
		return fmt.Errorf("%w: GitHub App repository sources are not enabled in this deployment", utils.ErrServiceUnavailable)
	}
	if req.Provisioning.Type != string(utils.InternalAgent) || req.Provisioning.Repository == nil || req.Provisioning.AgentKind != nil {
		return fmt.Errorf("%w: githubApp requires a source-based internal agent", utils.ErrInvalidInput)
	}

	repository := req.Provisioning.Repository
	if secretRef := repository.SecretRef.Get(); secretRef != nil && *secretRef != "" {
		return fmt.Errorf("%w: githubApp cannot be combined with a PAT-backed secretRef", utils.ErrInvalidInput)
	}
	owner, repo := utils.ParseGitHubURL(repository.Url)
	if owner == "" || repo == "" || !strings.EqualFold(owner, req.GithubApp.Owner) || !strings.EqualFold(repo, req.GithubApp.Repo) {
		return fmt.Errorf("%w: githubApp owner/repo must match provisioning.repository.url", utils.ErrInvalidInput)
	}
	if req.GithubApp.RepositoryUrl != nil {
		boundOwner, boundRepo := utils.ParseGitHubURL(*req.GithubApp.RepositoryUrl)
		if !strings.EqualFold(boundOwner, owner) || !strings.EqualFold(boundRepo, repo) {
			return fmt.Errorf("%w: githubApp repositoryUrl must match provisioning.repository.url", utils.ErrInvalidInput)
		}
	}
	if req.GithubApp.Branch != nil && *req.GithubApp.Branch != repository.Branch {
		return fmt.Errorf("%w: githubApp branch must match provisioning.repository.branch", utils.ErrInvalidInput)
	}
	if req.GithubApp.AppPath != nil && *req.GithubApp.AppPath != repository.AppPath {
		return fmt.Errorf("%w: githubApp appPath must match provisioning.repository.appPath", utils.ErrInvalidInput)
	}

	// The checkout workflow derives the per-run secret name itself. An empty value keeps
	// it from rendering the PAT-backed ExternalSecret while the provider writes the same
	// exact Kubernetes Secret before the WorkflowRun is submitted.
	repository.SetSecretRef("")
	req.GithubApp.Owner = owner
	req.GithubApp.Repo = repo
	req.GithubApp.SetBranch(repository.Branch)
	req.GithubApp.SetAppPath(repository.AppPath)
	req.GithubApp.SetRepositoryUrl(repository.Url)
	return nil
}

func (s *agentManagerService) CreateAgent(ctx context.Context, ouID string, projectName string, req *spec.CreateAgentRequest) error {
	if err := s.prepareGitHubAppSource(req); err != nil {
		return err
	}

	var requestedVersion *string
	autoInstr := true
	if req.Configurations != nil {
		requestedVersion = req.Configurations.InstrumentationVersion.Get()
		if req.Configurations.EnableAutoInstrumentation != nil {
			autoInstr = *req.Configurations.EnableAutoInstrumentation
		}
		if requestedVersion != nil {
			if err := s.validateInstrumentationVersion(*requestedVersion); err != nil {
				return err
			}
		}
	}

	imageID := ""
	legacyA2AEndpointPath := ""
	if req.Provisioning.AgentKind != nil {
		kindVersion, err := s.agentKindService.GetKindVersion(ctx, ouID, req.Provisioning.AgentKind.Name, req.Provisioning.AgentKind.Version)
		if err != nil {
			return err
		}
		var envVars []spec.EnvironmentVariable
		if req.Configurations != nil {
			envVars = req.Configurations.Env
		}
		if err := RejectDuplicateEnvKeys(envVars); err != nil {
			return err
		}
		if err := ValidateKindConfigValues(kindVersion.ConfigSchema, envVars); err != nil {
			return err
		}
		// The kind's own config schema carries the authoritative default for each
		// parameter, including secret ones, which a client is never shown once set.
		// Applying it here — rather than expecting the client to send it back — is
		// what lets someone accept a kind's defaults without retyping them.
		envVars = ApplySecretConfigDefaults(kindVersion.ConfigSchema, envVars)
		if req.Configurations == nil {
			req.Configurations = &spec.Configurations{}
		}
		req.Configurations.Env = envVars
		if kindVersion.ImageId == "" {
			return fmt.Errorf("kind version %q has no stored image; re-publish the kind from a successfully built agent", req.Provisioning.AgentKind.Version)
		}
		sourceComponent, err := s.ocClient.GetComponent(ctx, ouID, kindVersion.Kind.ProjectName, kindVersion.Kind.AgentName)
		if err != nil {
			s.logger.Error("Failed to get source component for kind version", "agentName", kindVersion.Kind.AgentName, "error", err)
			return fmt.Errorf("failed to resolve kind version source: %w", err)
		}
		subType := sourceComponent.Type.SubType
		req.AgentType = &spec.AgentType{
			Type:    sourceComponent.Type.Type,
			SubType: &subType,
		}
		req.Build = modelBuildToSpecBuild(sourceComponent.Build)
		// Prefer the interface recorded on the build this version was published
		// from: the source agent keeps living, so its component may describe a port
		// or base path the published image never served. The component is the
		// fallback for versions whose build is gone. This is what the created
		// agent's api-configuration trait — and so the gateway's upstream URL — is
		// built from, which is why a wrong value here is a 503 rather than a
		// cosmetic slip.
		kindBuild, err := s.kindVersionBuild(ctx, ouID, kindVersion)
		if err != nil {
			return err
		}
		if iface := kindAgentInputInterface(subType, kindBuild, sourceComponent); iface != nil {
			req.InputInterface = iface
		}
		legacyA2AEndpointPath = kindAgentLegacyA2AEndpointPath(subType, kindBuild, sourceComponent)
		imageID = kindVersion.ImageId
	}

	// Pair-check the python/instrumentation combo after any kind-based
	// build replacement above, so we validate against the build that
	// will actually be deployed (not the one in the original request,
	// which is empty for kind-based agents). The check runs whenever
	// the deploy will use this version: either the user pinned one
	// (intent must stay consistent), or auto-instrumentation is on and
	// the default will be injected (otherwise the init-container image
	// won't exist).
	if requestedVersion != nil || autoInstr {
		if err := s.validateEffectivePythonInstrumentationPair(buildpackPythonVersion(req.Build), requestedVersion); err != nil {
			return err
		}
	}
	return s.createComponentAgent(ctx, ouID, projectName, req, imageID, legacyA2AEndpointPath)
}

func (s *agentManagerService) SetEntitlementChecker(checker EntitlementChecker) {
	s.entitlementChecker = checker
}

func (s *agentManagerService) SetComponentImageCleaner(cleaner ComponentImageCleaner) {
	s.imageCleaner = cleaner
}

// cleanupAgentImagesAsync asks the installed ComponentImageCleaner to delete a deleted agent's
// build images. It runs in the background on a context detached from the request, so the
// agent delete neither waits for it nor fails with it. It starts right after the component
// delete is accepted: a registry cleanup that finds images through the component's Workload
// can still see it while OpenChoreo is removing the component.
//
// Only an internal agent's component with its own build workflow owns build images. Kind
// instances use their source agent's repository, and a component without Agent Manager's
// internal provisioning label (another product's component, or an unknown type) is not
// known to be built by Agent Manager. If the component cannot be read (including an
// already-gone retry), leave images for operator cleanup rather than guessing.
func (s *agentManagerService) cleanupAgentImagesAsync(ctx context.Context, ouID, projectName, agentName string, ownsBuildImages bool) {
	if s.imageCleaner == nil || !ownsBuildImages {
		return
	}

	go func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), componentImageCleanupTimeout)
		defer cancel()
		if err := s.imageCleaner.DeleteComponentImages(cleanupCtx, ouID, projectName, agentName); err != nil {
			s.logger.Warn("Failed to delete agent build images; they stay in the registry",
				"ouID", ouID, "projectName", projectName, "agentName", agentName, "error", err)
			return
		}
		s.logger.Info("Agent build image cleanup completed", "ouID", ouID, "projectName", projectName, "agentName", agentName)
	}()
}

// checkAgentEntitlement asks the installed EntitlementChecker whether the
// organization may create one more agent of the requested kind. Internal and
// external agents are separate component types, so each is limited on its own.
func (s *agentManagerService) checkAgentEntitlement(ctx context.Context, ouID string, req *spec.CreateAgentRequest) error {
	if s.entitlementChecker == nil {
		return nil
	}
	componentType := client.ComponentTypeInternalAgentAPI
	if req.Provisioning.Type == string(utils.ExternalAgent) {
		componentType = client.ComponentTypeExternalAgentAPI
	}
	err := s.entitlementChecker.CheckCreate(ctx, ouID, string(componentType), 1)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, utils.ErrEntitlementDenied):
		s.logger.Info("Agent create refused by entitlement check", "agentName", req.Name, "ouID", ouID, "componentType", componentType, "error", err)
		return err
	default:
		s.logger.Error("Entitlement check failed", "agentName", req.Name, "ouID", ouID, "componentType", componentType, "error", err)
		return fmt.Errorf("entitlement check for %s: %w", componentType, err)
	}
}

// checkBuildEntitlement asks the installed checker, when it also checks builds,
// whether the organization may start another build.
func (s *agentManagerService) checkBuildEntitlement(ctx context.Context, ouID, agentName string) error {
	checker, ok := s.entitlementChecker.(BuildEntitlementChecker)
	if !ok {
		return nil
	}
	err := checker.CheckBuild(ctx, ouID)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, utils.ErrEntitlementDenied):
		s.logger.Info("Build refused by entitlement check", "agentName", agentName, "ouID", ouID, "error", err)
		return err
	default:
		s.logger.Error("Build entitlement check failed", "agentName", agentName, "ouID", ouID, "error", err)
		return fmt.Errorf("build entitlement check: %w", err)
	}
}

// createComponentAgent is the shared agent creation flow for all internal agents.
// For source-based (imageID == ""): CreateComponent (with Workflow) → AttachTraits → TriggerBuild
// For kind-based (imageID != ""): CreateComponent (no Workflow) → AttachTraits → CreateInternalAgentFromKindWorkload
func (s *agentManagerService) createComponentAgent(ctx context.Context, ouID, projectName string, req *spec.CreateAgentRequest, imageID, legacyA2AEndpointPath string) error {
	s.logger.Info("Creating agent", "agentName", req.Name, "ouID", ouID, "projectName", projectName, "provisioningType", req.Provisioning.Type)

	_, err := s.ocClient.GetOrganization(ctx, ouID)
	if err != nil {
		s.logger.Error("Failed to find organization", "ouID", ouID, "error", err)
		return translateOrgError(err)
	}

	// Preflight: refuse the name while a deleted agent's configurations still hold it.
	if err := s.checkNoOrphanedConfigs(ctx, ouID, projectName, req.Name); err != nil {
		return err
	}

	if requiresGitSecretValidation(req.Provisioning.Repository) {
		if err := s.validateGitSecretExists(ctx, ouID, req.Provisioning.Repository.GetSecretRef()); err != nil {
			return err
		}
	}

	pipeline, err := s.ocClient.GetProjectDeploymentPipeline(ctx, ouID, projectName)
	if err != nil {
		s.logger.Error("Failed to get deployment pipeline", "projectName", projectName, "error", err)
		return translatePipelineError(err)
	}
	firstEnv := findLowestEnvironment(pipeline.PromotionPaths)
	if firstEnv == "" {
		s.logger.Error("No environment found in deployment pipeline", "projectName", projectName)
		return fmt.Errorf("no environment found in deployment pipeline")
	}
	// The agent's workload is only released into firstEnv here; promotion carries it
	// upward. Its MCP connections, by contrast, are bound across the whole pipeline (see
	// createAgentMCPConfigs), because a promotion into an environment with no binding of
	// its own is refused.
	pipelineEnvs := client.PipelineEnvironments(pipeline.PromotionPaths)

	var firstEnvUUID string
	// Kept for the kind agent's first binding below, which needs its isolation tier.
	var firstEnvDetails *models.EnvironmentResponse
	if req.AgentType.Type == string(utils.AgentTypeAPI) {
		var envErr error
		firstEnvDetails, envErr = s.ocClient.GetEnvironment(ctx, ouID, firstEnv)
		if envErr != nil {
			s.logger.Error("Failed to get environment details", "environment", firstEnv, "error", envErr)
			return translateEnvironmentError(envErr)
		}
		if err := s.requireIngressGateway(ouID, firstEnvDetails); err != nil {
			return err
		}
		firstEnvUUID = firstEnvDetails.UUID
	}

	// Preflight: validate referenced LLM providers before creating any secrets or
	// the component, so a bad provider fails fast with no resources to roll back.
	if len(req.ModelConfig) > 0 {
		handles := make([]string, 0, len(req.ModelConfig))
		for _, mc := range req.ModelConfig {
			handles = append(handles, mc.ProviderName)
		}
		if err := s.agentConfigurationService.ValidateProvidersInCatalog(ctx, ouID, handles); err != nil {
			return err
		}
	}

	// Preflight: validate referenced MCP proxies before creating any secrets or
	// the component, so a bad proxy fails fast with no resources to roll back.
	if len(req.McpConfig) > 0 {
		handles := make([]string, 0, len(req.McpConfig))
		for _, mc := range req.McpConfig {
			handles = append(handles, mc.ProxyName)
		}
		if err := s.agentConfigurationService.ValidateMCPProxiesInCatalog(ctx, ouID, projectName, handles); err != nil {
			return err
		}
	}

	// Preflight: ask whether the subscription allows another agent of this type
	// before creating anything that would need rolling back.
	if err := s.checkAgentEntitlement(ctx, ouID, req); err != nil {
		return err
	}
	// An agent built from source starts its first build in the background once
	// it exists, so whether it may build is asked now, while a refusal leaves
	// nothing to roll back.
	if imageID == "" && req.Provisioning.Type == string(utils.InternalAgent) {
		if err := s.checkBuildEntitlement(ctx, ouID, req.Name); err != nil {
			return err
		}
	}

	secretLocation := agentConfigSecretLocation(ouID, projectName, req.Name, firstEnv)

	hasSecrets := false
	if req.Configurations != nil {
		for _, env := range req.Configurations.Env {
			if env.GetIsSensitive() {
				hasSecrets = true
				break
			}
		}
		if !hasSecrets {
			for _, f := range req.Configurations.Files {
				if f.GetIsSensitive() {
					hasSecrets = true
					break
				}
			}
		}
	}

	secretReference := ""
	if hasSecrets {
		// Collect all secret data from both env vars and files
		allSecretVars := req.Configurations.Env
		for _, f := range req.Configurations.Files {
			if f.GetIsSensitive() {
				// Wrap file mount as an EnvironmentVariable for secret storage (same KV path)
				ev := spec.EnvironmentVariable{Key: f.Key}
				ev.SetValue(f.GetValue())
				ev.SetIsSensitive(true)
				allSecretVars = append(allSecretVars, ev)
			}
		}
		// A sensitive var with neither a value nor a secretRef would otherwise be
		// silently persisted as an empty secret (e.g. if a kind-declared secret's
		// default backfill above ever has a gap). Fail loudly instead.
		for _, env := range allSecretVars {
			if env.GetIsSensitive() && env.GetValue() == "" && !env.HasSecretRef() {
				return fmt.Errorf("%w: sensitive environment variable %q requires either a value or secretRef", utils.ErrInvalidInput, env.Key)
			}
		}
		secretReference, err = s.saveSecretsAndCreateReference(ctx, secretLocation, allSecretVars)
		if err != nil {
			s.logger.Error("Failed to save secrets and create SecretReference for agent", "agentName", req.Name, "error", err)
			s.cleanupSecretsOnRollback(ctx, secretLocation)
			return err
		}
	}

	createAgentReq := s.toCreateAgentRequestWithSecrets(req, secretReference)
	createAgentReq.LegacyA2AEndpointPath = legacyA2AEndpointPath
	createStartedAt := time.Now()
	if err := s.ocClient.CreateComponent(ctx, ouID, projectName, createAgentReq); err != nil {
		s.logger.Error("Failed to create agent component", "agentName", req.Name, "error", err)
		if hasSecrets {
			s.cleanupSecretsOnRollback(ctx, secretLocation)
		}
		// A cancellation or deadline hides whether the create reached OpenChoreo, so a component
		// it made may exist. An error raised before the create was sent leaves none, and any
		// component found would be another request's.
		interrupted := errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
		if interrupted && !errors.Is(err, client.ErrComponentCreateNotSent) {
			s.deleteComponentCreatedSince(ctx, ouID, projectName, req.Name, createStartedAt)
		}
		if errors.Is(err, utils.ErrConflict) {
			// Component names are per organization, not per project: the name may be taken in
			// another project.
			return fmt.Errorf("%w: agent name %q is already used in this organization; choose another name: %w",
				utils.ErrAgentAlreadyExists, req.Name, err)
		}
		return err
	}

	// After the create, so a duplicate-name request cannot wipe a live agent's rows.
	if err := s.clearInheritedA2AState(ctx, ouID, projectName, req.Name); err != nil {
		if hasSecrets {
			s.cleanupSecretsOnRollback(ctx, secretLocation)
		}
		s.deleteComponentOnRollback(ctx, ouID, projectName, req.Name, "card cleanup failure")
		return err
	}

	var agentAPIArtifact *models.Artifact
	if shape, ok := agentGatewayShapeFor(utils.StrPointerAsStr(req.AgentType.SubType, "")); req.AgentType.Type == string(utils.AgentTypeAPI) && ok {
		agentAPIArtifact, err = ensureAgentEnvAPIArtifact(s.db, s.artifactRepo, ouID, projectName, req.Name, firstEnvUUID, shape.ArtifactKind)
		if err != nil {
			s.logger.Error("Failed to create agent API artifact record", "agentName", req.Name, "environment", firstEnv, "environmentUUID", firstEnvUUID, "error", err)
			if hasSecrets {
				s.cleanupSecretsOnRollback(ctx, secretLocation)
			}
			s.deleteComponentOnRollback(ctx, ouID, projectName, req.Name, "API artifact create failure")
			return fmt.Errorf("failed to create agent API artifact record: %w", err)
		}
	}

	identityProvisioned := false
	// The environment an agent API key secret may have been stored in, once
	// buildCreateTraitRequests has been called; empty before that.
	apiKeyEnv := ""
	rollbackAgentCreate := func(reason string) {
		if identityProvisioned {
			go s.agentThunderProvisioning.DeleteAllBindings(context.WithoutCancel(ctx), ouID, projectName, req.Name)
		}
		// Best-effort cleanup of any LLM/MCP configurations created before the failure.
		// Each per-config create rolls back only its own in-flight resources, so configs
		// completed earlier in the loop (and their proxies/mappings/keys/secrets) would
		// otherwise be orphaned once the component is deleted below. Detached from the
		// request so cleanup still runs if the caller has gone, and bounded so a wedged
		// gateway cannot hold the request forever.
		isExternalAgent := req.Provisioning.Type == string(utils.ExternalAgent)
		llmCleanupCtx, cancelLLMCleanup := detachedCleanupContext(ctx)
		s.deleteAgentLLMConfigurations(llmCleanupCtx, ouID, projectName, req.Name, isExternalAgent)
		cancelLLMCleanup()

		if hasSecrets {
			s.cleanupSecretsOnRollback(ctx, secretLocation)
		}
		if apiKeyEnv != "" {
			s.cleanupSecretsOnRollback(ctx, agentAPIKeySecretLocation(ouID, projectName, req.Name, apiKeyEnv))
		}
		s.deleteComponentOnRollback(ctx, ouID, projectName, req.Name, reason)
		if agentAPIArtifact != nil {
			if errDeletion := s.artifactRepo.Delete(s.db, agentAPIArtifact.UUID.String()); errDeletion != nil {
				s.logger.Error("Failed to rollback agent API artifact record", "agentName", req.Name, "reason", reason, "error", errDeletion)
			}
		}
	}

	// Create LLM configurations (applies to both internal and external agents)
	if len(req.ModelConfig) > 0 {
		if err := s.createAgentLLMConfigs(ctx, ouID, projectName, firstEnv, req); err != nil {
			s.logger.Error("Failed to create LLM configurations for agent", "agentName", req.Name, "error", err)
			rollbackAgentCreate("LLM config failure")
			return err
		}
	}

	// Create MCP proxy mapping configurations (applies to both internal and external agents)
	if len(req.McpConfig) > 0 {
		if err := s.createAgentMCPConfigs(ctx, ouID, projectName, pipelineEnvs, req); err != nil {
			s.logger.Error("Failed to create MCP configurations for agent", "agentName", req.Name, "error", err)
			rollbackAgentCreate("MCP config failure")
			return err
		}
	}

	isFromKind := imageID != ""
	isInternal := req.Provisioning.Type == string(utils.InternalAgent)

	if isInternal {
		s.logger.Debug("Component created successfully", "agentName", req.Name)

		// Build all traits to attach in a single GET-UPDATE cycle to avoid resource version conflicts
		// Resolve the lowest environment for API key generation
		createPipeline, pipeErr := s.ocClient.GetProjectDeploymentPipeline(ctx, ouID, projectName)
		var lowestEnvName string
		if pipeErr == nil {
			lowestEnvName = findLowestEnvironment(createPipeline.PromotionPaths)
		}
		// Set before the call: it stores the key before it can fail on a later trait.
		apiKeyEnv = lowestEnvName
		traitRequests, apiKeyEnvVars, err := s.buildCreateTraitRequests(ctx, ouID, projectName, lowestEnvName, req)
		if err != nil {
			s.logger.Error("Failed to build trait requests", "agentName", req.Name, "error", err)
			rollbackAgentCreate("trait build failure")
			return err
		}

		if len(traitRequests) > 0 {
			if err := s.ocClient.AttachTraits(ctx, ouID, projectName, req.Name, traitRequests); err != nil {
				s.logger.Error("Failed to attach traits", "agentName", req.Name, "error", err)
				rollbackAgentCreate("trait attachment failure")
				return err
			}
			s.logger.Info("Attached traits", "agentName", req.Name, "count", len(traitRequests))
		}

		// AgentID is provisioned here, ahead of the first ReleaseBinding write, so
		// the first environment's identity env vars go into that write. Left to
		// the reconciler, they would land a minute later and roll the pod again.
		identityProvisioned = s.provisionAgentIdentities(ctx, ouID, projectName, req, firstEnv)
		identityEnvVars := s.firstBindingIdentityEnvVars(ctx, ouID, projectName, req.Name, firstEnv)

		if isFromKind {
			var kindEnvVars []client.EnvVar
			var kindFileVars []client.FileVar
			if createAgentReq.Configurations != nil {
				kindEnvVars = createAgentReq.Configurations.Env
				kindFileVars = createAgentReq.Configurations.Files
			}
			// Kind-sourced agents bypass the build/workflow system, so the system-managed env
			// vars written into the Component workflow params by createAgentLLMConfigs and
			// createAgentMCPConfigs never reach the container. The Workload CR is authoritative
			// for these agents, so resolve those env vars from the persisted config and inject
			// them here.
			kindEnvVars, envErr := s.mergeKindWorkloadSystemEnvVars(ctx, req.Name, ouID, projectName, firstEnv, kindEnvVars)
			if envErr != nil {
				s.logger.Error("Failed to resolve system-managed env vars for kind-sourced agent workload",
					"agentName", req.Name, "ouID", ouID, "projectName", projectName, "environment", firstEnv, "error", envErr)
				rollbackAgentCreate("system env var resolution failure")
				return envErr
			}
			kindEnvVars = append(kindEnvVars, identityEnvVars...)
			kindEnvVars = append(kindEnvVars, apiKeyEnvVars...)
			kindEndpoints := kindWorkloadEndpoints(createAgentReq)
			// Env/Files are carried to the binding below, not the Workload: a value on the
			// Workload is inherited by every environment and a binding can replace but never
			// remove it. CreateInternalAgentFromKindWorkload writes only image + endpoints.
			if err := s.ocClient.CreateInternalAgentFromKindWorkload(ctx, ouID, projectName, req.Name, client.InternalAgentFromKindWorkloadRequest{
				ImageID:   imageID,
				Endpoints: kindEndpoints,
			}); err != nil {
				s.logger.Error("Failed to create internal-agent-from-kind workload", "agentName", req.Name, "error", err)
				rollbackAgentCreate("kind-workload failure")
				return err
			}
			s.logger.Info("Created internal-agent-from-kind workload", "agentName", req.Name)

			// Cut the release and bind it to the first environment, carrying the resolved
			// configuration as the binding's workloadOverrides. This is what
			// amp-generate-workload does for source-built agents; kind components are
			// created with autoDeploy off so nothing else deploys them. Deploy goes through
			// the same call, which is how a later kind-version switch reaches the pod.
			kindComponentTypeConfigs := s.kindAgentFirstBindingComponentTypeConfigs(ctx, ouID, projectName, req.Name, req.Provisioning.AgentKind.Name, imageID, firstEnvDetails)
			if err := s.ocClient.EnsureReleaseAndBinding(
				ctx, ouID, projectName, req.Name, firstEnv, kindEnvVars, kindFileVars, nil, kindComponentTypeConfigs,
			); err != nil {
				s.logger.Error("Failed to create release binding for kind-sourced agent",
					"agentName", req.Name, "ouID", ouID, "projectName", projectName,
					"environment", firstEnv, "error", err)
				rollbackAgentCreate("release-binding failure")
				return fmt.Errorf("failed to create release binding for agent %q in environment %q: %w",
					req.Name, firstEnv, err)
			}
			s.logger.Info("Bound kind-sourced agent release to environment", "agentName", req.Name, "environment", firstEnv)
		} else {
			if req.GithubApp != nil {
				if err := s.buildSecretProvisioner.PutSource(ctx, ouID, projectName, req.Name, *req.GithubApp); err != nil {
					s.logger.Error("Failed to persist GitHub App source binding", "agentName", req.Name, "error", err)
					rollbackAgentCreate("GitHub App source binding failure")
					return fmt.Errorf("failed to persist GitHub App source binding: %w", err)
				}
			}
			// The agent API key env var is seeded on the Component rather than this run, so
			// that a later build still carries it if this one fails before creating the first
			// ReleaseBinding.
			if len(apiKeyEnvVars) > 0 {
				if err := s.ocClient.UpdateComponentEnvVars(ctx, ouID, projectName, req.Name, apiKeyEnvVars); err != nil {
					s.logger.Error("Failed to seed agent API key env var", "agentName", req.Name, "error", err)
					rollbackAgentCreate("agent API key env var failure")
					return fmt.Errorf("failed to seed agent API key env var: %w", err)
				}
			}
			s.startInitialBuild(ctx, req.Name, func(buildCtx context.Context) error {
				return s.triggerInitialBuild(buildCtx, ouID, projectName, req, identityEnvVars)
			})
		}

		enableAutoInstrumentation := true
		var instrumentationVersion *string
		if req.Configurations != nil {
			if req.Configurations.EnableAutoInstrumentation != nil {
				enableAutoInstrumentation = *req.Configurations.EnableAutoInstrumentation
			}
			instrumentationVersion = req.Configurations.InstrumentationVersion.Get()
		}
		s.persistInstrumentationConfig(ctx, ouID, projectName, req.Name, enableAutoInstrumentation, instrumentationVersion)
		// Queued after the config row exists; the reconciler waits out the first bind.
		s.enqueueCreatedAPIAgent(ctx, utils.StrPointerAsStr(req.AgentType.SubType, ""), ouID, projectName, req.Name, firstEnv, firstEnvUUID, agentAPIArtifact)
	}

	// External agents have no ReleaseBinding to wait for, so their AgentID is
	// provisioned last; internal agents were provisioned above.
	if !isInternal {
		s.provisionAgentIdentities(ctx, ouID, projectName, req, "")
	}

	s.logger.Info("Agent created successfully", "agentName", req.Name, "ouID", ouID, "projectName", projectName, "provisioningType", req.Provisioning.Type)
	return nil
}

// initialBuildTimeout bounds an initial build trigger that runs in the background.
const initialBuildTimeout = 2 * time.Minute

// startInitialBuild triggers the agent's first build. The trigger is best-effort: a failure is logged
// and the build can be started by hand. Under CP_MANAGED identity it runs in the background, because
// it asks GitHub for the latest commit and then OpenChoreo for the build, which takes several seconds
// and, after the component, secrets and traits, pushed the create request past the edge route's 15
// seconds. The edge then cancelled the request: the build trigger and the steps after it were skipped
// and the caller got a 504 for an agent that had been created. In the background the build runs to the
// end and the request returns when the agent is created. It carries no AgentID env vars then, as none
// is ready to carry (the reconciler injects them). Under LEGACY_DIRECT the first environment's AgentID
// is provisioned inline before this call and its env vars ride on this run, so it stays inline.
func (s *agentManagerService) startInitialBuild(ctx context.Context, agentName string, trigger func(context.Context) error) {
	run := func(runCtx context.Context) {
		if err := trigger(runCtx); err != nil {
			s.logger.Warn("Failed to trigger initial build for agent, build can be triggered manually", "agentName", agentName, "error", err)
			return
		}
		s.logger.Debug("Triggered initial build for agent", "agentName", agentName)
	}
	if !s.identityManagedByControlPlane() {
		run(ctx)
		return
	}
	go func() {
		// The request's values (caller identity) stay, its cancellation does not.
		backgroundCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), initialBuildTimeout)
		defer cancel()
		run(backgroundCtx)
	}()
}

// provisionAgentIdentities starts AgentID provisioning for the agent: one Thunder
// identity per org-level environment (not just this project's deployment
// pipeline — see the AgentID architecture doc, which project-level UIs filter
// down to their own pipeline environments when displaying bindings). A Thunder
// hiccup never fails agent creation; the write-ahead + retry reconciler make it
// durable. awaitEnv, when set, is provisioned inline (see
// AgentThunderProvisioningService.ProvisionForAgent). Returns whether
// provisioning was started, false when this deployment injects no provisioning
// implementation or the environments could not be listed.
func (s *agentManagerService) provisionAgentIdentities(ctx context.Context, ouID, projectName string, req *spec.CreateAgentRequest, awaitEnv string) bool {
	if s.agentThunderProvisioning == nil {
		return false
	}
	envs, envErr := s.ocClient.ListEnvironments(ctx, ouID)
	if envErr != nil {
		s.logger.Warn("Failed to list org environments for agent thunder provisioning", "agentName", req.Name, "error", envErr)
		return false
	}
	if len(envs) == 0 {
		return false
	}
	envNames := make([]string, 0, len(envs))
	for _, e := range envs {
		envNames = append(envNames, e.Name)
	}
	ownership := models.AgentProvisioningType(req.Provisioning.Type)
	// requestedBy is captured now, synchronously, because the retry reconciler
	// may not attempt some of these bindings until minutes or hours later, long
	// after this request's own caller identity would otherwise be gone. It is
	// AMS's own audit record only — never sent to Thunder (see
	// models.AgentThunderClient.RequestedBy for why Thunder's own "owner" field
	// cannot carry this).
	var requestedBy string
	if callerClaims := jwtassertion.GetTokenClaims(ctx); callerClaims != nil {
		requestedBy = callerClaims.Sub
	}
	s.agentThunderProvisioning.ProvisionForAgent(ctx, ouID, projectName, req.Name, ownership, envNames, requestedBy, awaitEnv)
	return true
}

// firstBindingIdentityEnvVars returns the AgentID env vars for the agent's first
// environment, to be written with its first ReleaseBinding. Best-effort: nil
// when there is nothing to inject yet (external agent, provisioning still
// pending or failed) or on error, in which case the reconciler injects them
// once they are available, as it always has.
func (s *agentManagerService) firstBindingIdentityEnvVars(ctx context.Context, ouID, projectName, agentName, envName string) []client.EnvVar {
	if s.agentIdentityInjection == nil || envName == "" {
		return nil
	}
	envVars, err := s.agentIdentityInjection.EnvVarsForEnvironment(ctx, ouID, projectName, agentName, envName)
	if err != nil {
		s.logger.Warn("Failed to resolve agent identity env vars for first release binding; the reconciler will inject them",
			"agentName", agentName, "environment", envName, "error", err)
		return nil
	}
	return envVars
}

// prepareBuild creates the WorkflowRun name and provisions its clone secret when the
// component has a GitHub App source binding. The empty name is intentional when no
// provisioner is injected, and for public-repository and PAT-backed builds: the
// OpenChoreo client keeps generating the run name exactly as it did before this
// optional integration existed.
func (s *agentManagerService) prepareBuild(ctx context.Context, ouID, projectName, componentName string) (string, error) {
	if s.buildSecretProvisioner == nil {
		return "", nil
	}
	hasSource, err := s.buildSecretProvisioner.HasSource(ctx, ouID, projectName, componentName)
	if err != nil {
		return "", fmt.Errorf("failed to query GitHub App source binding: %w", err)
	}
	if !hasSource {
		return "", nil
	}
	workflowRunName := fmt.Sprintf("%s-%d", componentName, time.Now().UnixMilli())
	if err := s.buildSecretProvisioner.EnsureBuildSecret(ctx, ouID, projectName, componentName, workflowRunName); err != nil {
		return "", fmt.Errorf("failed to provision build secret for workflow run %q: %w", workflowRunName, err)
	}
	return workflowRunName, nil
}

// buildClientFor returns where a build run gets its organization-scoped build
// token from, or nil when build tokens are disabled. Nothing is issued here:
// TriggerBuild calls the source only when the run's workflow takes the token,
// so a build whose workflow does not take it keeps its previous path even while
// issuing would fail.
func (s *agentManagerService) buildClientFor(ouID string) client.BuildClientSource {
	if s.buildTokens == nil {
		return nil
	}
	return func(ctx context.Context) (*client.BuildClientParams, error) {
		return s.buildTokens.IssueBuildToken(ctx, ouID)
	}
}

// appCommitResolver returns how a build of the agent finds its commit: the
// newest commit on the repository's branch that touches the agent's app path, so
// the build is pinned to the code it builds rather than to whatever last changed
// in the repository. TriggerBuild calls it with the repository it builds from. It
// answers "" when the repository is not on GitHub or the lookup fails; the build
// then runs on the branch tip.
func (s *agentManagerService) appCommitResolver(ouID, projectName, agentName string) client.CommitResolver {
	if s.gitRepositoryService == nil {
		return nil
	}
	return func(ctx context.Context, repository models.Repository) string {
		owner, repo := utils.ParseGitHubURL(repository.Url)
		if owner == "" || repo == "" {
			return ""
		}
		commit, err := s.gitRepositoryService.GetLatestCommit(ctx, ouID, LatestCommitQuery{
			Owner:         owner,
			Repo:          repo,
			Branch:        repository.Branch,
			AppPath:       repository.AppPath,
			SecretRef:     repository.SecretRef,
			ProjectName:   projectName,
			ComponentName: agentName,
		})
		if err != nil {
			s.logger.Warn("Failed to get latest commit, building the branch tip", "agentName", agentName, "repoURL", repository.Url, "branch", repository.Branch, "appPath", repository.AppPath, "error", err)
			return ""
		}
		s.logger.Debug("Got latest commit for build", "agentName", agentName, "commitId", commit, "branch", repository.Branch, "appPath", repository.AppPath)
		return commit
	}
}

// identityEnvVars ride on this run only, so the first ReleaseBinding the build creates
// already carries them (see firstBindingIdentityEnvVars).
func (s *agentManagerService) triggerInitialBuild(ctx context.Context, ouID, projectName string, req *spec.CreateAgentRequest, identityEnvVars []client.EnvVar) error {
	workflowRunName, err := s.prepareBuild(ctx, ouID, projectName, req.Name)
	if err != nil {
		return fmt.Errorf("failed to prepare initial build: %w", err)
	}
	// Trigger build only after any deployment-specific per-run secret exists.
	build, err := s.ocClient.TriggerBuild(ctx, ouID, projectName, req.Name, "", s.appCommitResolver(ouID, projectName, req.Name), workflowRunName, client.BuildTriggerInitial, identityEnvVars, s.buildClientFor(ouID))
	if err != nil {
		return fmt.Errorf("failed to trigger initial build: agentName %s, error: %w", req.Name, err)
	}
	s.logger.Info("Agent component created and build triggered successfully", "agentName", req.Name, "ouID", ouID, "projectName", projectName, "buildName", build.Name, "commitId", build.BuildParameters.CommitID)
	return nil
}

// mergeKindWorkloadSystemEnvVars appends the system-managed env vars (proxy URL + API key secret
// ref, for every DB-backed config type) for the first environment onto the user-supplied env vars
// of a kind-sourced agent. Kind-sourced agents create their Workload CR directly, bypassing the
// build/workflow system that otherwise carries these vars into the container, so they must be
// injected into the Workload here.
//
// The resolver is consulted unconditionally and reports what the agent's configs actually are,
// rather than this deciding up front which config types are worth resolving. Enumerating the
// types here is what previously dropped the env vars of an MCP-only agent, and would drop them
// again for the next config type added.
func (s *agentManagerService) mergeKindWorkloadSystemEnvVars(
	ctx context.Context, agentName, ouID, projectName, firstEnv string, userEnvVars []client.EnvVar,
) ([]client.EnvVar, error) {
	systemEnvVars, err := s.agentConfigurationService.BuildSystemManagedEnvVarsFromConfig(ctx, agentName, ouID, projectName, firstEnv)
	if err != nil {
		return nil, fmt.Errorf("failed to build system-managed env vars: agentName %s, ouID %s, projectName %s, env %s, error: %w",
			agentName, ouID, projectName, firstEnv, err)
	}
	return append(userEnvVars, systemEnvVars...), nil
}

// createAgentLLMConfigs configures the agent's LLM providers in the pipeline's entry
// environment only.
//
// Unlike an MCP connection, this deliberately does NOT span the pipeline. createLLMConfig
// resolves the gateway the provider is deployed to per environment and rolls the whole
// configuration back when it cannot — there is no "configure it now, bind it when the
// environment is ready" path for an LLM proxy the way provisionUnconfiguredMCPEnv gives
// one for MCP. Mapping every environment here would therefore make agent creation fail
// outright whenever a higher environment has no gateway hosting the provider yet, turning
// a promotion-time prompt to configure the target into a creation-time blocker.
//
// The consequence is that promoting an agent with an LLM provider still requires the
// target environment to be configured first, and the promotion guard says so.
func (s *agentManagerService) createAgentLLMConfigs(
	ctx context.Context, ouID, projectName, firstEnv string, req *spec.CreateAgentRequest,
) error {
	for i, mc := range req.ModelConfig {
		configName := fmt.Sprintf("%s-llm-config", req.Name)
		if len(req.ModelConfig) > 1 {
			configName = fmt.Sprintf("%s-llm-config-%d", req.Name, i+1)
		}
		cfg := models.EnvProviderConfiguration{}
		if mc.Configuration != nil {
			cfg = convertConfiguration(*mc.Configuration)
		}
		createReq := models.CreateAgentModelConfigRequest{
			Name: configName,
			Type: "llm",
			EnvMappings: map[string]models.EnvModelConfigRequest{
				firstEnv: {
					ProviderName:  mc.ProviderName,
					Configuration: cfg,
				},
			},
			EnvironmentVariables: convertEnvVars(mc.EnvironmentVariables),
		}
		if _, err := s.agentConfigurationService.Create(ctx, ouID, projectName, req.Name, createReq, "system"); err != nil {
			return fmt.Errorf("failed to create LLM configuration %d: %w", i+1, err)
		}
	}
	return nil
}

// createAgentMCPConfigs binds the agent's MCP connections across EVERY environment in the
// project's deployment pipeline. An MCP connection is environment-agnostic — the same
// proxy backs every environment — so there is no reason for creation to bind only the
// entry point, and doing so left higher environments with no binding to promote into.
//
// Environments where the proxy has no endpoint yet are not skipped: createMCPConfig
// records the connection there with its variables injected empty, which is the state
// ReconcileMCPBindingsForProxy later completes once the proxy becomes deployable.
func (s *agentManagerService) createAgentMCPConfigs(
	ctx context.Context, ouID, projectName string, pipelineEnvs []string, req *spec.CreateAgentRequest,
) error {
	for i, mc := range req.McpConfig {
		configName := fmt.Sprintf("%s-mcp-config", req.Name)
		if len(req.McpConfig) > 1 {
			configName = fmt.Sprintf("%s-mcp-config-%d", req.Name, i+1)
		}
		envMappings := make(map[string]models.EnvModelConfigRequest, len(pipelineEnvs))
		for _, envName := range pipelineEnvs {
			envMappings[envName] = models.EnvModelConfigRequest{
				// createMCPConfig reads the MCP proxy handle from ProviderName.
				ProviderName: mc.ProxyName,
			}
		}
		createReq := models.CreateAgentModelConfigRequest{
			Name:                 configName,
			Type:                 models.AgentConfigTypeMCP,
			EnvMappings:          envMappings,
			EnvironmentVariables: convertEnvVars(mc.EnvironmentVariables),
			// Every pipeline environment is configured at once, so one misconfigured higher
			// environment must not roll back the whole agent; see createMCPConfig.
			DeferUnbindableMCPEnvs: true,
		}
		if _, err := s.agentConfigurationService.Create(ctx, ouID, projectName, req.Name, createReq, "system"); err != nil {
			return fmt.Errorf("failed to create MCP configuration %d: %w", i+1, err)
		}
	}
	return nil
}

// convertConfiguration maps a generated provider configuration to the model type,
// preserving guardrail policies. Replaces the per-env conversion that convertEnvMappings did.
func convertConfiguration(cfg spec.EnvProviderConfiguration) models.EnvProviderConfiguration {
	policies := make([]models.LLMPolicy, 0, len(cfg.Policies))
	for _, p := range cfg.Policies {
		paths := make([]models.LLMPolicyPath, 0, len(p.Paths))
		for _, pp := range p.Paths {
			paths = append(paths, models.LLMPolicyPath{
				Path:    pp.Path,
				Methods: pp.Methods,
				Params:  pp.Params,
			})
		}
		policies = append(policies, models.LLMPolicy{
			Name:    p.Name,
			Version: p.Version,
			Paths:   paths,
		})
	}
	return models.EnvProviderConfiguration{
		Policies:   policies,
		Resilience: utils.ConvertSpecToModelResilience(cfg.Resilience),
	}
}

func convertEnvVars(specVars []spec.EnvironmentVariableConfig) []models.EnvironmentVariableConfig {
	result := make([]models.EnvironmentVariableConfig, 0, len(specVars))
	for _, v := range specVars {
		result = append(result, models.EnvironmentVariableConfig{Name: v.Name, Key: v.Key})
	}
	return result
}

// toCreateAgentRequestWithSecrets creates a component request, handling secrets by using secretKeyRef
func (s *agentManagerService) toCreateAgentRequestWithSecrets(req *spec.CreateAgentRequest, secretReferences string) client.CreateComponentRequest {
	agentType := client.AgentTypeConfig{}
	if req.AgentType != nil {
		agentType.Type = req.AgentType.Type
		agentType.SubType = utils.StrPointerAsStr(req.AgentType.SubType, "")
	}

	var agentKindRef *client.AgentKindRef
	if req.Provisioning.AgentKind != nil {
		agentKindRef = &client.AgentKindRef{
			Name:    req.Provisioning.AgentKind.Name,
			Version: req.Provisioning.AgentKind.Version,
		}
	}

	var labels map[string]string
	if req.Labels != nil {
		labels = *req.Labels
	}

	result := client.CreateComponentRequest{
		Name:             req.Name,
		DisplayName:      req.DisplayName,
		Description:      utils.StrPointerAsStr(req.Description, ""),
		ProvisioningType: client.ProvisioningType(req.Provisioning.Type),
		AgentType:        agentType,
		Repository:       mapRepository(req.Provisioning.Repository),
		AgentKind:        agentKindRef,
		Build:            mapBuildConfig(req.Build),
		InputInterface:   mapInputInterface(req.InputInterface),
		HealthChecks:     mapHealthChecks(req.HealthChecks),
		Labels:           labels,
	}

	result.Configurations = mapConfigurationsWithSecrets(req.Configurations, secretReferences)

	return result
}

// saveSecretsAndCreateReference stores secrets via the secret management client; the
// provider stores the values and manages the associated SecretReference internally.
func (s *agentManagerService) saveSecretsAndCreateReference(
	ctx context.Context,
	location secretmanagersvc.SecretLocation,
	envVars []spec.EnvironmentVariable,
) (string, error) {
	if s.secretMgmtClient == nil {
		return "", fmt.Errorf("secret management is not initialized but secret env vars were provided")
	}

	// Collect secret data
	secretData := make(map[string]string)
	for _, env := range envVars {
		if env.GetIsSensitive() {
			secretData[env.Key] = env.GetValue()
		}
	}

	if len(secretData) == 0 {
		return "", nil
	}

	// Store secrets in KV via secretmanagersvc client
	// SecretReference creation is handled internally by the client when ocClient is configured
	kvPath, err := location.KVPath()
	if err != nil {
		return "", fmt.Errorf("invalid secret location: %w", err)
	}
	s.logger.Debug("Storing secrets in KV", "kvPath", kvPath, "secretRefName", location.SecretRefName(), "secretCount", len(secretData))
	secretRef, createErr := s.secretMgmtClient.CreateSecret(ctx, location, secretData)
	if createErr != nil {
		if errors.Is(createErr, secretmanagersvc.ErrNotManaged) {
			return "", fmt.Errorf("secret path %q is already owned by another system and cannot be overwritten; manual cleanup may be required: %w", kvPath, utils.ErrSecretPathConflict)
		}
		return "", fmt.Errorf("failed to store secrets in KV: %w", createErr)
	}

	s.logger.Info("Secrets stored and SecretReference created", "kvPath", kvPath, "secretCount", len(secretData))
	return secretRef, nil
}

// createRollbackTimeout bounds each step of a failed create's rollback.
const createRollbackTimeout = 2 * time.Minute

// createRollbackContext returns the context a failed create rolls back on. A create most
// often fails because its request context ended (the cloud edge cuts a request at ~15s,
// clients give up sooner or later), and a rollback on that context would be cancelled
// with it, leaving a half-created component and its secrets behind. WithoutCancel keeps
// the request's values (caller identity, trace IDs) and drops its cancellation; the
// timeout puts a ceiling back on.
func createRollbackContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), createRollbackTimeout)
}

// deleteComponentOnRollback deletes the component a failed create made, on a rollback context.
func (s *agentManagerService) deleteComponentOnRollback(ctx context.Context, ouID, projectName, agentName, reason string) {
	rollbackCtx, cancel := createRollbackContext(ctx)
	defer cancel()
	if err := s.ocClient.DeleteComponent(rollbackCtx, ouID, projectName, agentName); err != nil {
		s.logger.Error("Failed to rollback agent component", "agentName", agentName, "reason", reason, "error", err)
	}
}

// componentCreateClockSkew is how far the control plane's clock may run behind this
// service's when deleteComponentCreatedSince compares a Component's creation time with the
// time the create was sent.
const componentCreateClockSkew = 30 * time.Second

// deleteComponentCreatedSince deletes the component a create whose request context ended may
// still have made. The context error hides the server's answer, so the create may have
// succeeded or, if the name was already taken, been refused with a conflict. Only a Component
// created at or after createStartedAt, give or take componentCreateClockSkew, is taken as this
// create's; an older one belongs to an existing agent and is left alone.
func (s *agentManagerService) deleteComponentCreatedSince(ctx context.Context, ouID, projectName, agentName string, createStartedAt time.Time) {
	rollbackCtx, cancel := createRollbackContext(ctx)
	defer cancel()
	component, err := s.ocClient.GetComponent(rollbackCtx, ouID, projectName, agentName)
	if err != nil {
		if errors.Is(err, utils.ErrAgentNotFound) || errors.Is(err, utils.ErrNotFound) {
			s.logger.Debug("Interrupted create left no component behind", "agentName", agentName)
			return
		}
		s.logger.Warn("Failed to check for a component left by an interrupted create", "agentName", agentName, "error", err)
		return
	}
	if component.CreatedAt.Before(createStartedAt.Add(-componentCreateClockSkew)) {
		s.logger.Warn("Leaving a component that predates the interrupted create; it belongs to an existing agent",
			"agentName", agentName, "componentCreatedAt", component.CreatedAt, "createStartedAt", createStartedAt)
		return
	}
	if err := s.ocClient.DeleteComponent(rollbackCtx, ouID, projectName, agentName); err != nil {
		s.logger.Error("Failed to delete the component left by an interrupted create", "agentName", agentName, "error", err)
	}
}

// cleanupSecretsOnRollback deletes a secret a failed create stored, on a rollback context.
// This is a best-effort cleanup - errors are logged but not returned since we're already handling a failure.
func (s *agentManagerService) cleanupSecretsOnRollback(ctx context.Context, location secretmanagersvc.SecretLocation) {
	if s.secretMgmtClient != nil {
		rollbackCtx, cancel := createRollbackContext(ctx)
		defer cancel()
		kvPath, _ := location.KVPath()
		if err := s.secretMgmtClient.DeleteSecret(rollbackCtx, location, location.SecretRefName()); err != nil {
			s.logger.Warn("Failed to cleanup secrets during rollback", "kvPath", kvPath, "error", err)
		} else {
			s.logger.Debug("Cleaned up secrets during rollback", "kvPath", kvPath)
		}
	}
}

func (s *agentManagerService) UpdateAgentBasicInfo(ctx context.Context, ouID string, projectName string, agentName string, req *spec.UpdateAgentBasicInfoRequest) (*models.AgentResponse, error) {
	s.logger.Info("Updating agent basic info", "agentName", agentName, "ouID", ouID, "projectName", projectName)

	// Validate organization exists
	_, err := s.ocClient.GetOrganization(ctx, ouID)
	if err != nil {
		s.logger.Error("Failed to find organization", "ouID", ouID, "error", err)
		return nil, translateOrgError(err)
	}

	// Validate project exists
	_, err = s.ocClient.GetProject(ctx, ouID, projectName)
	if err != nil {
		s.logger.Error("Failed to find project", "projectName", projectName, "org", ouID, "error", err)
		return nil, translateProjectError(err)
	}

	// Fetch existing agent to validate it exists
	_, err = s.ocClient.GetComponent(ctx, ouID, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to fetch existing agent", "agentName", agentName, "ouID", ouID, "projectName", projectName, "error", err)
		return nil, translateAgentError(err)
	}
	// Update agent basic info in OpenChoreo. Labels: nil means "leave
	// unchanged", a non-nil (possibly empty) map replaces the user-label set
	// while system-managed labels are preserved (see UpdateComponentBasicInfo).
	updateReq := client.UpdateComponentBasicInfoRequest{
		DisplayName: req.DisplayName,
		Description: req.Description,
		Labels:      req.Labels,
	}
	if err := s.ocClient.UpdateComponentBasicInfo(ctx, ouID, projectName, agentName, updateReq); err != nil {
		s.logger.Error("Failed to update agent meta data in OpenChoreo", "agentName", agentName, "ouID", ouID, "projectName", projectName, "error", err)
		return nil, fmt.Errorf("failed to update agent basic info: %w", err)
	}

	// Fetch agent to return current state (labels come pre-populated from
	// the component's own metadata).
	updatedAgent, err := s.ocClient.GetComponent(ctx, ouID, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to fetch agent", "agentName", agentName, "ouID", ouID, "projectName", projectName, "error", err)
		return nil, translateAgentError(err)
	}

	s.logger.Info("Agent basic info update called", "agentName", agentName, "ouID", ouID, "projectName", projectName)
	return updatedAgent, nil
}

func (s *agentManagerService) UpdateAgentBuildParameters(ctx context.Context, ouID string, projectName string, agentName string, req *spec.UpdateAgentBuildParametersRequest) (*models.AgentResponse, error) {
	s.logger.Info("Updating agent build parameters", "agentName", agentName, "ouID", ouID, "projectName", projectName)

	// Validate organization exists
	_, err := s.ocClient.GetOrganization(ctx, ouID)
	if err != nil {
		s.logger.Error("Failed to find organization", "ouID", ouID, "error", err)
		return nil, translateOrgError(err)
	}

	// Validate project exists
	_, err = s.ocClient.GetProject(ctx, ouID, projectName)
	if err != nil {
		s.logger.Error("Failed to find project", "projectName", projectName, "org", ouID, "error", err)
		return nil, translateProjectError(err)
	}

	// Validate git secret exists if specified.
	if requiresGitSecretValidation(req.Provisioning.Repository) {
		if err := s.validateGitSecretExists(ctx, ouID, req.Provisioning.Repository.GetSecretRef()); err != nil {
			return nil, err
		}
	}

	// Fetch existing agent to validate immutable fields
	existingAgent, err := s.ocClient.GetComponent(ctx, ouID, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to fetch existing agent", "agentName", agentName, "ouID", ouID, "projectName", projectName, "error", err)
		return nil, translateAgentError(err)
	}

	// Check immutable fields - agentType cannot be changed if provided
	if req.AgentType.Type != existingAgent.Type.Type {
		s.logger.Error("Cannot change agent type", "existingType", existingAgent.Type.Type, "requestedType", req.AgentType.Type)
		return nil, fmt.Errorf("%w: agent type cannot be changed", utils.ErrImmutableFieldChange)
	}

	// Check immutable fields - an agent cannot cross the A2A boundary. An A2A
	// agent provisions without the api-configuration trait and is published to
	// the gateway as a kind: Agent, so turning one into a REST agent (or the
	// reverse) would leave the deployed shape and the recorded subtype apart.
	// Switching between chat-api and custom-api stays allowed: both are REST.
	if req.AgentType.SubType == nil {
		req.AgentType.SubType = &existingAgent.Type.SubType // the update rewrites the label, so keep it
	}
	requestedSubType := *req.AgentType.SubType
	if utils.IsA2AAgentSubType(requestedSubType) != utils.IsA2AAgentSubType(existingAgent.Type.SubType) {
		s.logger.Error("Cannot change agent sub type across the A2A boundary", "existingSubType", existingAgent.Type.SubType, "requestedSubType", requestedSubType)
		return nil, fmt.Errorf("%w: agent sub type cannot be changed between an A2A agent and a REST agent", utils.ErrImmutableFieldChange)
	}

	// Check immutable fields - provisioning type cannot be changed if provided
	if req.Provisioning.Type != existingAgent.Provisioning.Type {
		s.logger.Error("Cannot change provisioning type", "existingType", existingAgent.Provisioning.Type, "requestedType", req.Provisioning.Type)
		return nil, fmt.Errorf("%w: provisioning type cannot be changed", utils.ErrImmutableFieldChange)
	}

	// Re-validate the python/instrumentation pair. The build params
	// payload can flip the agent's Python version, and optionally
	// override its pinned instrumentation, either of which would
	// otherwise leave the deploy pointing at an init-container image
	// tag that doesn't exist. The check is skipped when neither path
	// will inject an init-container: no explicit pin in the request
	// AND auto-instrumentation is off on the agent's effective config.
	// Mirrors the gate in CreateAgent.
	if py := buildpackPythonVersion(&req.Build); py != "" {
		var requestedVersion *string
		if req.Configurations != nil {
			requestedVersion = req.Configurations.InstrumentationVersion.Get()
			if requestedVersion != nil {
				if err := s.validateInstrumentationVersion(*requestedVersion); err != nil {
					return nil, err
				}
			}
		}
		// Resolve effective auto-instrumentation: request override if
		// provided, otherwise the persisted value on the agent.
		var autoInstr bool
		if req.Configurations != nil && req.Configurations.EnableAutoInstrumentation != nil {
			autoInstr = *req.Configurations.EnableAutoInstrumentation
		} else {
			persisted, lookupErr := s.lookupAgentAutoInstrumentation(ctx, ouID, projectName, agentName)
			if lookupErr != nil {
				return nil, lookupErr
			}
			autoInstr = persisted
		}
		if requestedVersion != nil || autoInstr {
			// No new pin: validate against the agent's currently-pinned
			// version (or the platform default if none).
			if requestedVersion == nil {
				pinned, lookupErr := s.lookupAgentInstrumentationVersion(ctx, ouID, projectName, agentName)
				switch {
				case errors.Is(lookupErr, ErrInstrumentationVersionNotPinned):
					// Leave nil; helper resolves to catalog default.
				case lookupErr != nil:
					return nil, lookupErr
				default:
					requestedVersion = pinned
				}
			}
			if err := s.validateEffectivePythonInstrumentationPair(py, requestedVersion); err != nil {
				return nil, err
			}
		}
	}

	// Update agent build parameters in OpenChoreo
	updateReq := buildUpdateBuildParametersRequest(req)
	if err := s.ocClient.UpdateComponentBuildParameters(ctx, ouID, projectName, agentName, updateReq); err != nil {
		s.logger.Error("Failed to update agent build parameters in OpenChoreo", "agentName", agentName, "ouID", ouID, "projectName", projectName, "error", err)
		return nil, fmt.Errorf("failed to update agent build parameters: %w", err)
	}

	// Fetch agent to return current state
	updatedAgent, err := s.ocClient.GetComponent(ctx, ouID, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to fetch agent", "agentName", agentName, "ouID", ouID, "projectName", projectName, "error", err)
		return nil, translateAgentError(err)
	}

	s.logger.Info("Agent build parameters updated successfully", "agentName", agentName, "ouID", ouID, "projectName", projectName)
	return updatedAgent, nil
}

func (s *agentManagerService) GetAgentResourceConfigs(ctx context.Context, ouID string, projectName string, agentName string, environment string) (*spec.AgentResourceConfigsResponse, error) {
	s.logger.Info("Getting agent resource configurations", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", environment)

	// Validate organization exists
	_, err := s.ocClient.GetOrganization(ctx, ouID)
	if err != nil {
		s.logger.Error("Failed to find organization", "ouID", ouID, "error", err)
		return nil, translateOrgError(err)
	}

	// Validate project exists
	_, err = s.ocClient.GetProject(ctx, ouID, projectName)
	if err != nil {
		s.logger.Error("Failed to find project", "projectName", projectName, "org", ouID, "error", err)
		return nil, translateProjectError(err)
	}

	// Validate agent exists
	_, err = s.ocClient.GetComponent(ctx, ouID, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to fetch agent", "agentName", agentName, "ouID", ouID, "projectName", projectName, "error", err)
		return nil, translateAgentError(err)
	}

	_, err = s.ocClient.GetEnvironment(ctx, ouID, environment)
	if err != nil {
		s.logger.Error("Failed to validate environment", "environment", environment, "ouID", ouID, "error", err)
		return nil, translateEnvironmentError(err)
	}

	// Fetch resource configurations from OpenChoreo
	configs, err := s.ocClient.GetEnvResourceConfigs(ctx, ouID, projectName, agentName, environment)
	if err != nil {
		s.logger.Error("Failed to fetch agent resource configurations", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", environment, "error", err)
		return nil, fmt.Errorf("failed to get agent resource configurations: %w", err)
	}

	// Convert client response to spec response
	response := buildResourceConfigsResponse(configs)

	s.logger.Info("Fetched agent resource configurations successfully", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", environment)
	return response, nil
}

func (s *agentManagerService) UpdateAgentResourceConfigs(ctx context.Context, ouID string, projectName string, agentName string, environment string, req *spec.UpdateAgentResourceConfigsRequest) (*spec.AgentResourceConfigsResponse, error) {
	s.logger.Info("Updating agent resource configurations", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", environment)

	// Validate organization exists
	_, err := s.ocClient.GetOrganization(ctx, ouID)
	if err != nil {
		s.logger.Error("Failed to find organization", "ouID", ouID, "error", err)
		return nil, translateOrgError(err)
	}

	// Validate project exists
	_, err = s.ocClient.GetProject(ctx, ouID, projectName)
	if err != nil {
		s.logger.Error("Failed to find project", "projectName", projectName, "org", ouID, "error", err)
		return nil, translateProjectError(err)
	}

	// Fetch existing agent to validate it exists
	_, err = s.ocClient.GetComponent(ctx, ouID, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to fetch existing agent", "agentName", agentName, "ouID", ouID, "projectName", projectName, "error", err)
		return nil, translateAgentError(err)
	}

	// Validate environment (required)
	_, err = s.ocClient.GetEnvironment(ctx, ouID, environment)
	if err != nil {
		s.logger.Error("Failed to validate environment", "environment", environment, "ouID", ouID, "error", err)
		return nil, translateEnvironmentError(err)
	}

	// Fetch the agent's current effective resource configuration so a partial update
	// (e.g. requests-only, leaving limits untouched) can be validated against whatever
	// stays in effect for the side it didn't touch.
	currentConfigs, err := s.GetAgentResourceConfigs(ctx, ouID, projectName, agentName, environment)
	if err != nil {
		s.logger.Error("Failed to fetch current agent resource configurations", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", environment, "error", err)
		return nil, fmt.Errorf("failed to get current agent resource configurations: %w", err)
	}
	if err := utils.ValidateResourceRequestsWithinLimits(req.Resources, currentConfigs.Resources); err != nil {
		s.logger.Error("Rejected agent resource configuration update", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", environment, "error", err)
		return nil, err
	}

	// Update agent resource configurations in OpenChoreo
	updateReq := buildUpdateResourceConfigsRequest(req)
	if err := s.ocClient.UpdateEnvResourceConfigs(ctx, ouID, projectName, agentName, environment, updateReq); err != nil {
		s.logger.Error("Failed to update agent resource configurations in OpenChoreo", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", environment, "error", err)
		return nil, fmt.Errorf("failed to update agent resource configurations: %w", err)
	}

	// Fetch updated resource configurations to return
	updatedConfigs, err := s.GetAgentResourceConfigs(ctx, ouID, projectName, agentName, environment)
	if err != nil {
		s.logger.Error("Failed to fetch updated resource configurations", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", environment, "error", err)
		return nil, fmt.Errorf("failed to get agent resource configurations: %w", err)
	}

	s.logger.Info("Agent resource configurations updated successfully", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", environment)
	return updatedConfigs, nil
}

// buildUpdateResourceConfigsRequest converts spec request to client request
func buildUpdateResourceConfigsRequest(req *spec.UpdateAgentResourceConfigsRequest) client.UpdateComponentResourceConfigsRequest {
	updateReq := client.UpdateComponentResourceConfigsRequest{}

	// Check if autoscaling is enabled
	autoscalingEnabled := req.AutoScaling.Enabled != nil && *req.AutoScaling.Enabled

	// Only set replicas when autoscaling is disabled (static scaling)
	// When autoscaling is enabled, HPA manages replicas
	if !autoscalingEnabled {
		updateReq.Replicas = &req.Replicas
	}

	updateReq.Resources = &client.ResourceConfig{}

	if req.Resources.Requests != nil {
		updateReq.Resources.Requests = &client.ResourceRequests{
			CPU:    utils.StrPointerAsStr(req.Resources.Requests.Cpu, ""),
			Memory: utils.StrPointerAsStr(req.Resources.Requests.Memory, ""),
		}
	}

	if req.Resources.Limits != nil {
		updateReq.Resources.Limits = &client.ResourceLimits{
			CPU:    utils.StrPointerAsStr(req.Resources.Limits.Cpu, ""),
			Memory: utils.StrPointerAsStr(req.Resources.Limits.Memory, ""),
		}
	}

	updateReq.AutoScaling = convertSpecAutoScalingConfigToClient(&req.AutoScaling)

	return updateReq
}

// convertSpecAutoScalingConfigToClient converts spec AutoScalingConfig to client AutoScalingConfig
func convertSpecAutoScalingConfigToClient(specConfig *spec.AutoScalingConfig) *client.AutoScalingConfig {
	if specConfig == nil {
		return nil
	}
	return &client.AutoScalingConfig{
		Enabled:     specConfig.Enabled,
		MinReplicas: specConfig.MinReplicas,
		MaxReplicas: specConfig.MaxReplicas,
	}
}

// buildResourceConfigsResponse converts client response to spec response
func buildResourceConfigsResponse(clientResp *client.ComponentResourceConfigsResponse) *spec.AgentResourceConfigsResponse {
	response := &spec.AgentResourceConfigsResponse{}

	if clientResp.Replicas != nil {
		response.Replicas = clientResp.Replicas
	}

	if clientResp.Resources != nil {
		response.Resources = convertClientResourceConfigToSpec(clientResp.Resources)
	}

	if clientResp.AutoScaling != nil {
		response.AutoScaling = convertClientAutoScalingConfigToSpec(clientResp.AutoScaling)
	}

	return response
}

// convertClientAutoScalingConfigToSpec converts client AutoScalingConfig to spec AutoScalingConfig
func convertClientAutoScalingConfigToSpec(clientConfig *client.AutoScalingConfig) *spec.AutoScalingConfig {
	if clientConfig == nil {
		return nil
	}
	return &spec.AutoScalingConfig{
		Enabled:     clientConfig.Enabled,
		MinReplicas: clientConfig.MinReplicas,
		MaxReplicas: clientConfig.MaxReplicas,
	}
}

// convertClientResourceConfigToSpec converts client ResourceConfig to spec ResourceConfig
func convertClientResourceConfigToSpec(clientConfig *client.ResourceConfig) *spec.ResourceConfig {
	if clientConfig == nil {
		return nil
	}

	specConfig := &spec.ResourceConfig{}

	if clientConfig.Requests != nil {
		requests := &spec.ResourceRequests{}
		if clientConfig.Requests.CPU != "" {
			cpu := clientConfig.Requests.CPU
			requests.Cpu = &cpu
		}
		if clientConfig.Requests.Memory != "" {
			memory := clientConfig.Requests.Memory
			requests.Memory = &memory
		}
		specConfig.Requests = requests
	}

	if clientConfig.Limits != nil {
		limits := &spec.ResourceLimits{}
		if clientConfig.Limits.CPU != "" {
			cpu := clientConfig.Limits.CPU
			limits.Cpu = &cpu
		}
		if clientConfig.Limits.Memory != "" {
			memory := clientConfig.Limits.Memory
			limits.Memory = &memory
		}
		specConfig.Limits = limits
	}

	return specConfig
}

// buildUpdateBuildParametersRequest converts spec request to client request
func buildUpdateBuildParametersRequest(req *spec.UpdateAgentBuildParametersRequest) client.UpdateComponentBuildParametersRequest {
	subType := ""
	if req.AgentType.SubType != nil {
		subType = *req.AgentType.SubType
	}
	return client.UpdateComponentBuildParametersRequest{
		Repository:     mapRepository(req.Provisioning.Repository),
		Build:          mapBuildConfig(&req.Build),
		InputInterface: mapInputInterface(&req.InputInterface),
		HealthChecks:   mapHealthChecks(req.HealthChecks),
		ImageScan:      mapImageScan(req.ImageScan),
		AgentType: client.AgentTypeConfig{
			Type:    req.AgentType.Type,
			SubType: subType,
		},
	}
}

func (s *agentManagerService) GenerateName(ctx context.Context, ouID string, payload spec.ResourceNameRequest) (string, error) {
	s.logger.Info("Generating resource name", "resourceType", payload.ResourceType, "displayName", payload.DisplayName, "ouID", ouID)
	// Validate organization exists
	org, err := s.ocClient.GetOrganization(ctx, ouID)
	if err != nil {
		s.logger.Error("Failed to find organization", "ouID", ouID, "error", err)
		return "", translateOrgError(err)
	}

	// Generate candidate name from display name
	candidateName := utils.GenerateCandidateName(payload.DisplayName)
	s.logger.Debug("Generated candidate name", "candidateName", candidateName, "displayName", payload.DisplayName)

	if payload.ResourceType == string(utils.ResourceTypeAgent) {
		projectName := utils.StrPointerAsStr(payload.ProjectName, "")
		// Validates the project name by checking its existence
		project, err := s.ocClient.GetProject(ctx, ouID, projectName)
		if err != nil {
			s.logger.Error("Failed to find project", "projectName", projectName, "org", ouID, "error", err)
			return "", translateProjectError(err)
		}

		// Check if candidate name is available
		exists, err := s.ocClient.ComponentExists(ctx, org.Name, project.Name, candidateName)
		if err != nil {
			return "", fmt.Errorf("failed to check agent existence: %w", err)
		}
		if !exists {
			return candidateName, nil
		}

		// Name is taken, generate unique name with suffix
		uniqueName, err := s.generateUniqueAgentName(ctx, org.Name, project.Name, candidateName)
		if err != nil {
			s.logger.Error("Failed to generate unique agent name", "baseName", candidateName, "ouID", org.Name, "projectName", project.Name, "error", err)
			return "", fmt.Errorf("failed to generate unique agent name: %w", err)
		}
		s.logger.Info("Generated unique agent name", "agentName", uniqueName, "ouID", ouID, "projectName", projectName)
		return uniqueName, nil
	}
	if payload.ResourceType == string(utils.ResourceTypeProject) {
		// Check if candidate name is available
		_, err = s.ocClient.GetProject(ctx, org.Name, candidateName)
		if err != nil && errors.Is(translateProjectError(err), utils.ErrProjectNotFound) {
			// Name is available, return it
			s.logger.Info("Generated unique project name", "projectName", candidateName, "ouID", ouID)
			return candidateName, nil
		}
		if err != nil {
			s.logger.Error("Failed to check project name availability", "name", candidateName, "ouID", org.Name, "error", err)
			return "", fmt.Errorf("failed to check project name availability: %w", err)
		}
		// Name is taken, generate unique name with suffix
		uniqueName, err := s.generateUniqueProjectName(ctx, org.Name, candidateName)
		if err != nil {
			s.logger.Error("Failed to generate unique project name", "baseName", candidateName, "ouID", org.Name, "error", err)
			return "", fmt.Errorf("failed to generate unique project name: %w", err)
		}
		s.logger.Info("Generated unique project name", "projectName", uniqueName, "ouID", ouID)
		return uniqueName, nil
	}
	if payload.ResourceType == string(utils.ResourceTypeEnvironment) {
		// Env names are bounded tighter than other resources so the gateway runtime
		// Service name fits within k8s's 63-char metadata.name limit.
		maxEnvLen := utils.MaxEnvNameLength(org.Name)
		if len(candidateName) > maxEnvLen {
			candidateName = strings.TrimRight(candidateName[:maxEnvLen], "-")
		}
		// Check if candidate name is available
		_, err = s.ocClient.GetEnvironment(ctx, org.Name, candidateName)
		if err != nil && errors.Is(translateEnvironmentError(err), utils.ErrEnvironmentNotFound) {
			// Name is available, return it
			s.logger.Info("Generated unique env name", "envName", candidateName, "ouID", ouID)
			return candidateName, nil
		}
		if err != nil {
			s.logger.Error("Failed to check env name availability", "name", candidateName, "ouID", org.Name, "error", err)
			return "", fmt.Errorf("failed to check env name availability: %w", err)
		}
		// Name is taken, generate unique name with suffix
		uniqueName, err := s.generateUniqueEnvName(ctx, ouID, org.Name, candidateName)
		if err != nil {
			s.logger.Error("Failed to generate unique env name", "baseName", candidateName, "ouID", org.Name, "error", err)
			return "", fmt.Errorf("failed to generate unique env name: %w", err)
		}
		s.logger.Info("Generated unique env name", "envName", uniqueName, "ouID", ouID)
		return uniqueName, nil

	}
	return "", errors.New("invalid resource type for name generation")
}

// generateUniqueProjectName creates a unique name by appending a random suffix
func (s *agentManagerService) generateUniqueProjectName(ctx context.Context, ouID string, baseName string) (string, error) {
	// Create a name availability checker function that uses the project repository
	nameChecker := func(name string) (bool, error) {
		_, err := s.ocClient.GetProject(ctx, ouID, name)
		if err != nil && errors.Is(translateProjectError(err), utils.ErrProjectNotFound) {
			// Name is available
			return true, nil
		}
		if err != nil {
			s.logger.Error("Failed to check project name availability", "name", name, "ouID", ouID, "error", err)
			return false, fmt.Errorf("failed to check project name availability: %w", err)
		}
		// Name is taken
		return false, nil
	}

	// Use the common unique name generation logic from utils
	uniqueName, err := utils.GenerateUniqueNameWithSuffix(baseName, nameChecker)
	if err != nil {
		s.logger.Error("Failed to generate unique project name", "baseName", baseName, "ouID", ouID, "error", err)
		return "", fmt.Errorf("failed to generate unique project name: %w", err)
	}

	return uniqueName, nil
}

// generateUniqueEnvName creates a unique name by appending a random suffix
func (s *agentManagerService) generateUniqueEnvName(ctx context.Context, ouID string, orgName string, baseName string) (string, error) {
	// Bound the base so the resulting "<base>-XX" stays within the per-org env-name
	// limit (which keeps the gateway runtime Service name ≤ 63 chars).
	maxBaseLen := utils.MaxEnvNameLength(orgName) - utils.RandomSuffixLength - 1 // 1 for hyphen
	if maxBaseLen < 1 {
		maxBaseLen = 1
	}
	if len(baseName) > maxBaseLen {
		baseName = strings.TrimRight(baseName[:maxBaseLen], "-")
	}

	// Create a name availability checker function that uses the project repository
	nameChecker := func(name string) (bool, error) {
		_, err := s.ocClient.GetEnvironment(ctx, ouID, name)
		if err != nil && errors.Is(translateEnvironmentError(err), utils.ErrEnvironmentNotFound) {
			// Name is available
			return true, nil
		}
		if err != nil {
			s.logger.Error("Failed to check env name availability", "name", name, "ouID", ouID, "error", err)
			return false, fmt.Errorf("failed to check env name availability: %w", err)
		}
		// Name is taken
		return false, nil
	}

	// Use the common unique name generation logic from utils
	uniqueName, err := utils.GenerateUniqueNameWithSuffix(baseName, nameChecker)
	if err != nil {
		s.logger.Error("Failed to generate unique env name", "baseName", baseName, "ouID", ouID, "error", err)
		return "", fmt.Errorf("failed to generate unique env name: %w", err)
	}

	return uniqueName, nil
}

// generateUniqueAgentName creates a unique name by appending a random suffix
func (s *agentManagerService) generateUniqueAgentName(ctx context.Context, ouID string, projectName string, baseName string) (string, error) {
	// Create a name availability checker function that uses the agent repository
	nameChecker := func(name string) (bool, error) {
		exists, err := s.ocClient.ComponentExists(ctx, ouID, projectName, name)
		if err != nil {
			return false, fmt.Errorf("failed to check agent name availability: %w", err)
		}
		if !exists {
			// Name is available
			return true, nil
		}
		// Name is taken
		return false, nil
	}

	// Use the common unique name generation logic from utils
	uniqueName, err := utils.GenerateUniqueNameWithSuffix(baseName, nameChecker)
	if err != nil {
		return "", fmt.Errorf("failed to generate unique agent name: %w", err)
	}

	return uniqueName, nil
}

// DeleteAgent deletes an agent's component and everything Agent Manager created for it: its
// secrets, LLM/MCP configurations, AgentID bindings, GitHub App source binding, configuration
// rows, API artifacts and monitors. The component delete is the commit point: a failure before
// it leaves the agent intact, and cleanup after it is best-effort, so deleting the agent again
// retries what was left. An agent that is the source of an agent kind cannot be deleted.
func (s *agentManagerService) DeleteAgent(ctx context.Context, ouID string, projectName string, agentName string) ([]AgentDeleteWarning, error) {
	var warnings []AgentDeleteWarning
	if err := s.deleteAgent(ctx, ouID, projectName, agentName, &warnings); err != nil {
		return nil, err
	}
	return warnings, nil
}

func (s *agentManagerService) deleteAgent(ctx context.Context, ouID string, projectName string, agentName string, warnings *[]AgentDeleteWarning) error {
	s.logger.Info("Deleting agent", "agentName", agentName, "ouID", ouID, "projectName", projectName)
	// Validate organization exists
	_, err := s.ocClient.GetOrganization(ctx, ouID)
	if err != nil {
		s.logger.Error("Failed to find organization", "ouID", ouID, "error", err)
		return translateOrgError(err)
	}
	// Validate project exists
	_, err = s.ocClient.GetProject(ctx, ouID, projectName)
	if err != nil {
		s.logger.Error("Failed to find project", "projectName", projectName, "ouID", ouID, "error", err)
		return translateProjectError(err)
	}

	// Refuse to delete an agent that is still the source of an agent kind —
	// deleting it would leave the kind unable to create new instances.
	isKindSource, err := s.agentKindService.HasKindsSourcedFrom(ctx, ouID, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to check agent kinds sourced from agent", "agentName", agentName, "error", err)
		return err
	}
	if isKindSource {
		return utils.ErrAgentIsKindSource
	}

	// Read the secret references the agent's Component, ReleaseBindings and Workload hold
	// while they still exist; the secrets themselves are deleted only once the component
	// delete below is confirmed, so a failed delete leaves a working agent behind.
	secretRefNames, err := s.ocClient.GetWorkloadSecretRefNames(ctx, ouID, projectName, agentName)
	if err != nil {
		// deleteAgentSecrets still removes the secrets at their known locations.
		s.logger.Warn("Failed to get agent secret references", "agentName", agentName, "error", err)
	}

	// Resolve agent type before component deletion so LLM config cleanup does not need
	// to call GetComponent after the component is gone.
	isExternalAgent := false
	isA2AAgent := false
	ownsBuildImages := false
	agentComp, compErr := s.ocClient.GetComponent(ctx, ouID, projectName, agentName)
	if compErr != nil {
		s.logger.Warn("Failed to determine agent type before deletion; treating it as internal, without build image cleanup",
			"agentName", agentName, "error", compErr)
	} else {
		isExternalAgent = isExternalProvisioned(agentComp)
		isA2AAgent = a2aCapable(agentComp)
		ownsBuildImages = agentComp.Provisioning.Type == string(utils.InternalAgent) &&
			agentComp.KindName == "" && agentComp.HasBuildWorkflow
	}

	// Recheck immediately before the actual delete call (the commit point) rather
	// than relying solely on the check above. This is a deliberate, narrow
	// mitigation for the gap between that check and this call — not a full fix:
	// a kind could in theory still be published in the moment between this
	// recheck and DeleteComponent below. Closing that completely would mean
	// holding a DB transaction open across the OpenChoreo/secret-manager calls
	// above, which is a worse trade than the (now millisecond-scale, two-admins-
	// racing-the-same-agent) risk it would prevent. publishVersion independently
	// verifies the source agent still exists before ever creating a kind, which
	// is what actually closes the common (non-racing) case of this gap.
	isKindSource, err = s.agentKindService.HasKindsSourcedFrom(ctx, ouID, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to recheck agent kinds sourced from agent", "agentName", agentName, "error", err)
		return err
	}
	if isKindSource {
		return utils.ErrAgentIsKindSource
	}

	// Step 5: Delete agent component in OpenChoreo — this is the commit point.
	// LLM config cleanup happens after a confirmed DeleteComponent so a transient OC
	// failure leaves the system fully intact and the delete can be retried cleanly.
	s.logger.Debug("Deleting oc agent", "agentName", agentName, "ouID", ouID, "projectName", projectName)

	// From here the delete runs to completion even if the caller stops waiting. The AgentID
	// cleanup below can queue behind an in-flight provisioning attempt on the identity lock and
	// then spend most of a minute on identity platform calls, so a client or edge that gives up
	// first (a 30s HTTP client, the gateway's upstream cut) would otherwise cancel it halfway and
	// leave the agent behind, with nothing left to retry it.
	ctx, cancelDelete := detachedDeleteContext(ctx)
	defer cancelDelete()

	// Deletion is irreversible and cascades into configs, identities and
	// monitors, so it is refused when it cannot be recorded.
	deleteAttempt, auditErr := audit.Begin(
		ctx, audit.ActionAgentDelete,
		audit.Org(ouID),
		audit.ResourceNamed(audit.ResourceAgent, agentName, agentName),
		audit.Project(projectName),
		audit.Detail("agentName", agentName),
	)
	if auditErr != nil {
		s.logger.Error("Refusing to delete agent: audit record could not be written",
			"agentName", agentName, "error", auditErr)
		return auditErr
	}

	identityCleanupHandled := false
	var outsidePipeline []string
	if cleanup, ok := s.agentThunderProvisioning.(ProjectAgentIdentityCleanup); ok {
		identityCleanupHandled, outsidePipeline, err = cleanup.DeleteAgentWithIdentityCleanup(ctx, ouID, projectName, agentName, func(deleteCtx context.Context) error {
			deleteErr := s.ocClient.DeleteComponent(deleteCtx, ouID, projectName, agentName)
			if errors.Is(translateAgentError(deleteErr), utils.ErrAgentNotFound) {
				return nil
			}
			return deleteErr
		})
	}
	if !identityCleanupHandled && err == nil {
		err = s.ocClient.DeleteComponent(ctx, ouID, projectName, agentName)
	}
	deleteAttempt.Complete(ctx, err)
	if err == nil && len(outsidePipeline) > 0 {
		s.logger.Warn("Agent deleted; AgentID may remain outside the project pipeline", "ouID", ouID,
			"projectName", projectName, "agentName", agentName, "environments", outsidePipeline)
		*warnings = append(*warnings, outsidePipelineWarning(outsidePipeline))
	}
	if identityCleanupHandled && err != nil {
		if errors.Is(err, utils.ErrConflict) {
			return err
		}
		s.logger.Error("CP-managed agent deletion incomplete; retry deletion", "ouID", ouID,
			"projectName", projectName, "agentName", agentName, "error", err)
		return fmt.Errorf("%w: AgentID cleanup or agent deletion did not complete; retry deletion", utils.ErrServiceUnavailable)
	}
	if err != nil {
		translatedErr := translateAgentError(err)
		if errors.Is(translatedErr, utils.ErrAgentNotFound) {
			s.logger.Warn("Agent not found during deletion, delete is idempotent", "agentName", agentName, "ouID", ouID, "projectName", projectName)
			// Retry cleanup only when this request still has positive ownership evidence.
			s.cleanupAgentImagesAsync(ctx, ouID, projectName, agentName, ownsBuildImages)
			s.cleanupGitHubAppSource(ctx, ouID, projectName, agentName)
			// A previous delete, or a create rollback, may have removed the component
			// without its secrets.
			s.deleteAgentSecretsDetached(ctx, ouID, projectName, agentName, secretRefNames)
			// The component is already gone but a previous partially-completed delete may
			// have left agent_configurations rows behind, each still holding a live LLM
			// proxy credential, so run the same revocation cleanup here.
			go func() {
				cleanupCtx, cancel := detachedCleanupContext(ctx)
				defer cancel()
				s.deleteAgentLLMConfigurations(cleanupCtx, ouID, projectName, agentName, isExternalAgent)
			}()
			if configErr := s.agentConfigRepo.DeleteAllByAgent(ctx, ouID, projectName, agentName); configErr != nil {
				s.logger.Warn("Failed to delete agent configs from database", "agentName", agentName, "error", configErr)
			}
			// A previous delete may have stopped before unlinking.
			s.unlinkShadowFindings(ctx, ouID, projectName, agentName)
			artifactErr := s.deleteAgentAPIArtifact(ctx, ouID, projectName, agentName, isA2AAgent)
			if s.agentThunderProvisioning != nil && !identityCleanupHandled {
				go s.agentThunderProvisioning.DeleteAllBindings(context.WithoutCancel(ctx), ouID, projectName, agentName)
			}
			s.cleanupAgentMonitors(ctx, ouID, projectName, agentName)
			return artifactErr
		}
		s.logger.Error("Failed to delete oc agent", "agentName", agentName, "error", err)
		return translatedErr
	}

	// First, while OpenChoreo may still hold the component's Workload.
	s.cleanupAgentImagesAsync(ctx, ouID, projectName, agentName, ownsBuildImages)

	// Component confirmed deleted — clean up LLM proxy resources and DB records in the
	// background, on a context that outlives the request but is still bounded
	// (see detachedCleanupContext).
	go func() {
		cleanupCtx, cancel := detachedCleanupContext(ctx)
		defer cancel()
		s.deleteAgentLLMConfigurations(cleanupCtx, ouID, projectName, agentName, isExternalAgent)
	}()
	if s.agentThunderProvisioning != nil && !identityCleanupHandled {
		go s.agentThunderProvisioning.DeleteAllBindings(context.WithoutCancel(ctx), ouID, projectName, agentName)
	}
	s.cleanupGitHubAppSource(ctx, ouID, projectName, agentName)
	s.deleteAgentSecretsDetached(ctx, ouID, projectName, agentName, secretRefNames)

	// Cleanup agent_configs (per-environment instrumentation, CORS and security settings).
	// Unrelated to the LLM proxy records the goroutine above revokes, so it does not wait
	// on them: leaving these rows behind would let a same-named agent inherit them.
	if configErr := s.agentConfigRepo.DeleteAllByAgent(ctx, ouID, projectName, agentName); configErr != nil {
		s.logger.Warn("Failed to delete agent configs from database", "agentName", agentName, "error", configErr)
		// Don't fail the deletion - configs will be orphaned but harmless
	}

	// Discovery findings onboarded as this agent are unmanaged again.
	s.unlinkShadowFindings(ctx, ouID, projectName, agentName)

	// Cleanup env-scoped API artifact record.
	artifactErr := s.deleteAgentAPIArtifact(ctx, ouID, projectName, agentName, isA2AAgent)

	// Cleanup monitors owned by this agent so they are not orphaned after deletion.
	s.cleanupAgentMonitors(ctx, ouID, projectName, agentName)

	s.logger.Debug("Agent deleted from OpenChoreo successfully", "ouID", ouID, "agentName", agentName)
	return artifactErr
}

// unlinkShadowFindings removes the Shadow Agent Discovery onboarding link to
// a deleted agent, so its findings count as unmanaged again. Best effort: a
// failure is logged and deleting the agent again retries it. It runs even while
// Shadow Agent Discovery is off (SHADOW_AGENTS_ENABLED), so turning it back on
// never shows a finding linked to an agent that is gone. A database without the
// shadow tables has no links to clear, so that case is skipped without a warning.
func (s *agentManagerService) unlinkShadowFindings(ctx context.Context, ouID, projectName, agentName string) {
	if s.shadowAgentRepo == nil {
		return
	}
	n, err := s.shadowAgentRepo.UnlinkAgent(ctx, ouID, projectName, agentName)
	if isUndefinedTableError(err) {
		return
	}
	if err != nil {
		s.logger.Warn("Failed to unlink discovered agents from the deleted agent; delete the agent again to retry",
			"ouID", ouID, "projectName", projectName, "agentName", agentName, "error", err)
		return
	}
	if n > 0 {
		s.logger.Info("Unlinked discovered agents from the deleted agent",
			"ouID", ouID, "projectName", projectName, "agentName", agentName, "findings", n)
	}
}

// isUndefinedTableError reports Postgres refusing a query on a table that does not exist (42P01).
func isUndefinedTableError(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42P01"
}

// agentSecretCleanupTimeout bounds deleteAgentSecretsDetached.
const agentSecretCleanupTimeout = 2 * time.Minute

// deleteAgentSecretsDetached deletes a deleted agent's secrets before the delete returns, on
// a context detached from the request and bounded by agentSecretCleanupTimeout. Inline, so a
// client that waits for the delete to finish and then creates an agent of the same name cannot
// have that agent's secrets, which reuse the same names, deleted from under it. Detached, so an
// edge that cuts the request short does not cancel the deletes and leak the secrets.
func (s *agentManagerService) deleteAgentSecretsDetached(ctx context.Context, ouID, projectName, agentName string, secretRefNames []string) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), agentSecretCleanupTimeout)
	defer cancel()
	s.deleteAgentSecrets(cleanupCtx, ouID, projectName, agentName, secretRefNames)
}

// cleanupGitHubAppSource removes the injected provider's source binding after the component is
// confirmed absent. It is best-effort like the other post-delete cleanup operations:
// the component deletion is already committed, and a later idempotent delete can retry.
func (s *agentManagerService) cleanupGitHubAppSource(ctx context.Context, ouID, projectName, agentName string) {
	if s.buildSecretProvisioner == nil {
		return
	}
	if err := s.buildSecretProvisioner.DeleteSource(context.WithoutCancel(ctx), ouID, projectName, agentName); err != nil {
		s.logger.Warn("Failed to delete GitHub App source binding during agent deletion", "agentName", agentName, "error", err)
	}
}

// Agent-deletion cleanup runs detached from the request (see deleteAgentLLMConfigurations),
// so it can afford to wait out the transient gateway/secret-store failures that make
// revocation fail while the cluster is under load — the failure mode this path was
// reported for. Four attempts at a doubling delay spans ~14s per configuration.
// Variables rather than constants so tests can shrink the delay; production never reassigns them.
var (
	agentConfigCleanupAttempts   = 4
	agentConfigCleanupRetryDelay = 2 * time.Second
)

// agentCleanupTimeout bounds the detached cleanup goroutine. The retry budget above lets a
// single configuration occupy ~14s of backoff on top of its external calls, so a many-config
// agent could otherwise keep the goroutine alive indefinitely if a gateway stops answering.
// Generous on purpose: the ceiling exists to stop a wedged call from pinning the goroutine for
// the process lifetime, not to cut short revocations that are still making progress.
const agentCleanupTimeout = 10 * time.Minute

// detachedCleanupContext returns a context for post-delete cleanup that outlives the request.
// WithoutCancel drops the request deadline while keeping its values (trace IDs, logger) so the
// work is not cancelled when the HTTP handler returns; the timeout then puts a ceiling back on.
func detachedCleanupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), agentCleanupTimeout)
}

// agentDeleteCommitTimeout bounds the committed part of an agent delete once it no longer
// follows the request (see detachedDeleteContext): waiting out one provisioning attempt on the
// identity lock, then removing the AgentID along the pipeline and deleting the component.
const agentDeleteCommitTimeout = 5 * time.Minute

// detachedDeleteContext returns the context for the committed part of an agent delete: the
// request's values (audit recorder, trace IDs, logger) without its cancellation, so a caller
// that stops waiting does not abort the delete halfway, and with agentDeleteCommitTimeout as
// the ceiling.
func detachedDeleteContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), agentDeleteCommitTimeout)
}

// cleanupRetry bounds the retries of an idempotent cleanup step; delay is the wait after 0-based failed attempt n.
type cleanupRetry struct {
	attempts int
	delay    func(n int) time.Duration
}

// fixedCleanupRetry waits the same backoff between every attempt.
func fixedCleanupRetry(attempts int, backoff time.Duration) cleanupRetry {
	return cleanupRetry{attempts: attempts, delay: func(int) time.Duration { return backoff }}
}

// agentConfigCleanupRetry backs off exponentially: an un-revoked credential stays live, so a few seconds to rule out a transient cause is worth it.
func agentConfigCleanupRetry() cleanupRetry {
	return cleanupRetry{attempts: agentConfigCleanupAttempts, delay: func(n int) time.Duration { return agentConfigCleanupRetryDelay << n }}
}

// retryCleanup runs an idempotent step until it succeeds or r is spent, never waiting after the final attempt.
func retryCleanup(ctx context.Context, logger *slog.Logger, r cleanupRetry, step string, fn func() error, logAttrs ...any) error {
	var lastErr error
	for attempt := range r.attempts {
		if lastErr = fn(); lastErr == nil {
			if attempt > 0 {
				logger.Info(step+" succeeded on retry", append([]any{"attempt", attempt + 1}, logAttrs...)...)
			}
			return nil
		}
		if attempt == r.attempts-1 {
			break
		}
		delay := r.delay(attempt)
		logger.Warn(step+" failed, retrying",
			append([]any{"attempt", attempt + 1, "of", r.attempts, "retryIn", delay, "error", lastErr}, logAttrs...)...)
		select {
		case <-ctx.Done():
			return errors.Join(lastErr, ctx.Err())
		case <-time.After(delay):
		}
	}
	return lastErr
}

// clearInheritedA2AState drops card, publication and proxy rows a deleted same-named agent left behind.
func (s *agentManagerService) clearInheritedA2AState(ctx context.Context, ouID, projectName, agentName string) error {
	if s.a2aCardRepo != nil {
		if err := s.a2aCardRepo.DeleteForAgent(ctx, ouID, projectName, agentName); err != nil {
			return fmt.Errorf("failed to clear leftover A2A agent card rows: %w", err)
		}
	}
	if s.a2aPublisher != nil {
		if err := s.a2aPublisher.DeleteForAgent(ctx, ouID, projectName, agentName); err != nil {
			return fmt.Errorf("failed to clear leftover A2A publication and proxy rows: %w", err)
		}
	}
	return nil
}

// cleanupAgentMonitors removes all monitors owned by an agent. Best-effort: orphaned
// monitors are logged but do not fail the delete, matching the other post-delete cleanups.
func (s *agentManagerService) cleanupAgentMonitors(ctx context.Context, ouID, projectName, agentName string) {
	if err := s.monitorManagerService.DeleteMonitorsByAgent(context.WithoutCancel(ctx), ouID, projectName, agentName); err != nil {
		s.logger.Warn("Failed to delete monitors during agent deletion", "agentName", agentName, "error", err)
	}
}

// deleteAgentAPIArtifact removes the agent's per-environment API artifacts and
// tells gateways holding an A2A Agent for them to drop it. It returns what it
// could not remove; the component is already gone by then, so deleting the
// agent again retries the rest. isA2AAgent is false for a REST or chat agent, and when the agent could not be
// read; deployment rows then stand in for it.
func (s *agentManagerService) deleteAgentAPIArtifact(ctx context.Context, ouID, projectName, agentName string, isA2AAgent bool) error {
	err := s.cleanUpAgentAPIArtifacts(ctx, ouID, projectName, agentName, isA2AAgent)
	if err != nil {
		return fmt.Errorf("the agent was deleted but its A2A state was not fully removed; delete the agent again to retry: %w", err)
	}
	return nil
}

// cleanUpAgentAPIArtifacts is deleteAgentAPIArtifact's work. Each environment's artifact goes in one transaction
// with its exposure, proxy and card rows and its delete events, so a failure leaves that environment whole for
// the retry. The agent's rows in environments without an artifact go once every artifact is gone.
func (s *agentManagerService) cleanUpAgentAPIArtifacts(ctx context.Context, ouID, projectName, agentName string, isA2AAgent bool) error {
	// Listed by handle, not by pipeline: routing can put an artifact in any org environment.
	prefix := agentAPIArtifactHandlePrefix(projectName, agentName)
	artifacts, err := s.artifactRepo.ListByHandlePrefix(ctx, models.AgentArtifactKinds, prefix, ouID)
	if err != nil {
		return fmt.Errorf("failed to list agent API artifacts for cleanup: %w", err)
	}

	var errs []error
	for _, artifact := range artifacts {
		key := agentExposureKey{OUID: ouID, ProjectName: projectName, AgentName: agentName}
		if err := s.dropAgentArtifact(ctx, key, strings.TrimPrefix(artifact.Handle, prefix), artifact, isA2AAgent); err != nil {
			errs = append(errs, fmt.Errorf("failed to delete agent API artifact %s: %w", artifact.Handle, err))
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	if s.a2aPublisher != nil {
		if err := s.a2aPublisher.DeleteForAgent(ctx, ouID, projectName, agentName); err != nil {
			errs = append(errs, err)
		}
	}
	if s.a2aCardRepo != nil {
		if err := s.a2aCardRepo.DeleteForAgent(ctx, ouID, projectName, agentName); err != nil {
			errs = append(errs, fmt.Errorf("failed to delete A2A agent card rows: %w", err))
		}
	}
	return errors.Join(errs...)
}

// dropAgentArtifact deletes one per-environment agent artifact, with the agent's A2A rows in its environment, writing
// its delete events in the same transaction. An artifact whose handle names no environment UUID goes alone.
func (s *agentManagerService) dropAgentArtifact(
	ctx context.Context, key agentExposureKey, envID string, artifact *models.Artifact, isA2AAgent bool,
) error {
	if s.a2aPublisher == nil {
		return s.artifactRepo.Delete(s.db, artifact.UUID.String())
	}
	envUUID, envErr := uuid.Parse(envID)
	key.EnvironmentUUID = envUUID
	return s.a2aPublisher.tx(ctx, func(tx *gorm.DB) error {
		if envErr != nil {
			return s.a2aPublisher.exposure.DropArtifact(ctx, tx, agentArtifactRef(artifact))
		}
		return s.a2aPublisher.DropAgentArtifact(ctx, tx, key, agentArtifactRef(artifact), isA2AAgent)
	})
}

// checkNoOrphanedConfigs refuses to create an agent whose name still has agent_configurations
// rows attached to it.
//
// Configurations are keyed by (ou_id, project_name, agent_id) where agent_id is the agent's
// *name*, not a per-instance identity, and DeleteForAgentDeletion deliberately keeps a row
// whose external teardown failed so the proxy, key and deployment it names can still be found
// and revoked. Those two facts together mean a new agent created with a deleted agent's name
// would adopt the surviving rows — and with them a live, un-rotated LLM proxy credential — with
// nothing in the UI to distinguish it from a fresh binding. Refusing the create is what keeps
// that from happening silently; deleting the agent again re-runs the revocation and clears the
// name once it succeeds.
//
// A list failure is fatal here rather than best-effort: without the list we cannot tell a clean
// name from an orphaned one, and guessing wrong leaks a credential.
func (s *agentManagerService) checkNoOrphanedConfigs(ctx context.Context, ouID, projectName, agentName string) error {
	listResp, err := s.agentConfigurationService.List(ctx, ouID, projectName, agentName, 1, 0)
	if err != nil {
		s.logger.Error("Failed to check for orphaned agent configurations before create",
			"agentName", agentName, "ouID", ouID, "projectName", projectName, "error", err)
		return fmt.Errorf("failed to check for leftover configurations for agent %s: %w", agentName, err)
	}
	if listResp.Pagination.Count == 0 {
		return nil
	}

	s.logger.Error("Refusing to create agent: configurations from a previously deleted agent with this name were not fully revoked",
		"agentName", agentName, "ouID", ouID, "projectName", projectName, "orphanedConfigs", listResp.Pagination.Count)
	return fmt.Errorf("%w: %d configuration(s) for agent %q in project %q remain; deletion cleanup may still be running, so retry shortly, then delete the agent again to re-attempt revoking them, or use a different name",
		utils.ErrOrphanedAgentConfigsExist, listResp.Pagination.Count, agentName, projectName)
}

// deleteAgentLLMConfigurations removes all LLM and MCP configurations for an agent during agent deletion.
// isExternalAgent must be resolved by the caller before the component is deleted so this function
// requires no OC calls. Calls DeleteForAgentDeletion which skips Component/Workload/ReleaseBinding
// patching and SecretReference CR deletion (handled by component teardown).
// After all configs are deleted, the shared AI application records (one per agent+env) are removed.
// Best-effort: individual failures are logged but do not abort the agent deletion.
func (s *agentManagerService) deleteAgentLLMConfigurations(ctx context.Context, ouID, projectName, agentName string, isExternalAgent bool) {
	listResp, err := s.agentConfigurationService.List(ctx, ouID, projectName, agentName, 1000, 0)
	if err != nil {
		s.logger.Warn("Failed to list agent configurations for cleanup", "agentName", agentName, "error", err)
		return
	}
	for _, cfg := range listResp.Configs {
		configUUID, parseErr := uuid.Parse(cfg.UUID)
		if parseErr != nil {
			s.logger.Warn("Failed to parse config UUID during agent deletion", "uuid", cfg.UUID, "type", cfg.Type, "error", parseErr)
			continue
		}
		delErr := retryCleanup(ctx, s.logger, agentConfigCleanupRetry(), "Configuration teardown", func() error {
			return s.agentConfigurationService.DeleteForAgentDeletion(ctx, configUUID, ouID, projectName, agentName, isExternalAgent)
		}, "configUUID", cfg.UUID)
		if delErr != nil {
			// DeleteForAgentDeletion keeps the agent_configurations row when any external
			// step failed, so the record of what still needs revoking survives. Creating an
			// agent with this name is refused until it is gone (see checkNoOrphanedConfigs).
			s.logger.Error("Gave up revoking configuration during agent deletion; its LLM proxy credential may still be live",
				"configUUID", cfg.UUID, "type", cfg.Type, "agentName", agentName, "ouID", ouID,
				"attempts", agentConfigCleanupAttempts, "error", delErr)
		}
	}

	// Delete all AI application records for this agent (one per environment) now that all configs are gone.
	if delErr := s.aiApplicationService.DeleteAllByAgent(ctx, ouID, projectName, agentName); delErr != nil {
		s.logger.Warn("Failed to delete AI applications during agent deletion", "agentName", agentName, "error", delErr)
	}
}

// agentConfigSecretLocation is where an agent's own configuration secret (its sensitive env
// vars and file mounts) lives in one environment. Creation writes the first environment's
// (createComponentAgent) and each deploy writes the target environment's (processEnvVars).
func agentConfigSecretLocation(ouID, projectName, agentName, envName string) secretmanagersvc.SecretLocation {
	return secretmanagersvc.SecretLocation{
		OrgName:         ouID,
		ProjectName:     projectName,
		EnvironmentName: envName,
		EntityName:      agentName,
	}
}

// deleteAgentSecrets deletes, through the secret management API, every secret this service
// created for a deleted agent. Best-effort: a failure is logged and never fails the delete,
// because the component is already gone by the time it runs.
//
// Two sources are combined, as neither covers every secret on its own:
//   - the locations the service writes to deterministically, for each environment the agent
//     can reach (agentSecretEnvironments): its configuration secret and its agent API key. The
//     key never appears in a ReleaseBinding of an agent that never deployed, and a lookup
//     that fails would otherwise lose both.
//   - secretRefNames, the SecretReferences the agent's Component, ReleaseBindings and
//     Workload point at (GetWorkloadSecretRefNames), read before the component was deleted.
//     They cover system-managed secrets such as LLM/MCP proxy keys, and secrets written
//     under an environment that has since left the pipeline.
//
// The secret API only deletes secrets marked as managed by this service, so a reference to
// a secret owned by something else is left alone.
func (s *agentManagerService) deleteAgentSecrets(ctx context.Context, ouID, projectName, agentName string, secretRefNames []string) {
	if s.secretMgmtClient == nil {
		s.logger.Warn("Secret management is not initialized; skipping agent secret cleanup", "agentName", agentName)
		return
	}
	attempted := make(map[string]struct{})
	for _, envName := range s.agentSecretEnvironments(ctx, ouID, projectName, agentName) {
		for _, location := range []secretmanagersvc.SecretLocation{
			agentConfigSecretLocation(ouID, projectName, agentName, envName),
			agentAPIKeySecretLocation(ouID, projectName, agentName, envName),
		} {
			name := location.SecretRefName()
			if _, done := attempted[name]; done {
				continue
			}
			attempted[name] = struct{}{}
			s.logAgentSecretDelete(agentName, name, s.secretMgmtClient.DeleteSecret(ctx, location, name))
		}
	}
	for _, name := range secretRefNames {
		if _, done := attempted[name]; done || name == "" {
			continue
		}
		attempted[name] = struct{}{}
		s.logAgentSecretDelete(agentName, name, s.secretMgmtClient.DeleteSecretByName(ctx, ouID, name))
	}
}

// logAgentSecretDelete records the outcome of one deleteAgentSecrets delete. A secret that is
// already gone counts as deleted.
func (s *agentManagerService) logAgentSecretDelete(agentName, secretRefName string, err error) {
	if err == nil || errors.Is(err, secretmanagersvc.ErrSecretNotFound) || errors.Is(err, utils.ErrNotFound) {
		s.logger.Debug("Deleted agent secret", "agentName", agentName, "secretRefName", secretRefName)
		return
	}
	s.logger.Warn("Failed to delete agent secret", "agentName", agentName, "secretRefName", secretRefName, "error", err)
}

// agentSecretEnvironments lists the environments an agent can hold secrets in: its project's
// deployment pipeline, or every environment of the organization when the pipeline cannot be
// read. Deletes are idempotent, so the wider list only costs lookups.
func (s *agentManagerService) agentSecretEnvironments(ctx context.Context, ouID, projectName, agentName string) []string {
	pipeline, err := s.ocClient.GetProjectDeploymentPipeline(ctx, ouID, projectName)
	if err == nil && pipeline != nil {
		return client.PipelineEnvironments(pipeline.PromotionPaths)
	}
	s.logger.Warn("Failed to get deployment pipeline for agent secret cleanup; using the organization's environments",
		"agentName", agentName, "projectName", projectName, "error", err)
	envs, err := s.ocClient.ListEnvironments(ctx, ouID)
	if err != nil {
		s.logger.Warn("Failed to list environments for agent secret cleanup; only referenced secrets will be deleted",
			"agentName", agentName, "error", err)
		return nil
	}
	names := make([]string, 0, len(envs))
	for _, env := range envs {
		if env != nil && env.Name != "" {
			names = append(names, env.Name)
		}
	}
	return names
}

// BuildAgent triggers a build for an agent.
func (s *agentManagerService) BuildAgent(ctx context.Context, ouID string, projectName string, agentName string, commitId string) (*models.BuildResponse, error) {
	s.logger.Info("Building agent", "agentName", agentName, "ouID", ouID, "projectName", projectName, "commitId", commitId)
	// Validate organization exists
	org, err := s.ocClient.GetOrganization(ctx, ouID)
	if err != nil {
		s.logger.Error("Failed to find organization", "ouID", ouID, "error", err)
		return nil, translateOrgError(err)
	}

	// Validate project exists
	_, err = s.ocClient.GetProject(ctx, ouID, projectName)
	if err != nil {
		s.logger.Error("Failed to find project", "projectName", projectName, "ouID", ouID, "error", err)
		return nil, translateProjectError(err)
	}

	agent, err := s.ocClient.GetComponent(ctx, org.Name, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to fetch agent from OpenChoreo", "agentName", agentName, "error", err)
		return nil, translateAgentError(err)
	}
	if agent.KindName != "" {
		return nil, fmt.Errorf("build operation is not supported for kind-sourced agents")
	}
	if agent.Provisioning.Type != string(utils.InternalAgent) {
		return nil, fmt.Errorf("build operation is not supported for agent type: '%s'", agent.Provisioning.Type)
	}
	if agent.Type.Type == string(utils.AgentTypeAPI) {
		if err := s.requireIngressGatewayInLowestEnvironment(ctx, ouID, projectName); err != nil {
			return nil, err
		}
	}
	if err := s.checkBuildEntitlement(ctx, ouID, agentName); err != nil {
		return nil, err
	}
	workflowRunName, err := s.prepareBuild(ctx, ouID, projectName, agentName)
	if err != nil {
		return nil, translateBuildError(err)
	}
	// Trigger build only after any deployment-specific per-run secret exists.
	s.logger.Debug("Triggering build in OpenChoreo", "agentName", agentName, "ouID", ouID, "projectName", projectName, "commitId", commitId)
	// Builds are frequent and produce no credential, so this is recorded after
	// the fact rather than refusing the build when the trail is unavailable.
	// Only takes effect when this build creates the first ReleaseBinding (the
	// initial build failed, say); otherwise the build leaves the binding's env alone.
	var identityEnvVars []client.EnvVar
	if pipeline, pipeErr := s.ocClient.GetProjectDeploymentPipeline(ctx, ouID, projectName); pipeErr == nil {
		identityEnvVars = s.firstBindingIdentityEnvVars(ctx, ouID, projectName, agentName, findLowestEnvironment(pipeline.PromotionPaths))
	}
	build, err := s.ocClient.TriggerBuild(ctx, ouID, projectName, agentName, commitId, s.appCommitResolver(ouID, projectName, agentName), workflowRunName, client.BuildTriggerManual, identityEnvVars, s.buildClientFor(ouID))
	audit.Record(
		ctx, audit.ActionAgentBuild,
		audit.Org(ouID),
		audit.ResourceNamed(audit.ResourceAgent, agent.UUID, agentName),
		audit.Project(projectName),
		audit.Detail("agentName", agentName),
		audit.Detail("commitId", buildCommitOf(build, commitId)),
		audit.Detail("buildName", buildNameOf(build)),
		audit.Result(err),
	)
	if err != nil {
		s.logger.Error("Failed to trigger build in OpenChoreo", "agentName", agentName, "ouID", ouID, "projectName", projectName, "error", err)
		return nil, translateBuildError(err)
	}
	s.logger.Info("Build triggered successfully", "agentName", agentName, "ouID", ouID, "projectName", projectName, "buildName", build.Name)
	return build, nil
}

// DeployAgent deploys an agent.
func (s *agentManagerService) DeployAgent(ctx context.Context, ouID string, projectName string, agentName string, req *spec.DeployAgentRequest) (string, error) {
	s.logger.Info("Deploying agent", "agentName", agentName, "ouID", ouID, "projectName", projectName, "imageId", req.ImageId)
	org, err := s.ocClient.GetOrganization(ctx, ouID)
	if err != nil {
		s.logger.Error("Failed to find organization", "ouID", ouID, "error", err)
		return "", translateOrgError(err)
	}
	agent, err := s.ocClient.GetComponent(ctx, org.Name, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to fetch agent from OpenChoreo", "agentName", agentName, "error", err)
		return "", translateAgentError(err)
	}
	if agent.Provisioning.Type != string(utils.InternalAgent) {
		return "", fmt.Errorf("deploy operation is not supported for agent type: '%s'", agent.Provisioning.Type)
	}

	pipeline, err := s.ocClient.GetProjectDeploymentPipeline(ctx, ouID, projectName)
	if err != nil {
		s.logger.Error("Failed to fetch deployment pipeline", "ouID", ouID, "projectName", projectName, "error", err)
		return "", translatePipelineError(err)
	}
	lowestEnv := findLowestEnvironment(pipeline.PromotionPaths)
	if lowestEnv == "" {
		s.logger.Error("No environment found in deployment pipeline", "projectName", projectName)
		return "", fmt.Errorf("no environment found in deployment pipeline")
	}

	// A deploy always targets the pipeline's lowest environment, so the tier has
	// to be checked here rather than at the edge: the route cannot know where the
	// agent will land. Nothing is written before this point.
	//
	// targetEnv is resolved once, here. It used to be fetched further down, after
	// most of the deploy request had been assembled, with a lookup failure only
	// warned about — which meant a deploy could proceed without knowing where it
	// was going, silently skipping the config, OAuth-issuer and trait work that
	// needs the environment, and recording isProduction:false for what may have
	// been a production deploy. Authorization cannot be that tolerant, so the
	// lookup is now fail-closed and its result is reused below.
	targetEnv, err := s.requireEnvTier(ctx, ouID, lowestEnv)
	if err != nil {
		return "", err
	}
	// The caller read the pipeline separately, and its env vars and files are meant for the environment it expected.
	if expected := req.GetExpectedEnvironment(); expected != "" && expected != lowestEnv {
		return "", fmt.Errorf("%w: it is %q, not %q", utils.ErrDeployEnvironmentMismatch, lowestEnv, expected)
	}
	if agent.Type.Type == string(utils.AgentTypeAPI) {
		if err := s.requireIngressGateway(ouID, targetEnv); err != nil {
			return "", err
		}
	}

	// Refuse a deploy the Component controller cannot act on. Every write below succeeds at the
	// API regardless, and the restartedAt bump still rolls the pods, so without this the caller
	// sees a successful deploy that silently kept running the previous image and env. Checked
	// after the tier, so a caller without access to the target environment gets 403 rather
	// than the component's state, and before any write.
	if block, blockErr := s.ocClient.GetComponentReconcileBlock(ctx, ouID, agentName); blockErr != nil {
		// Best-effort: a failed pre-flight must not block an otherwise valid deploy.
		s.logger.Warn("deploy pre-flight: failed to read component conditions",
			"agentName", agentName, "ouID", ouID, "error", blockErr)
	} else if block != nil {
		s.logger.Error("deploy rejected: component cannot be reconciled",
			"agentName", agentName, "ouID", ouID, "reason", block.Reason, "message", block.Message)
		return "", fmt.Errorf("%w: %s: %s", utils.ErrComponentNotReconcilable, block.Reason, block.Message)
	}

	// imageId is client-supplied and goes straight onto the Workload, so it has to
	// be one this agent may run. Checked after the tier (an unauthorised caller
	// learns nothing about which images exist) and before any write.
	if err := s.requireImageOwnedByAgent(ctx, ouID, projectName, pipeline.Name, agentName, agent.KindName, req.ImageId); err != nil {
		return "", err
	}

	// The health checks of the build being deployed, written onto the environment in the same
	// update as its release. Only API agents run them (the component-type configs below are
	// written for API agents only), so others skip the lookup.
	var deployHealthChecks *models.HealthChecks
	keepCurrentHealthChecks := false
	if agent.Type.Type == string(utils.AgentTypeAPI) {
		deployHealthChecks, keepCurrentHealthChecks, err = s.healthChecksForDeploy(ctx, ouID, projectName, pipeline.Name, agentName, agent.KindName, lowestEnv, req.ImageId)
		if err != nil {
			return "", err
		}
	}

	// The cell namespace for (project, environment) is owned by a
	// ProjectReleaseBinding. Without one the release binding this deploy creates
	// fails to apply with `namespaces "dp-..." not found`. Ensure it here rather
	// than only at project creation, so projects created before this existed and
	// environments added after the project was created are both covered.
	if err := s.ocClient.EnsureProjectReleaseBinding(ctx, ouID, projectName, lowestEnv); err != nil {
		s.logger.Error("Failed to ensure project release binding before deploy",
			"ouID", ouID, "projectName", projectName, "environment", lowestEnv, "error", err)
		return "", fmt.Errorf("failed to prepare environment %q for deployment: %w", lowestEnv, err)
	}

	// Image only. Env vars and file mounts go to the environment's ReleaseBinding
	// (applyEnvScopedWorkloadConfig below), not to the component-wide Workload.
	//
	// Environment is intentionally unset: it exists solely to make Deploy stamp restartedAt on the
	// binding, and the override write already does that. Setting it here would stamp the same
	// binding twice per deploy and can roll the pod twice.
	deployReq := client.DeployRequest{
		ImageID: req.ImageId,
	}

	// Log deploy request env var details for debugging
	s.logger.Debug("Deploy request env vars from client",
		"agentName", agentName, "requestEnvCount", len(req.Env))
	for i, env := range req.Env {
		s.logger.Debug("Deploy request env var",
			"index", i, "key", env.Key,
			"isSensitive", env.GetIsSensitive(),
			"hasValue", env.GetValue() != "",
			"hasSecretRef", env.HasSecretRef(),
			"secretRef", env.GetSecretRef())
	}

	// Fetch system-managed env vars (e.g., LLM provider config) from the existing Component CR /
	// ReleaseBinding. These are managed by the configuration service and must be preserved because
	// both ReplaceComponentEnvVars and Deploy() overwrite all env vars.
	// We fetch these FIRST so we can filter them out of req.Env before processEnvVars, which would
	// otherwise mangle their SecretKeyRef.Key (using env var name instead of the original secret key).
	systemManagedEnvVars, systemManagedKeys, sysEnvErr := s.getSystemManagedEnvVars(ctx, ouID, projectName, lowestEnv, agentName)
	if sysEnvErr != nil {
		s.logger.Error("Failed to fetch system-managed env vars, aborting deploy to prevent data loss",
			"agentName", agentName, "ouID", ouID, "projectName", projectName, "error", sysEnvErr)
		return "", fmt.Errorf("failed to fetch system-managed env vars for agent %s: %w", agentName, sysEnvErr)
	}
	// The agent API key seeded at creation sits on the Component until the build writes it into
	// the first release binding. When a deploy creates that binding instead, for example after a
	// build pushed its image but failed before writing the binding, getSystemManagedEnvVars cannot
	// see the key, and the override write below would drop it for good.
	if agent.Type.Type == string(utils.AgentTypeAPI) && !systemManagedKeys[client.EnvVarAgentAPIKey] {
		baseEnvVars, baseErr := s.ocClient.GetComponentBaseEnvVars(ctx, ouID, agentName)
		if baseErr != nil {
			s.logger.Error("Failed to read the agent's seeded env vars, aborting deploy to prevent data loss",
				"agentName", agentName, "ouID", ouID, "projectName", projectName, "error", baseErr)
			return "", fmt.Errorf("failed to read seeded env vars for agent %s: %w", agentName, baseErr)
		}
		for _, ev := range baseEnvVars {
			if ev.ValueFrom != nil && ev.ValueFrom.SecretKeyRef != nil && isSystemAgentAPIKeyEnvVar(ev.Key, ev.ValueFrom.SecretKeyRef.Key) {
				systemManagedEnvVars = append(systemManagedEnvVars, agentAPIKeyEnvVar(ev.ValueFrom.SecretKeyRef.Name))
				systemManagedKeys = mergeAgentAPIKeyEnvVarKey(systemManagedKeys)
				break
			}
		}
	}
	if len(systemManagedEnvVars) > 0 {
		s.logger.Info("Preserving system-managed env vars during deploy", "agentName", agentName, "count", len(systemManagedEnvVars))
		for _, sysEnv := range systemManagedEnvVars {
			if sysEnv.ValueFrom != nil && sysEnv.ValueFrom.SecretKeyRef != nil {
				s.logger.Debug("System-managed secret env var preserved",
					"envKey", sysEnv.Key,
					"secretRefName", sysEnv.ValueFrom.SecretKeyRef.Name,
					"secretKey", sysEnv.ValueFrom.SecretKeyRef.Key)
			} else {
				s.logger.Debug("System-managed plain env var preserved", "envKey", sysEnv.Key)
			}
		}
	} else {
		s.logger.Debug("No system-managed env vars to preserve", "agentName", agentName)
	}

	// AgentID credentials (client ID/secret ref/token endpoint/scopes) are re-derived
	// fresh on every deploy — Deploy() replaces all workload env vars, so anything not
	// re-derived here would be silently wiped. Nil result = identity not provisioned
	// (yet) for this environment, which is a normal state, not an error. A real error
	// aborts the deploy for the same reason getSystemManagedEnvVars failure does: a
	// deploy that silently drops injected credentials is worse than a failed deploy.
	identityEnvVars, idErr := s.agentIdentityInjection.EnvVarsForEnvironment(ctx, ouID, projectName, agentName, lowestEnv)
	if idErr != nil {
		s.logger.Error("Failed to build agent identity env vars, aborting deploy to prevent credential loss",
			"agentName", agentName, "environment", lowestEnv, "error", idErr)
		return "", fmt.Errorf("failed to build agent identity env vars for agent %s: %w", agentName, idErr)
	}
	// Always filter user-echoed copies of the identity keys (the console reads
	// configurations back and may round-trip them), even when there is nothing
	// to re-inject — these keys are system-owned, never user-writable.
	// The agent API key is reserved only when the system's own was found, in the environment
	// or seeded on the Component, so agents that never receive one keep AMP_AGENT_API_KEY as an
	// ordinary variable.
	systemManagedKeys = mergeAgentIdentityEnvVarKeys(systemManagedKeys)

	// Filter out system-managed env vars from the deploy request before processEnvVars.
	// The frontend may include these (e.g., LLM config API key) in req.Env because it reads
	// all configurations. processEnvVars would mangle their SecretKeyRef.Key, so we handle
	// them separately via getSystemManagedEnvVars which preserves the original secret key.
	userEnv := req.Env
	if len(systemManagedKeys) > 0 {
		userEnv = make([]spec.EnvironmentVariable, 0, len(req.Env))
		for _, env := range req.Env {
			if !systemManagedKeys[env.Key] {
				userEnv = append(userEnv, env)
			} else {
				s.logger.Debug("Filtering system-managed env var from deploy request before processEnvVars",
					"key", env.Key)
			}
		}
		s.logger.Debug("Filtered deploy request env vars",
			"originalCount", len(req.Env), "filteredCount", len(userEnv), "removedCount", len(req.Env)-len(userEnv))
	}

	// Process user-provided environment variables, handling secrets separately
	// Always call processEnvVars to ensure secrets cleanup happens when all env vars are removed
	// Include file mount secrets alongside env var secrets so they share the same KV path
	envVars, err := s.processEnvVars(ctx, ouID, projectName, lowestEnv, agentName, userEnv, req.Files)
	if err != nil {
		s.logger.Error("Failed to process environment variables", "agentName", agentName, "error", err)
		return "", fmt.Errorf("failed to process environment variables: %w", err)
	}

	s.logger.Debug("Processed user env vars", "agentName", agentName, "count", len(envVars))

	// Combine user-processed env vars with preserved system-managed env vars
	// and freshly-derived AgentID credentials.
	//
	// These are written to THIS environment's ReleaseBinding workloadOverrides after Deploy, not
	// to the Workload: the Workload is a single component-wide base that every environment merges
	// into its render, so config written there leaks into every other environment and can never be
	// unset by an override. Deploy() itself only updates the image.
	overrideEnvVars := append(envVars, systemManagedEnvVars...)
	overrideEnvVars = append(overrideEnvVars, identityEnvVars...)

	// Non-nil so the override write means "this is the full set" rather than "leave existing
	// alone" — an empty slice clears the environment's env vars.
	if overrideEnvVars == nil {
		overrideEnvVars = []client.EnvVar{}
	}

	s.logger.Debug("Final deploy env vars", "agentName", agentName, "totalCount", len(overrideEnvVars))

	// Process file mounts
	overrideFileVars, err := s.processFileVars(ctx, ouID, projectName, lowestEnv, agentName, req.Files)
	if err != nil {
		s.logger.Error("Failed to process file mounts", "agentName", agentName, "error", err)
		return "", fmt.Errorf("failed to process file mounts: %w", err)
	}
	if overrideFileVars == nil {
		overrideFileVars = []client.FileVar{}
	}
	s.logger.Debug("Processed file mounts", "agentName", agentName, "count", len(overrideFileVars))

	// Read the existing agent_configs row once so we can resolve omitted request
	// fields from DB and preserve pinned instrumentation_version during Upsert.
	var existingConfig *models.AgentConfig
	cfg, configErr := s.agentConfigRepo.Get(ctx, ouID, projectName, agentName, targetEnv.Name)
	switch {
	case errors.Is(configErr, repositories.ErrAgentConfigNotFound):
		s.logger.Debug("No config in database, using defaults", "agentName", agentName, "environment", targetEnv.Name)
	case configErr != nil:
		return "", fmt.Errorf("failed to read agent config for environment %q: %w", targetEnv.Name, configErr)
	default:
		existingConfig = cfg
		s.logger.Debug("Read config from database", "agentName", agentName, "environment", targetEnv.Name,
			"enableAutoInstrumentation", cfg.EnableAutoInstrumentation,
			"enableApiKeySecurity", cfg.EnableApiKeySecurity,
			"instrumentationVersion", cfg.InstrumentationVersion)
	}

	// Resolve config values: request > DB > defaults
	tracingCfg := resolveTracingConfig(existingConfig, req.EnableAutoInstrumentation, true)
	apiCfg := resolveAPIConfig(existingConfig, req.EnableApiKeySecurity, req.CorsConfig, req.EnableOAuthSecurity, req.OauthConfig, true)
	resilienceTimeoutSeconds, err := resolveResilienceTimeoutSeconds(existingConfig, nil, true)
	if err != nil {
		return "", err
	}
	if err := validateAuthExclusivity(apiCfg); err != nil {
		return "", err
	}
	if err := validateOAuthSecurityConfig(apiCfg); err != nil {
		return "", err
	}
	if err := s.validateOAuthIssuersInEnvironment(targetEnv.UUID, apiCfg); err != nil {
		return "", err
	}
	enableAutoInstrumentation := tracingCfg.EnableAutoInstrumentation
	if apiCfg.CORSAllowCredentials {
		for _, origin := range apiCfg.CORSAllowOrigins {
			if origin == "*" {
				return "", fmt.Errorf("corsConfig.allowCredentials cannot be true when allowOrigin contains \"*\"")
			}
		}
	}

	isA2AAgent := utils.IsA2AAgentSubType(agent.Type.SubType)
	if isA2AAgent {
		apiCfg = withA2AVersionHeader(apiCfg)
	}
	cardCORSOverride := resolveCardCORSOverride(existingConfig, req.AgentCardCorsConfig)
	if err := validateCardCORS(isA2AAgent, req.AgentCardCorsConfig, cardCORSOverride); err != nil {
		return "", err
	}

	var existingInstrumentationVersion *string
	if existingConfig != nil {
		existingInstrumentationVersion = existingConfig.InstrumentationVersion
	}

	// Check if a previous deployment is still in progress BEFORE we make any
	// Component mutations. Doing it after AttachTraits / ReplaceComponentEnvVars
	// would race with our own writes: the controller flips Ready→False/Progressing
	// while reconciling them, the check then misreads that as a real concurrent
	// deploy, and we abort with the Component already half-mutated.
	inProgress, err := s.ocClient.IsDeploymentInProgress(ctx, ouID, agentName, lowestEnv)
	if err != nil {
		s.logger.Warn("Failed to check deployment status", "agentName", agentName, "environment", lowestEnv, "error", err)
		// Continue with deploy even if the check fails
	} else if inProgress {
		s.logger.Warn("Deployment already in progress", "agentName", agentName, "environment", lowestEnv)
		return "", fmt.Errorf("%w for agent %s in environment %s", utils.ErrDeploymentInProgress, agentName, lowestEnv)
	}

	// Traits only. Env is left nil so the Component's build workflow parameters are not rewritten
	// here — this deploy's env vars go to the environment's ReleaseBinding instead.
	componentDeployConfig := client.ComponentDeploymentConfigRequest{}
	requiresComponentConfig := false
	isAPIAgent := agent.Type.Type == string(utils.AgentTypeAPI)

	// Build trait environment configs for the release binding.
	policies := buildPolicies(apiCfg)
	isPythonBuildpack := agent.Build != nil && agent.Build.Buildpack != nil && agent.Build.Buildpack.Language == string(utils.LanguagePython)
	isBallerinaBuildpack := agent.Build != nil && agent.Build.Buildpack != nil && agent.Build.Buildpack.Language == string(utils.LanguageBallerina)
	// Re-apply the agent's pinned instrumentation version as a per-env image
	// override so a redeploy doesn't drop a version set via deploy-settings/promote
	// back to the Component default. Deploy carries no version override of its own.
	deployLanguageVersion := ""
	if agent.Build != nil && agent.Build.Buildpack != nil {
		deployLanguageVersion = agent.Build.Buildpack.LanguageVersion
	}
	_, deployInstrumentationImage, err := s.resolveInstrumentationImageOverride(isPythonBuildpack, deployLanguageVersion, nil, existingInstrumentationVersion)
	if err != nil {
		return "", err
	}
	deployTraitEnvConfigs := buildTraitEnvConfigs(agentName, policies, "", resilienceTimeoutSeconds, isPythonBuildpack, isBallerinaBuildpack, enableAutoInstrumentation, deployInstrumentationImage, false)

	// Env vars and file mounts are NOT written to the Component's build workflow parameters here.
	// Those are seeded once at agent creation and then left alone; this deploy's config goes to the
	// environment's ReleaseBinding instead — see applyEnvScopedWorkloadConfig.

	// An API agent is served only through its environment's ingress gateway, so this deploy's release drops the
	// route traits a legacy agent still lists.
	if isAPIAgent {
		componentDeployConfig.TraitsToDetach = []client.TraitType{client.TraitAPIManagement, client.TraitA2AGatewayRoute}
		requiresComponentConfig = true
	}

	// Apply deploy-time Component CR changes in a single PUT — trait changes needed for this deploy.
	s.logger.Debug("Updating component deployment config", "agentName", agentName,
		"traitsToAttach", len(componentDeployConfig.TraitsToAttach), "traitsToDetach", len(componentDeployConfig.TraitsToDetach))
	if err := s.ocClient.UpdateComponentDeploymentConfig(ctx, ouID, projectName, agentName, componentDeployConfig); err != nil {
		if requiresComponentConfig {
			return "", fmt.Errorf("failed to update component deployment config: %w", err)
		}
		s.logger.Warn("Failed to update component deployment config", "agentName", agentName, "error", err)
		// Continue with deploy even if this fails — the traits are not required for this agent type.
	}

	// Deploy agent component in OpenChoreo (after env vars and instrumentation are configured).
	// This updates the Workload image only; env vars and file mounts are applied per-environment
	// via the release binding below.
	s.logger.Debug("Deploying agent component in OpenChoreo", "agentName", agentName, "ouID", ouID, "projectName", projectName, "imageId", req.ImageId)
	// The route declares only the tier floor, whatever the pipeline's lowest
	// environment actually is, so the record has to carry the real target and
	// whether it is production. Without that the trail cannot distinguish a
	// sandbox push from a production one. The flag comes from the tier check
	// above, which already resolved the environment.
	deployAttempt, auditErr := audit.Begin(
		ctx, audit.ActionAgentDeploy,
		audit.Org(ouID),
		audit.ResourceNamed(audit.ResourceAgent, agent.UUID, agentName),
		audit.Project(projectName),
		audit.Environment(lowestEnv),
		audit.Detail("agentName", agentName),
		audit.Detail("environment", lowestEnv),
		audit.Detail("isProduction", targetEnv.IsProduction),
		audit.Detail("imageId", req.ImageId),
	)
	if auditErr != nil {
		s.logger.Error("Refusing to deploy: audit record could not be written",
			"agentName", agentName, "error", auditErr)
		return "", auditErr
	}

	if err := s.ocClient.Deploy(ctx, ouID, projectName, agentName, deployReq); err != nil {
		deployAttempt.Complete(ctx, err)
		s.logger.Error("Failed to deploy agent component in OpenChoreo", "agentName", agentName, "ouID", ouID, "projectName", projectName, "error", err)
		return "", err
	}
	deployAttempt.Complete(ctx, nil)

	// Component-type configs (runtimeClassName) only apply to sandboxed API agents; external agents have no pod,
	// so gate on isAPIAgent to match PromoteAgent and avoid writing an irrelevant key to their bindings.
	var deployCTConfigs map[string]interface{}
	if isAPIAgent {
		deployCTConfigs = buildComponentTypeEnvConfigs(targetEnv)
		// The build's checks replace the environment's; an explicit nil (the build has none)
		// removes them; leaving the key out keeps them (the build couldn't be looked up).
		switch {
		case keepCurrentHealthChecks:
		case deployHealthChecks == nil:
			deployCTConfigs["healthChecks"] = nil
		default:
			deployCTConfigs["healthChecks"] = deployHealthChecks
		}
	}

	// Cut the release this deploy actually runs and pin the environment's binding to it, carrying
	// this environment's env vars, file mounts, trait configs and component-type configs as the
	// binding's spec so the config reaches this environment only. The component-wide base is left
	// as agent creation seeded it — see applyEnvScopedWorkloadConfig for why it is not cleared here.
	//
	// The release has to be cut here, after the Component trait writes and the Workload image
	// write above: components are created with autoDeploy off, so nothing else notices either
	// change. A binding keeps rendering the frozen workload inside the release it is pinned to,
	// which is why deploying an image that is not the one the last build pinned — an older build,
	// or another kind version — used to change the Workload and nothing else.
	//
	// Trait/component-type configs are passed into this same call rather than written afterward
	// with a separate UpdateReleaseBindingTraitConfigs call: a follow-up write to the same binding
	// raced this one's resourceVersion, and OpenChoreo's controllers could observe (and
	// successfully apply) two different renders for this one deploy, each standing up its own pod
	// — the agent's startup logs then appeared to duplicate, when in fact two pods had run.
	if err := s.applyEnvScopedWorkloadConfig(ctx, ouID, projectName, agentName, lowestEnv, overrideEnvVars, overrideFileVars, deployTraitEnvConfigs, deployCTConfigs); err != nil {
		return "", err
	}

	// Persist instrumentation config to database. Passing the pinned
	// instrumentation_version (captured above) preserves it across the
	// Upsert — the repo's DoUpdates map includes that column, so omitting
	// the value would NULL out a customer's pin on every redeploy.
	var deployResilienceTimeoutSeconds *int32
	if resilienceTimeoutSeconds > 0 {
		deployResilienceTimeoutSeconds = &resilienceTimeoutSeconds
	}
	agentConfig := agentConfigFromAPIConfig(ouID, projectName, agentName, targetEnv.Name, apiCfg)
	agentConfig.EnableAutoInstrumentation = enableAutoInstrumentation
	agentConfig.InstrumentationVersion = existingInstrumentationVersion
	agentConfig.ResilienceTimeoutSeconds = deployResilienceTimeoutSeconds
	agentConfig.SetCardCORSOverride(cardCORSOverride)
	artifact := s.agentEnvArtifactFunc(agent, ouID, projectName, agentName, targetEnv.UUID)
	if configErr := s.recordAgentEnvDeploy(ctx, agent, agentConfig, targetEnv.UUID, artifact); configErr != nil {
		s.logger.Error("Failed to persist agent config after deploy", "agentName", agentName, "environment", lowestEnv, "error", configErr)
		return "", fmt.Errorf("agent deployed to %q but failed to persist its config (retry to reconcile): %w", lowestEnv, configErr)
	}
	s.logger.Debug("Persisted instrumentation config to database", "agentName", agentName, "environment", lowestEnv, "enableAutoInstrumentation", enableAutoInstrumentation, "instrumentationVersion", existingInstrumentationVersion)

	s.logger.Info("Agent deployed successfully to "+lowestEnv, "agentName", agentName, "ouID", org.Name, "projectName", projectName, "environment", lowestEnv)
	return lowestEnv, nil
}

// applyEnvScopedWorkloadConfig cuts the ComponentRelease this deploy runs and pins the
// environment's ReleaseBinding to it, writing the environment's full env var and file mount set,
// plus its trait and component-type environment configs, as that binding's spec. Deploy does not
// write to the component-wide base (the Workload container spec and the Component's build
// workflow parameters), so config applied here reaches only this environment.
//
// Everything goes in one call because it must land in one binding write: the release pin is what
// makes this deploy's image real, the workload overrides are what make its env/file config real,
// and the trait/component-type configs are what make its policies and runtime class real.
// Splitting any of these into a follow-up write to the same binding races the first write's
// resourceVersion — OpenChoreo's controllers can observe, and successfully apply, two different
// renders for what is logically one deploy, each standing up its own pod — and leaves a window
// where the environment runs part-old, part-new configuration.
//
// It creates the binding when the environment has none rather than waiting for one to appear.
// It used to poll, because autoDeploy had OpenChoreo's Component controller create the binding a
// reconcile cycle behind the Deploy call; with autoDeploy off, either the build workflow has
// already created it or nothing ever will.
//
// The base is deliberately left untouched. It is seeded once at agent creation and every
// environment renders base merged with its own overrides, which has a known consequence: a var set
// at creation is inherited everywhere and cannot be removed, since an override cannot unset a base
// key. Clearing the base would fix that, but it changes what EVERY environment renders — an
// environment promoted before its binding carried the full set (create → auto-build → promote,
// with no deploy in between) is silently relying on the base, and would lose those vars and roll
// into a broken config the moment an unrelated environment was deployed. Removing the base
// therefore requires first materializing it into every existing binding; until that exists,
// leaving it in place trades un-removable create-time config for never breaking a live
// environment out from under itself.
func (s *agentManagerService) applyEnvScopedWorkloadConfig(
	ctx context.Context,
	ouID, projectName, agentName, environment string,
	envVars []client.EnvVar,
	fileVars []client.FileVar,
	traitEnvConfigs map[string]interface{},
	componentTypeConfigs map[string]interface{},
) error {
	if err := s.ocClient.EnsureReleaseAndBinding(ctx, ouID, projectName, agentName, environment, envVars, fileVars, traitEnvConfigs, componentTypeConfigs); err != nil {
		s.logger.Error("Failed to release the deployed image to the environment",
			"agentName", agentName, "environment", environment, "error", err)
		return fmt.Errorf("failed to apply environment configuration: %w", err)
	}

	s.logger.Debug("Released image and applied environment-scoped workload config", "agentName", agentName,
		"environment", environment, "envVarCount", len(envVars), "fileMountCount", len(fileVars),
		"traitConfigCount", len(traitEnvConfigs), "componentTypeConfigCount", len(componentTypeConfigs))
	return nil
}

// resolvedTracingConfig holds resolved instrumentation config values.
type resolvedTracingConfig struct {
	EnableAutoInstrumentation bool
}

// resolvedCORSConfig holds resolved CORS and API key security config values.
type resolvedCORSConfig struct {
	EnableApiKeySecurity bool
	CORSEnabled          bool
	CORSAllowOrigins     []string
	CORSAllowMethods     []string
	CORSAllowHeaders     []string
	CORSAllowCredentials bool
	// OAuth security (mutually exclusive with EnableApiKeySecurity).
	EnableOAuthSecurity   bool
	OAuthIssuers          []string
	OAuthAudiences        []string
	OAuthHeaderName       string
	OAuthAuthHeaderPrefix string
	OAuthForwardToken     bool
}

// agentConfigFromAPIConfig is the environment's config row carrying api; callers set the remaining fields.
func agentConfigFromAPIConfig(ouID, projectName, agentName, envName string, api resolvedCORSConfig) *models.AgentConfig {
	return &models.AgentConfig{
		OUID:                  ouID,
		ProjectName:           projectName,
		AgentName:             agentName,
		EnvironmentName:       envName,
		EnableApiKeySecurity:  api.EnableApiKeySecurity,
		CORSEnabled:           api.CORSEnabled,
		CORSAllowOrigins:      api.CORSAllowOrigins,
		CORSAllowMethods:      api.CORSAllowMethods,
		CORSAllowHeaders:      api.CORSAllowHeaders,
		CORSAllowCredentials:  api.CORSAllowCredentials,
		EnableOAuthSecurity:   api.EnableOAuthSecurity,
		OAuthIssuers:          api.OAuthIssuers,
		OAuthAudiences:        api.OAuthAudiences,
		OAuthHeaderName:       api.OAuthHeaderName,
		OAuthAuthHeaderPrefix: api.OAuthAuthHeaderPrefix,
		OAuthForwardToken:     api.OAuthForwardToken,
	}
}

// resolveTracingConfig resolves instrumentation config: request > DB > default (true if withDefaults, else false).
func resolveTracingConfig(existingConfig *models.AgentConfig, enableAutoInstrumentation *bool, withDefaults bool) resolvedTracingConfig {
	resolved := resolvedTracingConfig{EnableAutoInstrumentation: withDefaults}
	if existingConfig != nil {
		resolved.EnableAutoInstrumentation = existingConfig.EnableAutoInstrumentation
	}
	if enableAutoInstrumentation != nil {
		resolved.EnableAutoInstrumentation = *enableAutoInstrumentation
	}
	return resolved
}

// resolveAPIConfig resolves CORS, API key, and OAuth security config: request > DB > env-var defaults (only if withDefaults).
func resolveAPIConfig(existingConfig *models.AgentConfig, enableApiKeySecurity *bool, corsConfig *spec.CORSConfig, enableOAuthSecurity *bool, oauthConfig *spec.OAuthConfig, withDefaults bool) resolvedCORSConfig {
	var resolved resolvedCORSConfig
	if withDefaults {
		defaultCORS := config.GetAgentWorkloadConfig().CORS
		resolved = resolvedCORSConfig{
			EnableApiKeySecurity: true,
			CORSEnabled:          true,
			CORSAllowOrigins:     strings.Split(defaultCORS.AllowOrigin, ","),
			CORSAllowMethods:     strings.Split(defaultCORS.AllowMethods, ","),
			CORSAllowHeaders:     strings.Split(defaultCORS.AllowHeaders, ","),
			CORSAllowCredentials: defaultCORS.AllowCredentials,
			EnableOAuthSecurity:  false,
			OAuthForwardToken:    models.DefaultOAuthForwardToken,
		}
	}

	if existingConfig != nil {
		resolved.EnableApiKeySecurity = existingConfig.EnableApiKeySecurity
		resolved.CORSEnabled = existingConfig.CORSEnabled
		if len(existingConfig.CORSAllowOrigins) > 0 {
			resolved.CORSAllowOrigins = existingConfig.CORSAllowOrigins
		}
		if len(existingConfig.CORSAllowMethods) > 0 {
			resolved.CORSAllowMethods = existingConfig.CORSAllowMethods
		}
		if len(existingConfig.CORSAllowHeaders) > 0 {
			resolved.CORSAllowHeaders = existingConfig.CORSAllowHeaders
		}
		resolved.CORSAllowCredentials = existingConfig.CORSAllowCredentials
		resolved.EnableOAuthSecurity = existingConfig.EnableOAuthSecurity
		resolved.OAuthIssuers = existingConfig.OAuthIssuers
		resolved.OAuthAudiences = existingConfig.OAuthAudiences
		resolved.OAuthForwardToken = existingConfig.OAuthForwardToken
		if existingConfig.OAuthHeaderName != "" {
			resolved.OAuthHeaderName = existingConfig.OAuthHeaderName
		}
		if existingConfig.OAuthAuthHeaderPrefix != "" {
			resolved.OAuthAuthHeaderPrefix = existingConfig.OAuthAuthHeaderPrefix
		}
	}

	if enableApiKeySecurity != nil {
		resolved.EnableApiKeySecurity = *enableApiKeySecurity
	}
	if corsConfig != nil {
		if corsConfig.Enabled != nil {
			resolved.CORSEnabled = *corsConfig.Enabled
		}
		if len(corsConfig.AllowOrigin) > 0 {
			resolved.CORSAllowOrigins = corsConfig.AllowOrigin
		}
		if len(corsConfig.AllowMethods) > 0 {
			resolved.CORSAllowMethods = corsConfig.AllowMethods
		}
		if len(corsConfig.AllowHeaders) > 0 {
			resolved.CORSAllowHeaders = corsConfig.AllowHeaders
		}
		if corsConfig.AllowCredentials != nil {
			resolved.CORSAllowCredentials = *corsConfig.AllowCredentials
		}
	}

	if enableOAuthSecurity != nil {
		resolved.EnableOAuthSecurity = *enableOAuthSecurity
	}
	if oauthConfig != nil {
		if oauthConfig.Issuers != nil {
			resolved.OAuthIssuers = oauthConfig.Issuers
		}
		if oauthConfig.Audiences != nil {
			resolved.OAuthAudiences = oauthConfig.Audiences
		}
		if oauthConfig.HeaderName != nil && *oauthConfig.HeaderName != "" {
			resolved.OAuthHeaderName = *oauthConfig.HeaderName
		}
		if oauthConfig.AuthHeaderPrefix != nil && *oauthConfig.AuthHeaderPrefix != "" {
			resolved.OAuthAuthHeaderPrefix = *oauthConfig.AuthHeaderPrefix
		}
		if oauthConfig.ForwardToken != nil {
			resolved.OAuthForwardToken = *oauthConfig.ForwardToken
		}
	}

	// Header name/prefix are NOT NULL columns — guarantee non-empty values so the
	// Upsert never writes an empty string over the gateway-compatible defaults.
	if resolved.OAuthHeaderName == "" {
		resolved.OAuthHeaderName = models.DefaultOAuthHeaderName
	}
	if resolved.OAuthAuthHeaderPrefix == "" {
		resolved.OAuthAuthHeaderPrefix = models.DefaultOAuthAuthHeaderPrefix
	}

	return resolved
}

// oauthConfigFromAgentConfig builds the response OAuth config from a persisted
// agent config row. Issuers are returned as persisted (no silent default); empty
// header fields fall back to the gateway-compatible defaults.
func oauthConfigFromAgentConfig(cfg *models.AgentConfig) *models.OAuthConfig {
	issuers := cfg.OAuthIssuers
	headerName := cfg.OAuthHeaderName
	if headerName == "" {
		headerName = models.DefaultOAuthHeaderName
	}
	authHeaderPrefix := cfg.OAuthAuthHeaderPrefix
	if authHeaderPrefix == "" {
		authHeaderPrefix = models.DefaultOAuthAuthHeaderPrefix
	}
	return &models.OAuthConfig{
		Issuers:          issuers,
		Audiences:        cfg.OAuthAudiences,
		HeaderName:       headerName,
		AuthHeaderPrefix: authHeaderPrefix,
		ForwardToken:     cfg.OAuthForwardToken,
	}
}

// validateAuthExclusivity rejects configs that enable both API key and OAuth
// security — only one auth policy may be attached to an agent endpoint.
func validateAuthExclusivity(cfg resolvedCORSConfig) error {
	if cfg.EnableApiKeySecurity && cfg.EnableOAuthSecurity {
		return fmt.Errorf("%w: API key and OAuth security are mutually exclusive — enable only one", utils.ErrInvalidInput)
	}
	return nil
}

// validateOAuthSecurityConfig rejects an OAuth-enabled config with no issuers.
// Issuers reference the environment's identity providers; there is no platform
// default, so an empty list is a configuration error. (Membership of each issuer
// in the environment's identity providers is validated separately where the
// environment context is available.)
func validateOAuthSecurityConfig(cfg resolvedCORSConfig) error {
	if cfg.EnableOAuthSecurity && len(cfg.OAuthIssuers) == 0 {
		return fmt.Errorf("%w: OAuth security requires at least one identity provider issuer", utils.ErrInvalidInput)
	}
	return nil
}

// validateOAuthIssuersInEnvironment rejects any OAuth issuer that is not one of
// the environment's configured identity providers. Issuers are gateway-owned;
// the agent can only reference providers that exist in its target environment.
func (s *agentManagerService) validateOAuthIssuersInEnvironment(envUUID string, cfg resolvedCORSConfig) error {
	if !cfg.EnableOAuthSecurity || envUUID == "" {
		return nil
	}
	providers, err := s.gatewayRepo.ListIdentityProvidersByEnvironment(envUUID)
	if err != nil {
		return err
	}
	valid := make(map[string]bool, len(providers))
	for _, p := range providers {
		valid[p.Name] = true
	}
	for _, issuer := range cfg.OAuthIssuers {
		if !valid[issuer] {
			return fmt.Errorf("%w: identity provider %q is not configured for this environment", utils.ErrInvalidInput, issuer)
		}
	}
	return nil
}

// buildPolicies builds the api-configuration trait policies from resolved config.
// Returns a non-nil slice so the "no authentication" mode (no CORS, no auth)
// marshals to an empty JSON array — the api-configuration trait rejects a null
// policies field ("policies must be of type array").
func buildPolicies(cfg resolvedCORSConfig) []map[string]interface{} {
	policies := make([]map[string]interface{}, 0)
	// CORS must be first so preflight OPTIONS requests are handled before
	// any auth policy runs. Exactly one auth policy (api-key-auth or jwt-auth)
	// is appended after — mutual exclusivity is enforced upstream.
	if cfg.CORSEnabled {
		policies = append(policies, client.CORSPolicy(cfg.CORSAllowOrigins, cfg.CORSAllowMethods, cfg.CORSAllowHeaders, cfg.CORSAllowCredentials))
	}
	if cfg.EnableApiKeySecurity {
		policies = append(policies, client.APIKeyAuthPolicy())
	}
	if cfg.EnableOAuthSecurity {
		// Issuers are passed through as persisted — empty issuers are rejected by
		// validateOAuthSecurityConfig before reaching here, so no default is invented.
		policies = append(policies, client.OAuthPolicy(client.OAuthPolicyParams{
			Issuers:          cfg.OAuthIssuers,
			Audiences:        cfg.OAuthAudiences,
			HeaderName:       cfg.OAuthHeaderName,
			AuthHeaderPrefix: cfg.OAuthAuthHeaderPrefix,
			ForwardToken:     cfg.OAuthForwardToken,
		}))
	}
	return policies
}

// runtimeClassForIsolationTier maps an environment's isolation tier to the Kubernetes
// runtimeClassName the agent-api ComponentType should request. Empty means "omit" (default runc).
func runtimeClassForIsolationTier(tier string) string {
	switch tier {
	case utils.IsolationTierGvisor:
		return utils.RuntimeClassGvisor
	case utils.IsolationTierKata:
		// kata-deploy registers the runtime under the "kata-qemu" RuntimeClass/handler
		// (the QEMU hypervisor variant). The tier name stays "kata" at the API; only the
		// rendered runtimeClassName is "kata-qemu" so it matches what the node installs.
		return utils.RuntimeClassKataQemu
	default:
		return ""
	}
}

// buildComponentTypeEnvConfigs builds the ComponentTypeEnvironmentConfigs overrides for a deployment,
// derived from the target environment's isolation tier. Returns an empty map for the default (runc)
// tier so the rendered SandboxTemplate is unchanged for existing environments.
func buildComponentTypeEnvConfigs(env *models.EnvironmentResponse) map[string]interface{} {
	configs := map[string]interface{}{}
	if env == nil {
		return configs
	}
	if rc := runtimeClassForIsolationTier(env.IsolationTier); rc != "" {
		configs["runtimeClassName"] = rc
	}
	return configs
}

// buildTraitEnvConfigs builds the traitEnvironmentConfigs map for a release binding.
// Keys must be trait instance names (format: "{componentName}-{traitName}") because
// OpenChoreo's rendering engine looks up traitEnvironmentConfigs by instance name.
// artifactID, when non-empty, is injected as a per-environment override for the api-configuration
// trait so that each environment gets a unique artifact UUID in its RestApi resource.
// backendHost / backendPort / gatewayTarget are no longer written here — the
// api-management trait derives them from the apiGatewayName convention
// ("api-platform-<org>-<env>") + platform-wide gateway runtime constants.
// For Python buildpack agents, instrumentationEnabled is set per-environment on the OTEL trait;
// for Ballerina buildpack agents it is set on the ballerina-config-file trait. In both cases the
// 'where' clause on patches enables/disables instrumentation independently per environment.
// instrumentationImage, when non-empty, pins the OTEL init-container image for this environment
// (overriding the Component's create-time default) so the AMP instrumentation version can be
// changed per-environment on deploy/promote without re-attaching the Component trait.
// attachAPIManagement gates the api-configuration entry. OpenChoreo resolves
// traitEnvironmentConfigs keys against ATTACHED trait instances, so an agent
// whose api-configuration trait was never attached (an a2a-agent) must not
// carry a key naming it — that would leave the release binding holding config
// for a trait that is not there.
func buildTraitEnvConfigs(agentName string, policies []map[string]interface{}, artifactID string, resilienceTimeoutSeconds int32, isPythonBuildpack, isBallerinaBuildpack bool, autoInstrumentation bool, instrumentationImage string, attachAPIManagement bool) map[string]interface{} {
	instanceName := func(traitType client.TraitType) string {
		return agentName + "-" + string(traitType)
	}
	traitEnvConfigs := map[string]interface{}{}
	if attachAPIManagement {
		apiTraitCfg := map[string]interface{}{
			"policies": policies,
		}
		if artifactID != "" {
			apiTraitCfg["artifactId"] = artifactID
		}
		if resilienceTimeoutSeconds > 0 {
			apiTraitCfg["resilienceTimeout"] = client.FormatResilienceTimeout(resilienceTimeoutSeconds)
		}
		traitEnvConfigs[instanceName(client.TraitAPIManagement)] = apiTraitCfg
	}
	if isPythonBuildpack {
		otelCfg := map[string]interface{}{
			"instrumentationEnabled": autoInstrumentation,
		}
		if instrumentationImage != "" {
			otelCfg["instrumentationImage"] = instrumentationImage
		}
		traitEnvConfigs[instanceName(client.TraitOTELInstrumentation)] = otelCfg
	}
	if isBallerinaBuildpack {
		traitEnvConfigs[instanceName(client.TraitBallerinaOTELInstrumentation)] = map[string]interface{}{
			"instrumentationEnabled": autoInstrumentation,
		}
		// Gate env injection together with Ballerina instrumentation so the OTEL
		// endpoint and the Ballerina-named API key env vars are only injected when
		// instrumentation is enabled for this environment. The agent's own
		// AMP_AGENT_API_KEY env var, which the latter copies, is not gated.
		traitEnvConfigs[instanceName(client.TraitEnvInjection)] = map[string]interface{}{
			"envInjectionEnabled": autoInstrumentation,
		}
	}
	return traitEnvConfigs
}

// requireEnvTier authorizes the caller to act on the named environment and
// returns it.
//
// The environment tier is an authorization axis of its own, about *where* an
// action lands rather than what it is: agent:env-non-production is the floor,
// and agent:env-production is held in addition to it to reach the environments
// OpenChoreo flags. A production environment requires both — the production
// grant is an extra permission stacked on the floor, not a wider substitute for
// it. That is not a free choice: the REST routes and the two MCP tools declare
// the floor statically and deny before this method is reached, so a rule of
// "production grant alone is sufficient" could never fire and would leave the
// two layers describing the same decision differently.
//
// The check lives here rather than in route middleware because the MCP surface
// declares tool permissions statically (mcp/tools/authz.go addTool) and has no
// HTTP request to read a target environment from. This is the one place both
// surfaces pass through, and mcp/tools/authz.go's withEffectiveScopes is what
// guarantees ctx carries the same scopes the tool gate used.
//
// The environment is returned even on a denial, because the caller wants the
// production flag for its audit record and this call has already paid for the
// lookup; it is nil only when the lookup itself failed. The cost is that an
// unresolvable environment fails the operation outright — deliberate, and
// called out in Task 5.
//
// Nothing here allows on failure. There is deliberately no fallback for an
// installation where no environment carries the flag: every environment is then
// non-production, which is what the model says and what the release notes must
// say too.
func (s *agentManagerService) requireEnvTier(
	ctx context.Context, ouID, envName string,
) (*models.EnvironmentResponse, error) {
	return requireEnvironmentTier(ctx, s.ocClient, s.logger, ouID, envName)
}

// requireEnvironmentTier is requireEnvTier without the service receiver, shared by other services.
func requireEnvironmentTier(
	ctx context.Context, oc client.OpenChoreoClient, logger *slog.Logger, ouID, envName string,
) (*models.EnvironmentResponse, error) {
	env, err := oc.GetEnvironment(ctx, ouID, envName)
	if err != nil {
		logger.Error("Failed to resolve environment for the tier check",
			"ouID", ouID, "environment", envName, "error", err)
		return nil, translateEnvironmentError(err)
	}
	// The floor is always required. Production adds to it rather than replacing
	// it, so the missing scope reported is the first one the caller lacks —
	// naming the production grant to someone who is also missing the floor would
	// send them after the wrong permission.
	required := []rbac.Permission{rbac.AgentEnvNonProduction}
	if env.IsProduction {
		required = append(required, rbac.AgentEnvProduction)
	}
	if perm, short := jwtassertion.FirstMissingScope(ctx, required...); short {
		// A middleware denial reaches the trail through recordAuthzDeny, which
		// uses audit.Record plus audit.Skip: the deny event *replaces* the
		// envelope, because the request never reached a handler. This denial is
		// different — the caller did reach the service layer, and on the
		// change-deployment-state path the controller has already opened an
		// attempt. RecordAncillary is therefore correct here (audit/emit.go:63-71:
		// facts about how a request was handled, envelope preserved), and the
		// consequence is deliberate: a tier refusal writes an authz:deny
		// alongside the envelope rather than in place of it, so "what was
		// attempted" survives. Status is left to the envelope for the same
		// reason. grantedScopes is set because every middleware authz:deny
		// carries it and anything alerting on the action reads it.
		audit.RecordAncillary(
			ctx, audit.ActionAuthzDeny,
			audit.Org(ouID),
			audit.Environment(envName),
			audit.OutcomeOpt(audit.OutcomeDeny),
			audit.RequiredPermissions(required...),
			audit.Detail("reason", "missing-environment-tier-scope"),
			audit.Detail("missingScope", perm.Scope()),
			audit.Detail("grantedScopes", jwtassertion.GrantedScopeCount(ctx)),
		)
		return env, fmt.Errorf("%w: %s is required to act on environment %q",
			utils.ErrForbidden, perm.Scope(), envName)
	}
	return env, nil
}

func findLowestEnvironment(promotionPaths []models.PromotionPath) string {
	if len(promotionPaths) == 0 {
		return ""
	}

	// Collect all target environments
	targets := make(map[string]bool)
	for _, path := range promotionPaths {
		for _, target := range path.TargetEnvironmentRefs {
			targets[target.Name] = true
		}
	}

	// Find a source environment that is not a target
	for _, path := range promotionPaths {
		if !targets[path.SourceEnvironmentRef] {
			return path.SourceEnvironmentRef
		}
	}
	return ""
}

// allPipelineEnvironmentNames returns every environment name that appears
// anywhere in a project's deployment pipeline (source or target). Used to
// filter an agent's org-wide AgentID bindings (Section 2.1 of the AgentID
// architecture doc: AgentIDs are provisioned per org-level environment, but a
// project only ever shows the bindings for environments in its own pipeline).
func allPipelineEnvironmentNames(promotionPaths []models.PromotionPath) map[string]bool {
	names := make(map[string]bool)
	for _, path := range promotionPaths {
		names[path.SourceEnvironmentRef] = true
		for _, target := range path.TargetEnvironmentRefs {
			names[target.Name] = true
		}
	}
	return names
}

// GetAgentIdentity returns the agent's AgentID binding for every environment in
// this project's deployment pipeline. AgentIDs are provisioned across every
// org-level environment (Section 2.1 of the AgentID architecture doc), but a
// project only ever shows the bindings for environments in its own pipeline —
// this filters the org-wide result down to that visibility rule. A safe GET:
// it never returns or destroys a secret. Use RegenerateAgentIdentitySecret to
// obtain a secret for an External agent.
func (s *agentManagerService) GetAgentIdentity(ctx context.Context, ouID string, projectName string, agentName string) ([]models.AgentIdentityEnvironmentView, error) {
	// No provisioning implementation: no identities to report.
	if s.agentThunderProvisioning == nil {
		return []models.AgentIdentityEnvironmentView{}, nil
	}
	views, err := s.agentThunderProvisioning.GetIdentityViews(ctx, ouID, projectName, agentName)
	if err != nil {
		return nil, err
	}

	visible, err := s.visiblePipelineEnvironments(ctx, ouID, projectName)
	if err != nil {
		return nil, err
	}

	filtered := make([]models.AgentIdentityEnvironmentView, 0, len(views))
	for _, v := range views {
		if visible[v.EnvironmentName] {
			filtered = append(filtered, v)
		}
	}
	return filtered, nil
}

// visiblePipelineEnvironments returns the set of environment names visible to
// projectName's deployment pipeline — AgentIDs are provisioned across every
// org-level environment (Section 2.1 of the AgentID architecture doc), but a
// project only ever sees the ones in its own pipeline. Shared by
// GetAgentIdentity (filtering a list) and requireVisibleEnvironment
// (checking a single name).
func (s *agentManagerService) visiblePipelineEnvironments(ctx context.Context, ouID, projectName string) (map[string]bool, error) {
	pipeline, err := s.ocClient.GetProjectDeploymentPipeline(ctx, ouID, projectName)
	if err != nil {
		s.logger.Error("Failed to get deployment pipeline for agent identity visibility", "projectName", projectName, "error", err)
		return nil, translatePipelineError(err)
	}
	return allPipelineEnvironmentNames(pipeline.PromotionPaths), nil
}

// requireVisibleEnvironment validates that environmentName is part of
// projectName's deployment pipeline — the same visibility rule GetAgentIdentity
// applies when filtering its org-wide binding list down to project scope.
func (s *agentManagerService) requireVisibleEnvironment(ctx context.Context, ouID, projectName, environmentName string) error {
	visible, err := s.visiblePipelineEnvironments(ctx, ouID, projectName)
	if err != nil {
		return err
	}
	if !visible[environmentName] {
		return fmt.Errorf("%w: %s", utils.ErrEnvironmentNotFound, environmentName)
	}
	return nil
}

// GetAgentRoles returns the Thunder roles assigned to the agent's AgentID in
// one environment, if that environment is part of this project's deployment
// pipeline.
func (s *agentManagerService) GetAgentRoles(ctx context.Context, ouID, projectName, agentName, environmentName string) ([]thundersvc.ThunderRole, error) {
	if s.agentThunderProvisioning == nil {
		return nil, fmt.Errorf("%w: %s in %s", utils.ErrAgentIdentityNotProvisioned, agentName, environmentName)
	}
	if err := s.requireVisibleEnvironment(ctx, ouID, projectName, environmentName); err != nil {
		return nil, err
	}
	return s.agentThunderProvisioning.GetAgentRoles(ctx, ouID, projectName, agentName, environmentName)
}

// GetAgentGroups returns the Thunder groups the agent's AgentID belongs to in
// one environment, if that environment is part of this project's deployment
// pipeline.
func (s *agentManagerService) GetAgentGroups(ctx context.Context, ouID, projectName, agentName, environmentName string) ([]thundersvc.ThunderGroup, error) {
	if s.agentThunderProvisioning == nil {
		return nil, fmt.Errorf("%w: %s in %s", utils.ErrAgentIdentityNotProvisioned, agentName, environmentName)
	}
	if err := s.requireVisibleEnvironment(ctx, ouID, projectName, environmentName); err != nil {
		return nil, err
	}
	return s.agentThunderProvisioning.GetAgentGroups(ctx, ouID, projectName, agentName, environmentName)
}

// RegenerateAgentIdentitySecret rotates the AgentID secret for one environment.
// The new secret is returned in the response for BOTH Internal and External
// agents — the caller already holds agent:update and just explicitly asked
// for a new credential, so withholding the value it produced would only
// force a second call to fetch it separately. ProvisioningType is included
// so the caller can tell which kind of agent this is without a separate lookup.
func (s *agentManagerService) RegenerateAgentIdentitySecret(ctx context.Context, ouID string, projectName string, agentName string, environmentName string) (*models.AgentRegenerateSecretResponse, error) {
	if s.agentThunderProvisioning == nil {
		return nil, utils.ErrAgentIdentityNotProvisioned
	}
	// AgentIDs are bound across every org environment, so the caller's project
	// scope has to be enforced here: rotate and return a secret only for an
	// environment the project's pipeline can see.
	if err := s.requireVisibleEnvironment(ctx, ouID, projectName, environmentName); err != nil {
		return nil, err
	}
	ownership, clientID, newSecret, err := s.agentThunderProvisioning.RegenerateSecret(ctx, ouID, projectName, agentName, environmentName)
	if err != nil {
		return nil, err
	}

	// Gateway Binding: an internal agent's running pod still holds the OLD
	// secret via its SecretReference-backed env var. Force an immediate Secret
	// re-sync + pod rollout so it picks up the rotated value. Best-effort —
	// the rotation itself already succeeded, so the response must report it
	// regardless. A failed refresh does NOT self-heal on its own: the pod's
	// env var only updates on an actual rollout, so it keeps serving the now-
	// invalidated old secret until something else redeploys it — surfaced to
	// the caller via WorkloadRefreshWarning instead of only being logged, so
	// this isn't a silent failure from the API consumer's point of view.
	var workloadRefreshWarning string
	if ownership == models.AgentProvisioningTypeInternal {
		if refreshErr := s.agentIdentityInjection.RefreshAfterRotation(ctx, ouID, projectName, agentName, environmentName); refreshErr != nil {
			s.logger.Warn("Failed to refresh agent identity credentials in workload after rotation",
				"agentName", agentName, "environment", environmentName, "error", refreshErr)
			workloadRefreshWarning = "The secret was rotated, but the running workload could not be refreshed automatically; " +
				"it will keep using the previous secret until its next deploy, promote, or rotation."
		}
	}

	return &models.AgentRegenerateSecretResponse{
		EnvironmentName:        environmentName,
		ProvisioningType:       ownership,
		ClientID:               clientID,
		ClientSecret:           newSecret,
		Status:                 models.AgentRegenerateSecretStatus,
		WorkloadRefreshWarning: workloadRefreshWarning,
	}, nil
}

// RevokeAgentIdentitySecret invalidates the AgentID secret for one environment.
// It never returns a usable secret — an explicit regenerate is required
// afterward to restore access.
func (s *agentManagerService) RevokeAgentIdentitySecret(ctx context.Context, ouID string, projectName string, agentName string, environmentName string) (models.AgentRevokeSecretResponse, error) {
	if s.agentThunderProvisioning == nil {
		return models.AgentRevokeSecretResponse{}, utils.ErrAgentIdentityNotProvisioned
	}
	if err := s.requireVisibleEnvironment(ctx, ouID, projectName, environmentName); err != nil {
		return models.AgentRevokeSecretResponse{}, err
	}
	clientID, err := s.agentThunderProvisioning.RevokeSecret(ctx, ouID, projectName, agentName, environmentName)
	if err != nil {
		return models.AgentRevokeSecretResponse{}, err
	}

	// Gateway Binding: strip the now-dead credential from the running pod so it
	// doesn't keep presenting a secret that can no longer mint tokens. Only the
	// pipeline's lowest environment carries these vars at the shared Workload
	// level (written there by the deploy flow) — removing workload-level vars
	// while revoking any OTHER environment's credential would break the lowest
	// environment's pod. Best-effort: the revoke itself already succeeded.
	//
	// includeWorkloadLevel is true only for the pipeline's lowest environment
	// (the deploy flow's shared Workload CR only needs clearing there).
	// workloadRefreshWarning is set on the response whenever that cleanup
	// couldn't be confirmed, so a caller knows the running pod may still
	// reference the revoked credential.
	var workloadRefreshWarning string
	includeWorkloadLevel := false
	lowestEnv := ""
	if pipeline, pipeErr := s.ocClient.GetProjectDeploymentPipeline(ctx, ouID, projectName); pipeErr != nil {
		s.logger.Warn("Failed to resolve deployment pipeline during identity revoke cleanup; skipping workload-level env removal",
			"agentName", agentName, "environment", environmentName, "error", pipeErr)
		workloadRefreshWarning = "Could not confirm whether this is the deployment pipeline's lowest environment, " +
			"so its shared workload-level credentials were left untouched as a precaution."
	} else {
		lowestEnv = findLowestEnvironment(pipeline.PromotionPaths)
		includeWorkloadLevel = lowestEnv == environmentName
	}
	if removeErr := s.agentIdentityInjection.RemoveForEnvironment(ctx, ouID, projectName, agentName, environmentName, includeWorkloadLevel); removeErr != nil {
		s.logger.Warn("Failed to remove agent identity credentials from workload after revoke",
			"agentName", agentName, "environment", environmentName, "error", removeErr)
		workloadRefreshWarning = "The secret was revoked, but the running workload could not be refreshed automatically; " +
			"it may keep referencing the revoked credential until this is confirmed or the workload is redeployed."
	} else if s.identityManagedByControlPlane() && lowestEnv != "" && !includeWorkloadLevel {
		// Removing a non-lowest environment's overrides would hand it the lowest
		// environment's credential through the shared Workload, so keep it
		// neutralized until a regenerate writes the environment's own.
		placeholders, placeholderErr := s.neutralIdentityEnvVars(ctx, ouID, projectName, agentName, lowestEnv)
		if placeholderErr == nil && len(placeholders) > 0 {
			placeholderErr = withReleaseBindingRetry(ctx, func() error {
				return s.ocClient.UpdateReleaseBindingEnvVars(ctx, ouID, projectName, agentName, environmentName, placeholders)
			})
		}
		if placeholderErr != nil {
			s.logger.Warn("Failed to neutralize agent identity env vars after revoke",
				"agentName", agentName, "environment", environmentName, "error", placeholderErr)
			workloadRefreshWarning = "The secret was revoked, but the running workload could not be refreshed automatically; " +
				"it may keep referencing another environment's credential until this is confirmed or the workload is redeployed."
		}
	}

	return models.AgentRevokeSecretResponse{
		EnvironmentName:        environmentName,
		ClientID:               clientID,
		Status:                 models.AgentRevokeSecretStatus,
		WorkloadRefreshWarning: workloadRefreshWarning,
	}, nil
}

// ProvisionAgentIdentity provisions an AgentID for one environment that doesn't
// have one yet — for example, an agent that existed before this environment
// did (or before it entered the project's pipeline). Internal agents normally
// get their AgentIDs automatically during deployment/promotion, but this
// idempotent repair path also covers older agents whose binding is missing.
//
// alreadyExisted is true when a binding for this environment was already
// present (any status) — the caller uses this to choose between 200 (nothing
// new happened, here's the current state) and 202 (provisioning was just
// kicked off in the background).
func (s *agentManagerService) ProvisionAgentIdentity(ctx context.Context, ouID string, projectName string, agentName string, environmentName string) (models.AgentIdentityEnvironmentView, bool, error) {
	if s.agentThunderProvisioning == nil {
		return models.AgentIdentityEnvironmentView{}, false, utils.ErrAgentIdentityNotProvisioned
	}
	if err := s.requireVisibleEnvironment(ctx, ouID, projectName, environmentName); err != nil {
		return models.AgentIdentityEnvironmentView{}, false, err
	}
	agent, err := s.ocClient.GetComponent(ctx, ouID, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to fetch agent for identity provisioning", "agentName", agentName, "error", err)
		return models.AgentIdentityEnvironmentView{}, false, translateAgentError(err)
	}
	var provisioningType models.AgentProvisioningType
	switch agent.Provisioning.Type {
	case string(utils.InternalAgent):
		provisioningType = models.AgentProvisioningTypeInternal
	case string(utils.ExternalAgent):
		provisioningType = models.AgentProvisioningTypeExternal
	default:
		return models.AgentIdentityEnvironmentView{}, false, fmt.Errorf(
			"%w: agent %q has unsupported provisioning type %q",
			utils.ErrInvalidInput, agentName, agent.Provisioning.Type,
		)
	}

	if _, err := s.ocClient.GetEnvironment(ctx, ouID, environmentName); err != nil {
		s.logger.Error("Failed to fetch environment for identity provisioning", "environmentName", environmentName, "error", err)
		return models.AgentIdentityEnvironmentView{}, false, translateEnvironmentError(err)
	}

	var requestedBy string
	if callerClaims := jwtassertion.GetTokenClaims(ctx); callerClaims != nil {
		requestedBy = callerClaims.Sub
	}

	alreadyExisted, err := s.agentThunderProvisioning.ProvisionForEnvironmentIfMissing(
		ctx, ouID, projectName, agentName, environmentName, provisioningType, requestedBy,
	)
	if err != nil {
		return models.AgentIdentityEnvironmentView{}, false, err
	}

	views, err := s.agentThunderProvisioning.GetIdentityViews(ctx, ouID, projectName, agentName)
	if err != nil {
		return models.AgentIdentityEnvironmentView{}, alreadyExisted, err
	}
	for _, v := range views {
		if v.EnvironmentName == environmentName {
			return v, alreadyExisted, nil
		}
	}
	// Upsert inside ProvisionForEnvironmentIfMissing is synchronous, so the row
	// (at minimum PENDING) must already be visible to this read.
	return models.AgentIdentityEnvironmentView{}, alreadyExisted, fmt.Errorf("agent thunder binding for %s/%s vanished immediately after being provisioned", agentName, environmentName)
}

// RetryAgentIdentityProvisioning resets a failed AgentID binding and
// re-attempts provisioning, for both Internal and External agents.
func (s *agentManagerService) RetryAgentIdentityProvisioning(ctx context.Context, ouID string, projectName string, agentName string, environmentName string) (models.AgentIdentityEnvironmentView, error) {
	if s.agentThunderProvisioning == nil {
		return models.AgentIdentityEnvironmentView{}, utils.ErrAgentIdentityNotProvisioned
	}
	if err := s.requireVisibleEnvironment(ctx, ouID, projectName, environmentName); err != nil {
		return models.AgentIdentityEnvironmentView{}, err
	}
	return s.agentThunderProvisioning.RetryProvisioning(ctx, ouID, projectName, agentName, environmentName)
}

// PromoteAgent promotes an agent from one environment to another.
func (s *agentManagerService) PromoteAgent(ctx context.Context, ouID string, projectName string, agentName string, req *spec.PromoteAgentRequest) error {
	s.logger.Info("Promoting agent", "agentName", agentName, "ouID", ouID, "projectName", projectName,
		"sourceEnvironment", req.SourceEnvironment, "targetEnvironment", req.TargetEnvironment)

	// Validate organization exists
	org, err := s.ocClient.GetOrganization(ctx, ouID)
	if err != nil {
		s.logger.Error("Failed to find organization", "ouID", ouID, "error", err)
		return translateOrgError(err)
	}

	// Validate agent exists and is an internal agent
	agent, err := s.ocClient.GetComponent(ctx, org.Name, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to fetch agent from OpenChoreo", "agentName", agentName, "error", err)
		return translateAgentError(err)
	}
	if agent.Provisioning.Type != string(utils.InternalAgent) {
		return fmt.Errorf("promote operation is not supported for agent type: '%s'", agent.Provisioning.Type)
	}

	// agentCardCorsConfig only applies to API-type (and, within that, A2A) agents. A
	// non-API agent (e.g. a chat agent) never reaches the isAPIAgent block below, where
	// the rest of card CORS resolution/validation happens — so it needs its own guard
	// here, before any side effect, or a request that should be rejected would instead
	// silently succeed with the card CORS config ignored.
	isAPIAgent := agent.Type.Type == string(utils.AgentTypeAPI)
	if !isAPIAgent {
		if err := validateCardCORS(false, req.AgentCardCorsConfig, nil); err != nil {
			return err
		}
	}

	// Validate promotion path exists: get deployment pipeline and verify source → target is valid
	pipeline, err := s.ocClient.GetProjectDeploymentPipeline(ctx, ouID, projectName)
	if err != nil {
		s.logger.Error("Failed to fetch deployment pipeline", "ouID", ouID, "projectName", projectName, "error", err)
		return translatePipelineError(err)
	}

	if !isValidPromotionPath(pipeline.PromotionPaths, req.SourceEnvironment, req.TargetEnvironment) {
		return fmt.Errorf("invalid promotion path: %s → %s is not allowed by the deployment pipeline", req.SourceEnvironment, req.TargetEnvironment)
	}

	// Promotion is the operation the removed agent:promote scope conflated:
	// moving into staging and moving into production were one permission. The
	// tier splits them, against the target the caller actually named.
	//
	// This resolves the target environment once for the whole promotion — the
	// gateway-artifact branch below reads it rather than fetching it again, as
	// the deploy path already does with its own requireEnvTier result.
	targetEnv, err := s.requireEnvTier(ctx, ouID, req.TargetEnvironment)
	if err != nil {
		return err
	}
	if isAPIAgent {
		if err := s.requireIngressGateway(ouID, targetEnv); err != nil {
			return err
		}
	}

	// Refuse a promote the Component controller cannot act on, for the same reason DeployAgent
	// does: PromoteComponent's writes land on the Component regardless, but no new release is
	// cut for the target environment, so the caller sees a successful promote that changed
	// nothing. The block is component-scoped, so a blocked component blocks every environment.
	// Checked after the tier, so a caller without access to the target environment gets 403
	// rather than the component's state, and before the first write.
	if block, blockErr := s.ocClient.GetComponentReconcileBlock(ctx, ouID, agentName); blockErr != nil {
		// Best-effort: a failed pre-flight must not block an otherwise valid promote.
		s.logger.Warn("promote pre-flight: failed to read component conditions",
			"agentName", agentName, "ouID", ouID, "error", blockErr)
	} else if block != nil {
		s.logger.Error("promote rejected: component cannot be reconciled",
			"agentName", agentName, "ouID", ouID, "targetEnvironment", req.TargetEnvironment,
			"reason", block.Reason, "message", block.Message)
		return fmt.Errorf("%w: %s: %s", utils.ErrComponentNotReconcilable, block.Reason, block.Message)
	}

	// Check if a deployment is already in progress in target environment
	inProgress, err := s.ocClient.IsDeploymentInProgress(ctx, ouID, agentName, req.TargetEnvironment)
	if err != nil {
		s.logger.Warn("Failed to check deployment status in target environment", "agentName", agentName, "environment", req.TargetEnvironment, "error", err)
	} else if inProgress {
		return fmt.Errorf("%w for agent %s in environment %s", utils.ErrDeploymentInProgress, agentName, req.TargetEnvironment)
	}

	// The target environment's cell namespace is owned by a ProjectReleaseBinding.
	// A project promoted into an environment for the first time — or into one
	// added after the project was created — has no binding there yet, and the
	// promoted release binding would fail to apply with `namespaces "dp-..." not
	// found`.
	//
	// This runs before the first write to the target environment (AgentID
	// provisioning, the API key, the persisted agent config), so a promotion
	// that cannot get a namespace leaves no half-provisioned target behind. It
	// runs after the request-shape guards above so a promotion they already
	// reject does not create a binding for an environment nothing was promoted
	// into. The configuration guards below still run after it, so a promotion
	// they reject can leave an unused binding behind — a binding is an empty,
	// reusable namespace claim, and the next promotion into that environment
	// adopts it.
	if err := s.ocClient.EnsureProjectReleaseBinding(ctx, ouID, projectName, req.TargetEnvironment); err != nil {
		s.logger.Error("Failed to ensure project release binding before promote",
			"ouID", ouID, "projectName", projectName, "environment", req.TargetEnvironment, "error", err)
		return fmt.Errorf("failed to prepare environment %q for promotion: %w", req.TargetEnvironment, err)
	}

	// Bind the agent's MCP connections in the target before any guard judges it. A
	// connection attached before the target joined the pipeline has no configuration there
	// at all, so the system-managed-keys guard below would refuse it as unconfigured — ahead
	// of assertMCPBindingsSurvivePromotion, whose own backfill would have fixed it. Running
	// here, after the target's namespace exists, lets every guard see the target as it will
	// actually be. Best-effort: a failure is logged and the guards decide either way.
	if err := s.agentConfigurationService.ReconcileMCPBindingsForAgentEnvironment(
		ctx, agentName, ouID, projectName, req.TargetEnvironment,
	); err != nil {
		s.logger.Warn("Failed to reconcile MCP bindings in the promotion target; guards will judge it as-is",
			"agentName", agentName, "targetEnvironment", req.TargetEnvironment, "error", err)
	}

	// System-managed env vars (LLM provider URL/key, MCP, etc.) live per-environment in
	// agent_env_config_variables_mapping. Promotion must enforce this invariant: if the
	// SOURCE environment has any system-managed vars, the TARGET environment must also
	// have its own — otherwise the agent would silently lose those managed bindings. This check runs in
	// both useConfigFromSourceEnv branches so the rule is uniform.
	srcSystemKeys, err := s.agentConfigurationService.ListSystemManagedEnvVarKeys(ctx, agentName, ouID, projectName, req.SourceEnvironment)
	if err != nil {
		s.logger.Error("Failed to fetch source env system-managed env var keys for promotion", "agentName", agentName, "error", err)
		return fmt.Errorf("failed to fetch source env system-managed keys: %w", err)
	}
	tgtSystemKeys, err := s.agentConfigurationService.ListSystemManagedEnvVarKeys(ctx, agentName, ouID, projectName, req.TargetEnvironment)
	if err != nil {
		s.logger.Error("Failed to fetch target env system-managed env var keys for promotion", "agentName", agentName, "error", err)
		return fmt.Errorf("failed to fetch target env system-managed keys: %w", err)
	}
	if len(srcSystemKeys) > 0 && len(tgtSystemKeys) == 0 {
		s.logPromotionBlocked(ouID, projectName, agentName, req.TargetEnvironment,
			"the agent has LLM/system configuration in the source environment but none in the target — promoting would "+
				"deploy it without the system variables it needs",
			"sourceEnvironment", req.SourceEnvironment)
		message, reason := s.missingTargetConfigText(ctx, agentName, ouID, projectName, req.SourceEnvironment, req.TargetEnvironment)
		return utils.NewInvalidInputError(message, reason)
	}

	// The check above only asks whether the target has ANY system-managed keys, and keys
	// from every configuration type count. MCP connections are bound across the whole
	// pipeline at creation while LLM providers are configured in the entry environment only,
	// so an agent with both would pass on its MCP rows alone and deploy with no LLM provider.
	if len(srcSystemKeys) > 0 {
		if err := s.assertLLMConfigsPresentInTarget(ctx, agentName, ouID, projectName, req.SourceEnvironment, req.TargetEnvironment); err != nil {
			return err
		}
	}

	// The key-presence check above cannot see a connection that is present but dead: an MCP
	// connection configured for the target environment still has its env var rows there, so
	// tgtSystemKeys is non-empty, yet its URL and API key resolve to empty strings when the
	// proxy has no endpoint bound to that environment. Promoting anyway produces an agent
	// that starts and fails on every tool call. Compare against the source so a connection
	// that is unbound in both environments (deliberately not offered there) still promotes.
	if err := s.assertMCPBindingsSurvivePromotion(ctx, agentName, ouID, projectName, req.SourceEnvironment, req.TargetEnvironment); err != nil {
		return err
	}

	// Build the target environment's system-managed env vars from the DB. We always
	// inject these so the target binding has its OWN system credentials, regardless of
	// whether we're cloning from source or taking user overrides.
	var tgtSystemEnvVars []client.EnvVar
	if len(tgtSystemKeys) > 0 {
		tgtSystemEnvVars, err = s.agentConfigurationService.BuildSystemManagedEnvVarsFromConfig(ctx, agentName, ouID, projectName, req.TargetEnvironment)
		if err != nil {
			s.logger.Error("Failed to build target env system-managed vars from config", "agentName", agentName, "error", err)
			return fmt.Errorf("failed to build target env system-managed vars: %w", err)
		}
	}

	// AgentID credentials are strictly per-environment: the source environment's
	// client ID/secret must NEVER travel to the target. Marking the identity keys
	// as system-managed in BOTH sets makes the useSource clone strip them from the
	// copied overrides and the user-driven branch drop echoed copies from req.Env.
	// This runs AFTER the src-vs-tgt validation above, which must only compare
	// DB-backed LLM/system configuration. The target environment's own identity
	// vars are appended below.
	srcSystemKeys = mergeAgentIdentityEnvVarKeys(srcSystemKeys)
	tgtSystemKeys = mergeAgentIdentityEnvVarKeys(tgtSystemKeys)

	// The agent API key is system-owned only for agents whose source release has the
	// env-injection trait: promoteAgentAPIKey issues the target its own key below, so copies
	// cloned from the source or sent in the request are dropped. Other agents never receive
	// one, so AMP_AGENT_API_KEY stays an ordinary variable for them.
	var agentAPIKeyTrait client.ReleaseAgentAPIKeyTrait
	if isAPIAgent {
		agentAPIKeyTrait, err = s.ocClient.GetReleaseAgentAPIKeyTrait(ctx, ouID, agentName, req.SourceEnvironment)
		if err != nil {
			return fmt.Errorf("failed to read the source environment's env-injection trait: %w", err)
		}
		// A release built before the key moved to env vars fetches the key from the trait's
		// path, and AMS can only give the target a path of its own by reading the
		// SecretReference, which is not allowed everywhere. Without the target's own path the
		// release would fall back to the first environment's key, and the target's traces
		// would be attributed to that environment, so refuse before the key is issued or the
		// target is promoted.
		if agentAPIKeyTrait.Attached && !agentAPIKeyTrait.TakesEnvVarKey {
			targetAPIKeySecretRef, err := s.ocClient.GetReleaseBindingAgentAPIKeySecretRef(ctx, ouID, agentName, req.TargetEnvironment)
			if err != nil {
				return fmt.Errorf("failed to read the target environment's agent API key config: %w", err)
			}
			if targetAPIKeySecretRef == "" {
				s.logPromotionBlocked(ouID, projectName, agentName, req.TargetEnvironment,
					"the source release predates delivering the agent API key by env var and the target has no key path of its own",
					"sourceEnvironment", req.SourceEnvironment)
				return fmt.Errorf("%w: the release in %q was built before the agent API key moved to environment variables; "+
					"deploy the agent again, promote the new release up to %q if it is not the first environment, "+
					"then promote it to %q",
					utils.ErrPromotionNeedsRedeploy, req.SourceEnvironment, req.SourceEnvironment, req.TargetEnvironment)
			}
		}
		if agentAPIKeyTrait.Attached {
			srcSystemKeys = mergeAgentAPIKeyEnvVarKey(srcSystemKeys)
			tgtSystemKeys = mergeAgentAPIKeyEnvVarKey(tgtSystemKeys)
		}
	}

	// Best-effort kick-off: the target environment may have been added to the
	// org AFTER this agent was created, so its AgentID binding could be
	// missing entirely (agent-creation only provisions into environments that
	// existed at that time). Must happen BEFORE building envOverrides below,
	// since the hard block right after this call needs the binding's state
	// already resolved. Skipped when AgentThunder provisioning is disabled
	// for this deployment — nothing can create a new binding in that case,
	// but the readiness check and hard block below still apply.
	//
	// CP_MANAGED never triggers or waits for AgentID provisioning here: workload
	// promotion and AgentID promotion are separate. AgentIDs are promoted only
	// in the background (at agent creation and by the topology pass), so this
	// request just reads whatever the target has.
	cpManaged := s.identityManagedByControlPlane()
	if !cpManaged && s.agentThunderProvisioning != nil {
		var requestedBy string
		if callerClaims := jwtassertion.GetTokenClaims(ctx); callerClaims != nil {
			requestedBy = callerClaims.Sub
		}
		if _, err := s.agentThunderProvisioning.ProvisionForEnvironmentIfMissing(
			ctx, ouID, projectName, agentName, req.TargetEnvironment, models.AgentProvisioningTypeInternal, requestedBy,
		); err != nil {
			s.logger.Warn("Failed to ensure AgentID for promotion target environment before promoting", "agentName", agentName, "environment", req.TargetEnvironment, "error", err)
		}
	}

	// Read unconditionally, mirroring the deploy path (DeployAgent):
	// s.agentThunderProvisioning only gates minting a NEW credential (the
	// kick-off above), not reading one that already exists — a real
	// credential can still be sitting in the shared Workload CR even after
	// provisioning is later disabled for this deployment.
	// identityNeutralized is set when the CP_MANAGED path below promotes with
	// empty placeholders instead of the target's own credentials.
	identityNeutralized := false
	tgtIdentityEnvVars, idErr := s.agentIdentityInjection.EnvVarsForEnvironment(ctx, ouID, projectName, agentName, req.TargetEnvironment)
	if idErr != nil {
		s.logger.Error("Failed to build target env agent identity env vars, aborting promotion to prevent credential loss",
			"agentName", agentName, "environment", req.TargetEnvironment, "error", idErr)
		return fmt.Errorf("failed to build target env agent identity env vars: %w", idErr)
	}
	if len(tgtIdentityEnvVars) == 0 && !cpManaged && s.agentThunderProvisioning != nil {
		// The kick-off above only just wrote a PENDING row and kicked off its
		// Thunder call on a detached goroutine — checking readiness this soon
		// virtually always sees it still in flight, so promoting to a brand
		// new environment would otherwise ALWAYS fail once before a manual
		// retry succeeds. A Thunder+OpenBao round trip normally finishes in
		// well under a second, so give it a short, bounded chance to land
		// before falling through to the hard block below. Only meaningful when
		// a kick-off actually happened above — with provisioning disabled
		// there is nothing in flight to wait out.
		tgtIdentityEnvVars = s.pollForTargetIdentityReady(ctx, ouID, projectName, agentName, req.TargetEnvironment)
	}
	if len(tgtIdentityEnvVars) == 0 {
		lowestEnv := findLowestEnvironment(pipeline.PromotionPaths)
		if cpManaged {
			// CP_MANAGED: an AgentID problem must never stop the workload from
			// promoting. Neutralize instead of blocking: an empty override for
			// every identity key keeps the target pod from inheriting the
			// lowest environment's credentials, and the real values replace the
			// placeholders when the binding completes (see
			// identityEnvVarsInSync and the reconcile after the promote below).
			placeholders, placeholderErr := s.neutralIdentityEnvVars(ctx, ouID, projectName, agentName, lowestEnv)
			if placeholderErr != nil {
				s.logger.Error("Failed to check lowest env agent identity state for promotion safety, aborting promotion to prevent credential loss",
					"agentName", agentName, "lowestEnvironment", lowestEnv, "error", placeholderErr)
				return fmt.Errorf("failed to check lowest environment agent identity state: %w", placeholderErr)
			}
			if len(placeholders) > 0 {
				tgtIdentityEnvVars = placeholders
				identityNeutralized = true
				s.logger.Warn("Promoting without the target environment's own AgentID; its credentials will be injected when ready",
					"ouID", ouID, "projectName", projectName, "agentName", agentName,
					"targetEnvironment", req.TargetEnvironment, "bindingStatus", s.identityBindingStatusForLog(ctx, ouID, projectName, agentName, req.TargetEnvironment))
			}
		} else {
			// HARD BLOCK in LEGACY_DIRECT: the lowest environment's real
			// identity is written into the shared OpenChoreo Workload CR,
			// inherited by every environment unless a ReleaseBinding overrides
			// it. If the target's own identity isn't ready, nothing overrides
			// those keys and the promoted pod would silently start up with the
			// lowest environment's real credentials: a cross-environment leak.
			// Only enforced when the lowest environment actually holds a real
			// credential; a pipeline that has never used AgentID has nothing to
			// leak and must not be blocked from promoting.
			lowestEnvVars, lowestErr := s.agentIdentityInjection.EnvVarsForEnvironment(ctx, ouID, projectName, agentName, lowestEnv)
			if lowestErr != nil {
				s.logger.Error("Failed to check lowest env agent identity state for promotion safety, aborting promotion to prevent credential loss",
					"agentName", agentName, "lowestEnvironment", lowestEnv, "error", lowestErr)
				return fmt.Errorf("failed to check lowest environment agent identity state: %w", lowestErr)
			}
			if len(lowestEnvVars) > 0 {
				return s.buildPromotionIdentityBlockedError(ctx, ouID, projectName, agentName, req.TargetEnvironment)
			}
		}
	}

	var envOverrides []client.EnvVar
	var fileOverrides []client.FileVar

	useSource := req.UseConfigFromSourceEnv != nil && *req.UseConfigFromSourceEnv
	if useSource {
		// Clone the source env's workload overrides, but scrub source's system-managed
		// keys — they're env-specific and must be replaced with the target's own.
		srcEnvVars, srcFileVars, err := s.ocClient.GetSourceEnvWorkloadOverrides(ctx, ouID, agentName, req.SourceEnvironment)
		if err != nil {
			s.logger.Error("Failed to fetch source env workload overrides for promotion", "agentName", agentName, "error", err)
			return fmt.Errorf("failed to fetch source env workload overrides: %w", err)
		}
		for _, ev := range srcEnvVars {
			if !srcSystemKeys[ev.Key] {
				envOverrides = append(envOverrides, ev)
			}
		}
		fileOverrides = srcFileVars

		// The cloned overrides reference the SOURCE environment's secret by name.
		// Give the target environment its own copy and re-point the references,
		// so a later secret edit in one environment cannot break the other.
		envOverrides, fileOverrides, err = s.cloneEnvSecretForPromotion(ctx, ouID, projectName, agentName, req.SourceEnvironment, req.TargetEnvironment, envOverrides, fileOverrides)
		if err != nil {
			s.logger.Error("Failed to clone env secret for promotion", "agentName", agentName, "error", err)
			return fmt.Errorf("failed to clone environment secret for promotion: %w", err)
		}
	} else {
		// User-driven overrides: only what the request carries (plus target system vars
		// appended below). Source env's user-managed env/files are NOT inherited.
		userEnv := req.Env
		if len(tgtSystemKeys) > 0 && len(req.Env) > 0 {
			userEnv = make([]spec.EnvironmentVariable, 0, len(req.Env))
			for _, env := range req.Env {
				if tgtSystemKeys[env.Key] {
					s.logger.Debug("Filtering system-managed env var from promote request", "key", env.Key)
					continue
				}
				userEnv = append(userEnv, env)
			}
		}
		// Nil (caller sent nothing) and empty (caller cleared the list) must stay distinguishable:
		// an empty list is a deliberate "this environment has none", so it still has to be
		// processed and written as an explicit override rather than skipped.
		//
		// processEnvVars is also the sole writer of file-mount secrets to the KV store (it handles
		// env and file secrets together on one path), so it must run whenever the request carries
		// files, even with no env vars — otherwise processFileVars emits a secretKeyRef to a secret
		// that was never created.
		if req.Env != nil || req.Files != nil {
			processed, err := s.processEnvVars(ctx, ouID, projectName, req.TargetEnvironment, agentName, userEnv, req.Files)
			if err != nil {
				s.logger.Error("Failed to process environment variables for promotion", "agentName", agentName, "error", err)
				return fmt.Errorf("failed to process environment variables: %w", err)
			}
			envOverrides = append(envOverrides, processed...)
			// An explicit empty req.Env means "this environment has none", and PromoteComponent
			// tells nil (leave the binding's env alone) from empty (replace it with nothing) —
			// so the cleared list has to reach it as a non-nil empty slice rather than the nil
			// that appending zero processed entries leaves behind. Gated on req.Env because a
			// files-only request must not clear env vars it never mentioned.
			if req.Env != nil && envOverrides == nil {
				envOverrides = []client.EnvVar{}
			}
		}
		if req.Files != nil {
			processed, err := s.processFileVars(ctx, ouID, projectName, req.TargetEnvironment, agentName, req.Files)
			if err != nil {
				s.logger.Error("Failed to process file mounts for promotion", "agentName", agentName, "error", err)
				return fmt.Errorf("failed to process file mounts: %w", err)
			}
			fileOverrides = processed
			if fileOverrides == nil {
				fileOverrides = []client.FileVar{}
			}
		}
	}

	// Always inject the target env's system-managed vars. In the useSource branch this
	// replaces the source vars we just stripped; in the user-driven branch it ensures
	// the agent has its target-env wiring even if the user supplied no overrides.
	envOverrides = append(envOverrides, tgtSystemEnvVars...)
	// Same for the target env's own AgentID credentials (nil when the target's
	// identity hasn't finished provisioning — the post-provisioning hook injects
	// them once it does).
	envOverrides = append(envOverrides, tgtIdentityEnvVars...)

	// Build trait environment configs for per-environment trait overrides
	var traitEnvConfigs map[string]interface{}
	var promoteCTConfigs map[string]interface{}
	// The target's config, saved once the promote succeeds.
	var targetConfig *models.AgentConfig
	// The target's artifact, when the promoted release is legacy: its api-configuration trait serves the agent.
	var legacyArtifact *models.Artifact
	if isAPIAgent {
		// Resolve config values: request > source env DB > defaults
		var existingConfig *models.AgentConfig
		cfg, configErr := s.agentConfigRepo.Get(ctx, ouID, projectName, agentName, req.SourceEnvironment)
		switch {
		case errors.Is(configErr, repositories.ErrAgentConfigNotFound):
			// No saved config for the source env — fall back to request/defaults.
		case configErr != nil:
			return fmt.Errorf("failed to read source environment %q config: %w", req.SourceEnvironment, configErr)
		default:
			existingConfig = cfg
		}

		// Deploy-settings precedence (CORS, API key security, auto instrumentation,
		// resilience timeout): request fields → source env's saved AgentConfig → off.
		// When useConfigFromSourceEnv=true, the validator guarantees the request fields
		// are nil, so the resolved settings fall through to the source env's saved
		// AgentConfig. When useConfigFromSourceEnv=false the request takes precedence
		// where set; any unset field falls back to the source env's values.
		tracingCfg := resolveTracingConfig(existingConfig, req.EnableAutoInstrumentation, false)
		apiCfg := resolveAPIConfig(existingConfig, req.EnableApiKeySecurity, req.CorsConfig, req.EnableOAuthSecurity, req.OauthConfig, false)
		isA2AAgent := utils.IsA2AAgentSubType(agent.Type.SubType)
		if isA2AAgent {
			apiCfg = withA2AVersionHeader(apiCfg)
		}
		cardCORSOverride := resolveCardCORSOverride(existingConfig, req.AgentCardCorsConfig)
		if err := validateCardCORS(isA2AAgent, req.AgentCardCorsConfig, cardCORSOverride); err != nil {
			return err
		}
		resilienceTimeoutSeconds, err := resolveResilienceTimeoutSeconds(existingConfig, req.ResilienceTimeoutSeconds, false)
		if err != nil {
			return err
		}
		if err := validateAuthExclusivity(apiCfg); err != nil {
			return err
		}
		if err := validateOAuthSecurityConfig(apiCfg); err != nil {
			return err
		}
		policies := buildPolicies(apiCfg)

		if err := s.validateOAuthIssuersInEnvironment(targetEnv.UUID, apiCfg); err != nil {
			return err
		}

		// PromoteComponent binds the source environment's release, so its traits decide the target's shape.
		if shape, _ := agentGatewayShapeOf(agent); shape == restAgentShape {
			sourceTraits, _, err := s.ocClient.GetReleaseBindingTraits(ctx, ouID, agentName, req.SourceEnvironment)
			if err != nil {
				return fmt.Errorf("failed to read the source environment's release traits: %w", err)
			}
			if slices.Contains(sourceTraits, client.TraitAPIManagement) {
				legacyArtifact, err = legacyAgentEnvAPIArtifact(s.db, s.artifactRepo, ouID, projectName, agentName, targetEnv.UUID)
				if err != nil {
					return fmt.Errorf("failed to ensure target env API artifact: %w", err)
				}
			}
		}
		legacyArtifactID := ""
		if legacyArtifact != nil {
			legacyArtifactID = legacyArtifact.UUID.String()
		}

		promotePythonBuildpack := agent.Build != nil && agent.Build.Buildpack != nil && agent.Build.Buildpack.Language == string(utils.LanguagePython)
		promoteBallerinaBuildpack := agent.Build != nil && agent.Build.Buildpack != nil && agent.Build.Buildpack.Language == string(utils.LanguageBallerina)
		// Resolve the instrumentation version for the target env: request override
		// (validated) -> source env's pinned version. The resolved version is
		// persisted below and its image is written as a per-env override.
		promoteLanguageVersion := ""
		if agent.Build != nil && agent.Build.Buildpack != nil {
			promoteLanguageVersion = agent.Build.Buildpack.LanguageVersion
		}
		var existingInstrumentationVersion *string
		if existingConfig != nil {
			existingInstrumentationVersion = existingConfig.InstrumentationVersion
		}
		resolvedInstrumentationVersion, promoteInstrumentationImage, resolveErr := s.resolveInstrumentationImageOverride(
			promotePythonBuildpack, promoteLanguageVersion, req.InstrumentationVersion.Get(), existingInstrumentationVersion,
		)
		if resolveErr != nil {
			return resolveErr
		}
		traitEnvConfigs = buildTraitEnvConfigs(agentName, policies, legacyArtifactID, resilienceTimeoutSeconds, promotePythonBuildpack, promoteBallerinaBuildpack, tracingCfg.EnableAutoInstrumentation, promoteInstrumentationImage, legacyArtifact != nil)
		promoteCTConfigs = buildComponentTypeEnvConfigs(targetEnv)

		// The target environment gets its own agent API key. Copies cloned from the source
		// environment or sent in the request were dropped above as system-managed, and the
		// promotion replaces the target's env vars, so a key that cannot be issued aborts it
		// rather than leave the target without one.
		if err := s.promoteAgentAPIKey(ctx, ouID, projectName, agentName, req.TargetEnvironment, agentAPIKeyTrait, &envOverrides, traitEnvConfigs); err != nil {
			return err
		}

		var promoteResilienceTimeoutSeconds *int32
		if resilienceTimeoutSeconds > 0 {
			promoteResilienceTimeoutSeconds = &resilienceTimeoutSeconds
		}
		// Persist config for the target environment
		agentConfig := agentConfigFromAPIConfig(ouID, projectName, agentName, req.TargetEnvironment, apiCfg)
		agentConfig.EnableAutoInstrumentation = tracingCfg.EnableAutoInstrumentation
		agentConfig.InstrumentationVersion = resolvedInstrumentationVersion
		agentConfig.ResilienceTimeoutSeconds = promoteResilienceTimeoutSeconds
		agentConfig.SetCardCORSOverride(cardCORSOverride)
		targetConfig = agentConfig
	}

	// Promote via OC client. Outside CP_MANAGED the target environment's AgentID
	// is already guaranteed to exist and be COMPLETED at this point (the
	// pre-promote hard block above returns before reaching here otherwise), so
	// there is nothing left to provision for it after a successful promote. In
	// CP_MANAGED it may still be on its way: the target then carries empty
	// placeholders and the credentials are injected when it completes.
	// A promotion is how an agent reaches production, so the record names both
	// ends of the move rather than just the resource.
	//
	// isProduction is recorded now that the tier check above has already
	// resolved the target environment. It used to be omitted because enriching
	// the record would have meant an extra OpenChoreo round-trip; that lookup is
	// on the authorization path today, so the flag is free.
	promoteAttempt, auditErr := audit.Begin(
		ctx, audit.ActionAgentPromote,
		audit.Org(ouID),
		audit.ResourceNamed(audit.ResourceAgent, agent.UUID, agentName),
		audit.Project(projectName),
		audit.Environment(req.TargetEnvironment),
		audit.Detail("agentName", agentName),
		audit.Detail("sourceEnv", req.SourceEnvironment),
		audit.Detail("targetEnv", req.TargetEnvironment),
		audit.Detail("isProduction", targetEnv.IsProduction),
		audit.Detail("environment", req.TargetEnvironment),
	)
	if auditErr != nil {
		s.logger.Error("Refusing to promote: audit record could not be written",
			"agentName", agentName, "error", auditErr)
		return auditErr
	}

	if err := s.ocClient.PromoteComponent(ctx, ouID, projectName, agentName, req.SourceEnvironment, req.TargetEnvironment, envOverrides, fileOverrides, traitEnvConfigs, promoteCTConfigs); err != nil {
		promoteAttempt.Complete(ctx, err)
		s.logger.Error("Failed to promote agent", "agentName", agentName, "sourceEnvironment", req.SourceEnvironment, "targetEnvironment", req.TargetEnvironment, "error", err)
		return fmt.Errorf("failed to promote agent: %w", err)
	}
	promoteAttempt.Complete(ctx, nil)

	if identityNeutralized {
		// The binding may have completed after the read above and before the
		// placeholders were written, and its own completion hook found nothing
		// to replace then. Best-effort and cheap: a binding still not ready
		// resolves to nothing to inject.
		if reconcileErr := s.agentIdentityInjection.ReconcileForEnvironment(ctx, ouID, projectName, agentName, req.TargetEnvironment); reconcileErr != nil {
			s.logger.Warn("Failed to reconcile AgentID credentials after promoting with placeholders",
				"agentName", agentName, "environment", req.TargetEnvironment, "error", reconcileErr)
		}
	}

	if targetConfig != nil {
		var recordErr error
		if legacyArtifact != nil {
			recordErr = s.recordLegacyAgentEnvPromote(ctx, agent, targetConfig, targetEnv.UUID, legacyArtifact)
		} else {
			artifact := s.agentEnvArtifactFunc(agent, ouID, projectName, agentName, targetEnv.UUID)
			recordErr = s.recordAgentEnvDeploy(ctx, agent, targetConfig, targetEnv.UUID, artifact)
		}
		if err := recordErr; err != nil {
			s.logger.Error("Failed to persist agent config for target environment", "agentName", agentName, "environment", req.TargetEnvironment, "error", err)
			return fmt.Errorf("agent promoted to %q but failed to persist its config (retry to reconcile): %w", req.TargetEnvironment, err)
		}
	}

	s.logger.Info("Agent promoted successfully", "agentName", agentName, "sourceEnvironment", req.SourceEnvironment, "targetEnvironment", req.TargetEnvironment)
	return nil
}

// assertMCPBindingsSurvivePromotion rejects a promotion that would carry an MCP connection
// working in sourceEnv into targetEnv as a dead one — variables injected, but empty, because
// nothing in the target resolves them to a proxy URL. A connection already unresolved in the
// source is left alone: it is unbound everywhere, not broken by this promotion.
//
// A connection resolves through its per-environment binding row, and that row is written
// only by the agent-configuration write path and the proxy-side reconcile. An environment
// that became bindable without either running still has no row, so the connection reads as
// dead here while the proxy is in fact bound to the environment — the state users escaped
// by detaching and re-attaching the connection. This attempts the missing binding before
// judging the target, so that state promotes on the first try instead. A target the proxy
// genuinely does not serve is still refused: the reconcile writes nothing there, and the
// recheck below sees the same unresolved connection.
func (s *agentManagerService) assertMCPBindingsSurvivePromotion(
	ctx context.Context, agentName, ouID, projectName, sourceEnv, targetEnv string,
) error {
	targetUnresolved, err := s.agentConfigurationService.ListUnresolvedMCPBindings(ctx, agentName, ouID, projectName, targetEnv)
	if err != nil {
		return fmt.Errorf("failed to check MCP bindings in target environment %q: %w", targetEnv, err)
	}
	if len(targetUnresolved) == 0 {
		return nil
	}

	// Best-effort: a reconcile failure must not turn a promotion this check would have
	// allowed into an error, so it is logged and the recheck decides either way.
	if err := s.agentConfigurationService.ReconcileMCPBindingsForAgentEnvironment(ctx, agentName, ouID, projectName, targetEnv); err != nil {
		s.logger.Warn("Failed to reconcile MCP bindings before promotion; re-checking as-is",
			"agentName", agentName, "targetEnvironment", targetEnv, "error", err)
	}
	targetUnresolved, err = s.agentConfigurationService.ListUnresolvedMCPBindings(ctx, agentName, ouID, projectName, targetEnv)
	if err != nil {
		return fmt.Errorf("failed to re-check MCP bindings in target environment %q: %w", targetEnv, err)
	}
	if len(targetUnresolved) == 0 {
		s.logger.Info("Bound MCP connections in the promotion target before promoting",
			"agentName", agentName, "targetEnvironment", targetEnv)
		return nil
	}
	sourceUnresolved, err := s.agentConfigurationService.ListUnresolvedMCPBindings(ctx, agentName, ouID, projectName, sourceEnv)
	if err != nil {
		return fmt.Errorf("failed to check MCP bindings in source environment %q: %w", sourceEnv, err)
	}

	var brokenByPromotion []string
	for name := range targetUnresolved {
		if _, alsoUnresolvedInSource := sourceUnresolved[name]; !alsoUnresolvedInSource {
			brokenByPromotion = append(brokenByPromotion, name)
		}
	}
	if len(brokenByPromotion) == 0 {
		return nil
	}
	sort.Strings(brokenByPromotion)

	brokenList := strings.Join(brokenByPromotion, ", ")
	s.logPromotionBlocked(ouID, projectName, agentName, targetEnv,
		"MCP configurations are bound to an MCP server in the source environment but to none in the target — "+
			"promoting would deploy the agent with an empty MCP URL and API key, so it would start and then fail "+
			"on every tool call",
		"sourceEnvironment", sourceEnv, "connections", brokenList)
	message, reason := mcpPromotionBlockText(brokenByPromotion, targetEnv)
	return utils.NewInvalidInputError(message, reason)
}

// assertLLMConfigsPresentInTarget refuses a promotion that would carry an LLM provider
// configured in sourceEnv into a targetEnv that has no configuration for it.
//
// LLM only, deliberately. An MCP connection absent from the target can be intentional —
// `amctl agent mcp unset --env` removes it on purpose — and an MCP connection present but
// dead is caught separately by assertMCPBindingsSurvivePromotion. An LLM provider has no
// such opt-out: the agent calls it unconditionally, so a missing target configuration means
// the promoted agent starts and then fails on its first model call.
func (s *agentManagerService) assertLLMConfigsPresentInTarget(
	ctx context.Context, agentName, ouID, projectName, sourceEnv, targetEnv string,
) error {
	srcConfigs, err := s.agentConfigurationService.ListSystemManagedConfigs(ctx, agentName, ouID, projectName, sourceEnv)
	if err != nil {
		return fmt.Errorf("failed to list source env configurations for promotion: %w", err)
	}
	var srcLLM []string
	for _, c := range srcConfigs {
		if c.TypeID == models.AgentConfigTypeIDLLM {
			srcLLM = append(srcLLM, c.Name)
		}
	}
	if len(srcLLM) == 0 {
		return nil
	}

	tgtConfigs, err := s.agentConfigurationService.ListSystemManagedConfigs(ctx, agentName, ouID, projectName, targetEnv)
	if err != nil {
		return fmt.Errorf("failed to list target env configurations for promotion: %w", err)
	}
	inTarget := make(map[string]struct{}, len(tgtConfigs))
	for _, c := range tgtConfigs {
		if c.TypeID == models.AgentConfigTypeIDLLM {
			inTarget[c.Name] = struct{}{}
		}
	}
	var missing []string
	for _, name := range srcLLM {
		if _, ok := inTarget[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	sort.Strings(missing)
	list := strings.Join(missing, ", ")

	s.logPromotionBlocked(ouID, projectName, agentName, targetEnv,
		"LLM configurations present in the source environment have no configuration in the target — promoting "+
			"would deploy the agent without its LLM provider variables",
		"sourceEnvironment", sourceEnv, "configurations", list)
	// Kept brief: the console renders message and reason inline together; the full
	// explanation goes to the log above.
	return utils.NewInvalidInputError(
		fmt.Sprintf("Promotion blocked: LLM configuration %s has no provider in %q", list, targetEnv),
		fmt.Sprintf("configure it in %q, then promote", targetEnv),
	)
}

// missingTargetConfigText renders the caller-facing halves of a promotion blocked
// because the target environment has none of the system-managed configuration the
// source has. The generic wording describes it all as LLM configuration, which is
// what the agent's LLM provider needs but says nothing true about an agent whose
// only system-managed configuration is an MCP connection.
//
// The source's configurations are looked up here rather than alongside the key sets
// the check itself reads, so the extra query is paid only by a promotion already
// being refused. A lookup that fails leaves the generic wording in place: a block
// described imprecisely is still the right answer, and turning it into a 500 would
// hide it.
func (s *agentManagerService) missingTargetConfigText(
	ctx context.Context, agentName, ouID, projectName, sourceEnv, targetEnv string,
) (message, reason string) {
	genericMessage := fmt.Sprintf("Promotion blocked: no LLM/system configuration in %q", targetEnv)
	genericReason := fmt.Sprintf("configure system variables in %q, then promote", targetEnv)

	srcConfigs, err := s.agentConfigurationService.ListSystemManagedConfigs(ctx, agentName, ouID, projectName, sourceEnv)
	if err != nil {
		s.logger.Warn("Failed to list source env system-managed configurations for a blocked promotion",
			"agentName", agentName, "projectName", projectName, "ouID", ouID, "environment", sourceEnv, "error", err)
		return genericMessage, genericReason
	}

	var mcpNames []string
	for _, config := range srcConfigs {
		if config.TypeID == models.AgentConfigTypeIDMCP {
			mcpNames = append(mcpNames, config.Name)
		}
	}
	if len(mcpNames) == 0 {
		return genericMessage, genericReason
	}
	sort.Strings(mcpNames)
	hasNonMCPConfig := len(mcpNames) != len(srcConfigs)

	// An agent missing an LLM configuration too is described by the generic message
	// accurately, and keeping it byte-identical leaves anything already handling this
	// block working. The MCP connections still have to be named somewhere, or fixing
	// only what the message asks for earns the same refusal again.
	if hasNonMCPConfig {
		return genericMessage, fmt.Sprintf("configure system variables and connect %s, then promote", mcpConfigList(mcpNames))
	}

	areNotConnected, remedy := "is not connected", "connect it"
	if len(mcpNames) > 1 {
		areNotConnected, remedy = "are not connected", "connect them"
	}
	return fmt.Sprintf("Promotion blocked: %s %s in %q", mcpConfigList(mcpNames), areNotConnected, targetEnv),
		fmt.Sprintf("%s in %q, then promote", remedy, targetEnv)
}

// mcpConfigList names MCP configurations for a caller-facing sentence, agreeing with
// how many there are rather than hedging with "configuration(s)".
//
// A lone name is quoted because it reads as a name; a list is left bare, since
// briefConnectionList may end it with a "(+N more)" count that must not appear to be
// part of a name. names must not be empty.
//
// Every name is clamped here rather than at the call sites. Names are caller-supplied
// and accepted up to 255 characters, so one of them can bury the sentence it sits in;
// clamping where the names are rendered means a caller cannot forget to.
func mcpConfigList(names []string) string {
	if len(names) == 1 {
		return fmt.Sprintf("MCP configuration %q", briefUIDetail(names[0]))
	}
	return fmt.Sprintf("MCP configurations %s", briefConnectionList(clampedConfigNames(names)))
}

// clampedConfigNames bounds each name on its own, because briefConnectionList bounds
// how many names are shown but never shortens one.
func clampedConfigNames(names []string) []string {
	shortened := make([]string, 0, len(names))
	for _, name := range names {
		shortened = append(shortened, briefUIDetail(name))
	}
	return shortened
}

// mcpPromotionBlockText renders the caller-facing halves of a promotion blocked
// by unbound MCP configurations, agreeing with how many there are rather than
// hedging with "configuration(s)".
//
// The message reports only what was observed — the configuration resolves to no
// MCP server in the target — and not why. Whether the server has an endpoint
// there is never checked: an absent mapping row alone produces this state, so
// naming a missing endpoint would send the caller after the wrong problem.
//
// names must not be empty.
func mcpPromotionBlockText(names []string, targetEnv string) (message, reason string) {
	haveNo, remedy := "has no MCP server", "its MCP server"
	if len(names) > 1 {
		haveNo, remedy = "have no MCP server", "their MCP servers"
	}
	return fmt.Sprintf("Promotion blocked: %s %s in %q", mcpConfigList(names), haveNo, targetEnv),
		fmt.Sprintf("deploy %s to %q, then promote", remedy, targetEnv)
}

// maxBriefUIDetail caps how much of an unbounded upstream detail (a Thunder
// failure message) a caller-facing error echoes. These promotion errors are
// rendered inline in the console, which shows the message and reason together,
// so the full text goes to the log instead.
const maxBriefUIDetail = 40

var uiDetailSeparators = strings.NewReplacer("\u2028", " ", "\u2029", " ")

// briefUIDetail bounds an opaque upstream string for display. The value is
// sanitised first because it originates outside this service, matching how
// every other untrusted string is clamped (see audit.clean).
func briefUIDetail(detail string) string {
	return utils.TruncateForLog(utils.SanitizeForLog(uiDetailSeparators.Replace(detail)), maxBriefUIDetail)
}

// maxBriefConnectionList budgets the connection names a blocked promotion puts
// on screen. Names are dropped whole and the remainder counted — truncating the
// joined string mid-name would put a connection that does not exist in front of
// the user, and the full list goes to the log either way.
const maxBriefConnectionList = 40

func briefConnectionList(names []string) string {
	shown := 0
	width := 0
	for _, name := range names {
		width += utf8.RuneCountInString(name) + len(", ")
		if shown > 0 && width > maxBriefConnectionList {
			break
		}
		shown++
	}
	if shown == len(names) {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s (+%d more)", strings.Join(names[:shown], ", "), len(names)-shown)
}

// promotionIdentityPollInterval/promotionIdentityPollBudget bound
// pollForTargetIdentityReady. Variables (not consts) so tests can shrink them
// to keep the "still not ready after polling" path fast.
var (
	promotionIdentityPollInterval = 300 * time.Millisecond
	promotionIdentityPollBudget   = 3 * time.Second
)

// neutralIdentityEnvVars is the one rule for an environment that has no AgentID
// credential of its own to write: empty placeholders for every identity key
// when the pipeline's lowest environment holds a real credential, otherwise
// nil. The lowest environment's credential lives in the shared Workload CR and
// is inherited by every environment that does not override it, so anything that
// writes a non-lowest environment's env overrides without its own credential
// must write these instead. Only meaningful in CP_MANAGED, where promotion and
// the AgentID are decoupled. An empty lowestEnv means the pipeline could not be
// resolved and yields nil.
func (s *agentManagerService) neutralIdentityEnvVars(ctx context.Context, ouID, projectName, agentName, lowestEnv string) ([]client.EnvVar, error) {
	if lowestEnv == "" {
		return nil, nil
	}
	lowestEnvVars, err := s.agentIdentityInjection.EnvVarsForEnvironment(ctx, ouID, projectName, agentName, lowestEnv)
	if err != nil {
		return nil, err
	}
	if len(lowestEnvVars) == 0 {
		return nil, nil
	}
	return neutralAgentIdentityEnvVars(), nil
}

// identityEnvVarsOrPlaceholders returns the identity env vars to write into
// envName's ReleaseBinding overrides when the write REPLACES them: the
// environment's own vars when its identity is ready; empty placeholders when it
// is not, the deployment is CP_MANAGED, envName is not the lowest environment
// and the lowest environment holds a real credential (see
// neutralIdentityEnvVars); otherwise nothing, as before. LEGACY_DIRECT never
// gets placeholders (its paths keep their existing blocks). The second result
// reports whether placeholders were returned.
func (s *agentManagerService) identityEnvVarsOrPlaceholders(ctx context.Context, ouID, projectName, agentName, envName string) ([]client.EnvVar, bool, error) {
	ready, err := s.agentIdentityInjection.EnvVarsForEnvironment(ctx, ouID, projectName, agentName, envName)
	if err != nil || len(ready) > 0 || !s.identityManagedByControlPlane() {
		return ready, false, err
	}
	pipeline, err := s.ocClient.GetProjectDeploymentPipeline(ctx, ouID, projectName)
	if err != nil {
		return nil, false, fmt.Errorf("resolve the project pipeline to keep AgentID placeholders: %w", err)
	}
	lowestEnv := findLowestEnvironment(pipeline.PromotionPaths)
	if lowestEnv == envName {
		return nil, false, nil
	}
	placeholders, err := s.neutralIdentityEnvVars(ctx, ouID, projectName, agentName, lowestEnv)
	return placeholders, len(placeholders) > 0, err
}

// identityManagedByControlPlane reports whether AgentIDs are managed by the
// identity control plane (CP_MANAGED). Anything that cannot say so, including a
// deployment with AgentID provisioning disabled, is LEGACY_DIRECT.
func (s *agentManagerService) identityManagedByControlPlane() bool {
	provider, ok := s.agentThunderProvisioning.(IdentityManagementModeProvider)
	return ok && provider.IdentityManagementMode() == thundersvc.IdentityManagementCPManaged
}

// identityBindingStatusForLog describes the target's AgentID binding for a log
// line: its status, "missing" when there is no row, or "unknown" when it cannot
// be read. Never fails the caller.
func (s *agentManagerService) identityBindingStatusForLog(ctx context.Context, ouID, projectName, agentName, envName string) string {
	if s.agentThunderProvisioning == nil {
		return "unknown"
	}
	state, err := s.agentThunderProvisioning.GetBindingState(ctx, ouID, projectName, agentName, envName)
	switch {
	case err != nil:
		return "unknown"
	case state == nil:
		return "missing"
	case state.Status == models.AgentThunderStatusCompleted && !state.HasSecret:
		return "completed without secret"
	default:
		return string(state.Status)
	}
}

// pollForTargetIdentityReady gives a just-kicked-off AgentID provisioning
// attempt (ProvisionForEnvironmentIfMissing's Thunder call runs on a detached
// goroutine — see AgentThunderProvisioningService.ProvisionForAgent) a short,
// bounded chance to finish before PromoteAgent's hard block gives up. Without
// this, promoting to a target environment that didn't have a binding yet
// would ALWAYS fail once (the goroutine can't possibly have completed a real
// network round trip in the few microseconds since it was scheduled) before a
// manual retry succeeds — even though a healthy Thunder+OpenBao round trip
// normally finishes in well under a second. A genuinely stuck/slow attempt
// still falls through to the hard block after this budget, unchanged from
// before. Returns nil (unwrapped, not an error) if the budget elapses or ctx
// is done first, in either case leaving the caller to hard-block as usual.
func (s *agentManagerService) pollForTargetIdentityReady(ctx context.Context, ouID, projectName, agentName, envName string) []client.EnvVar {
	deadline := time.Now().Add(promotionIdentityPollBudget)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(promotionIdentityPollInterval):
		}
		vars, err := s.agentIdentityInjection.EnvVarsForEnvironment(ctx, ouID, projectName, agentName, envName)
		if err != nil {
			// A transient error here doesn't warrant retrying the poll loop —
			// the original (pre-poll) call already succeeded moments earlier,
			// so treat this the same as "still not ready" and let the hard
			// block's own error path (which re-reads state) take over.
			return nil
		}
		if len(vars) > 0 {
			return vars
		}
	}
	return nil
}

// buildPromotionIdentityBlockedError builds a state-specific error for
// PromoteAgent's hard block, distinguishing WHY the target environment's
// AgentID isn't ready — EnvVarsForEnvironment collapses several very
// different states into the same "nothing to inject" nil (see
// agentIdentityInjectionService.injectableBinding): no binding, still
// provisioning, permanently failed, and revoked all look identical from
// there. Only "still provisioning" is something a retry actually fixes; the
// other states need a state-specific message so the caller knows what to do
// instead of being told to simply wait and retry. Returns the underlying read
// failure — not a block — when the state cannot be determined at all.
func (s *agentManagerService) buildPromotionIdentityBlockedError(ctx context.Context, ouID, projectName, agentName, envName string) error {
	// blocked pairs the operator-facing diagnosis (logged in full) with the
	// short message/reason the caller sees, so every arm below states both
	// halves once instead of repeating the log call and the sentinel.
	blocked := func(diagnosis, message, reason string, logFields ...any) error {
		s.logPromotionBlocked(ouID, projectName, agentName, envName, diagnosis, logFields...)
		return utils.NewInvalidInputError(message, reason)
	}

	if s.agentThunderProvisioning == nil {
		// AgentID provisioning is disabled for this deployment, so nothing can
		// ever mint the target's own credential — unlike the "just triggered"
		// case below, this will never resolve on its own by retrying.
		return blocked(
			"the agent has no AgentID identity in the target environment and AgentID provisioning is disabled for this "+
				"deployment, so nothing can ever mint the target's own credential — promoting would let the promoted pod "+
				"inherit a different environment's real credentials",
			fmt.Sprintf("Promotion blocked: no agent identity for %q and identity provisioning is disabled", envName),
			fmt.Sprintf("enable AgentID provisioning and provision %q first", envName),
		)
	}

	// GetBindingState reserves (nil, nil) for "no binding row yet" and wraps
	// every other failure, so an error here is an operational fault. Blocking
	// as a retryable validation error would answer 400 for a server-side
	// failure and tell the caller to retry something a retry cannot fix.
	state, err := s.agentThunderProvisioning.GetBindingState(ctx, ouID, projectName, agentName, envName)
	if err != nil {
		s.logger.Error("Failed to read agent thunder binding state while blocking a promotion",
			"agentName", agentName, "projectName", projectName, "ouID", ouID, "environment", envName, "error", err)
		return fmt.Errorf("read AgentID binding state for environment %q: %w", envName, err)
	}

	switch {
	case state == nil:
		return blocked(
			"the agent has no AgentID binding in the target environment yet and provisioning was only just triggered — "+
				"promoting before it completes would let the promoted pod inherit a different environment's real credentials",
			fmt.Sprintf("Promotion blocked: the agent identity for %q is still being provisioned", envName),
			"provisioning was just triggered; retry in a moment",
		)
	case state.Status == models.AgentThunderStatusFailed:
		return blocked(
			"AgentID provisioning for the target environment has permanently failed, so retrying the promotion cannot fix "+
				"it — the environment has to be re-provisioned first",
			fmt.Sprintf("Promotion blocked: agent identity provisioning for %q failed", envName),
			fmt.Sprintf("re-provision the identity, then retry (%s)", briefUIDetail(state.LastError)),
			"lastError", state.LastError,
		)
	case state.Status == models.AgentThunderStatusCompleted && !state.HasSecret:
		return blocked(
			"the agent's AgentID credential for the target environment has been revoked, so retrying the promotion cannot "+
				"fix it — the credential has to be regenerated first",
			fmt.Sprintf("Promotion blocked: the agent identity credential for %q was revoked", envName),
			fmt.Sprintf("regenerate the credential for %q, then promote", envName),
		)
	default: // Pending / InProgress, or any other in-flight state
		return blocked(
			"the agent's AgentID identity for the target environment is still provisioning — promoting now would let the "+
				"promoted pod inherit a different environment's real credentials",
			fmt.Sprintf("Promotion blocked: the agent identity for %q is still being provisioned", envName),
			"retry once provisioning completes",
			"status", state.Status,
		)
	}
}

// logPromotionBlocked records why a promotion was refused. The caller only
// ever sees the short message/reason pair the block returns, so this log is
// the only place the whole diagnosis exists.
func (s *agentManagerService) logPromotionBlocked(ouID, projectName, agentName, envName, diagnosis string, extra ...any) {
	fields := []any{"agentName", agentName, "projectName", projectName, "ouID", ouID, "environment", envName}
	s.logger.Warn("Promotion blocked: "+diagnosis, append(fields, extra...)...)
}

// UpdateAgentDeploySettings updates per-environment deploy settings (CORS, API key security,
// auto instrumentation) on an existing release binding without redeploying or promoting the
// agent. Triggers a pod rollout so policy changes take effect immediately. Any field omitted
// from the request keeps its current DB value.
func (s *agentManagerService) UpdateAgentDeploySettings(ctx context.Context, ouID, projectName, agentName string, req *spec.UpdateAgentDeploySettingsRequest) error {
	s.logger.Info("Updating agent deploy settings", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", req.EnvironmentName)

	if req.EnvironmentName == "" {
		return fmt.Errorf("%w: environmentName is required", utils.ErrInvalidInput)
	}

	// Validate org/agent/env exist.
	org, err := s.ocClient.GetOrganization(ctx, ouID)
	if err != nil {
		return translateOrgError(err)
	}
	agent, err := s.ocClient.GetComponent(ctx, org.Name, projectName, agentName)
	if err != nil {
		return translateAgentError(err)
	}
	if !deploySettingsApplyTo(agent) {
		return fmt.Errorf("%w: deploy settings only apply to API-type agents (got %q)", utils.ErrInvalidInput, agent.Type.Type)
	}
	// Both validates the environment and authorizes the caller against its tier
	// — one lookup, because requireEnvTier resolves the same environment and
	// translates the same not-found error. The route's agent:update is the
	// capability; this is the environment axis, and holding one does not imply
	// the other.
	targetEnv, err := s.requireEnvTier(ctx, ouID, req.EnvironmentName)
	if err != nil {
		return err
	}
	pubKey, publishes, err := s.agentExposureKeyFor(ctx, agent, ouID, projectName, agentName, req.EnvironmentName, targetEnv.UUID)
	if err != nil {
		return err
	}
	// A direct external environment has nothing that applies deploy settings.
	external := isExternalProvisioned(agent)
	if external && !publishes {
		return fmt.Errorf("%w: deploy settings apply only to environments that route this agent through the gateway",
			utils.ErrInvalidInput)
	}
	if publishes && !external {
		rollout, err := s.ocClient.GetReleaseBindingRollout(ctx, ouID, agentName, req.EnvironmentName)
		if err != nil {
			return fmt.Errorf("failed to read the environment's release binding: %w", err)
		}
		// An undeployed environment only keeps the settings: re-activating it exposes the agent with them.
		publishes = rollout.Deployed
	}

	// Resolve final settings: precedence is request → existing DB
	var existingConfig *models.AgentConfig
	switch cfg, getErr := s.agentConfigRepo.Get(ctx, ouID, projectName, agentName, req.EnvironmentName); {
	case errors.Is(getErr, repositories.ErrAgentConfigNotFound):
		// No existing config for this env — request values / defaults apply.
	case getErr != nil:
		return fmt.Errorf("failed to read agent config for environment %q: %w", req.EnvironmentName, getErr)
	default:
		existingConfig = cfg
	}
	tracingCfg := resolveTracingConfig(existingConfig, req.EnableAutoInstrumentation, false)
	apiCfg := resolveAPIConfig(existingConfig, req.EnableApiKeySecurity, req.CorsConfig, req.EnableOAuthSecurity, req.OauthConfig, false)
	isA2AAgent := a2aCapable(agent)
	if isA2AAgent {
		apiCfg = withA2AVersionHeader(apiCfg)
	}
	cardCORSOverride := resolveCardCORSOverride(existingConfig, req.AgentCardCorsConfig)
	if err := validateCardCORS(isA2AAgent, req.AgentCardCorsConfig, cardCORSOverride); err != nil {
		return err
	}
	resilienceTimeoutSeconds, err := resolveResilienceTimeoutSeconds(existingConfig, req.ResilienceTimeoutSeconds, false)
	if err != nil {
		return err
	}
	if err := validateAuthExclusivity(apiCfg); err != nil {
		return err
	}
	if err := validateOAuthSecurityConfig(apiCfg); err != nil {
		return err
	}
	if err := s.validateOAuthIssuersInEnvironment(targetEnv.UUID, apiCfg); err != nil {
		return err
	}
	policies := buildPolicies(apiCfg)

	var existingInstrumentationVersion *string
	if existingConfig != nil {
		existingInstrumentationVersion = existingConfig.InstrumentationVersion
	}
	// The environment's artifact, when its bound release is legacy: its api-configuration trait takes the settings.
	var legacyArtifact *models.Artifact
	if shape, _ := agentGatewayShapeOf(agent); shape == restAgentShape {
		traits, _, err := s.ocClient.GetReleaseBindingTraits(ctx, ouID, agentName, req.EnvironmentName)
		if err != nil {
			return fmt.Errorf("failed to read the environment's release traits: %w", err)
		}
		if slices.Contains(traits, client.TraitAPIManagement) {
			legacyArtifact, err = legacyAgentEnvAPIArtifact(s.db, s.artifactRepo, ouID, projectName, agentName, targetEnv.UUID)
			if err != nil {
				return fmt.Errorf("failed to ensure agent env API artifact: %w", err)
			}
		}
	}
	resolvedInstrumentationVersion := existingInstrumentationVersion
	// An external agent has no release binding: its settings reach the gateway through the republish below.
	if !external {
		resolvedInstrumentationVersion, err = s.applyReleaseBindingSettings(ctx, ouID, agentName, req, agent, targetEnv,
			policies, legacyArtifact, resilienceTimeoutSeconds, tracingCfg.EnableAutoInstrumentation, existingInstrumentationVersion)
		if err != nil {
			return err
		}
	}

	var settingsResilienceTimeoutSeconds *int32
	if resilienceTimeoutSeconds > 0 {
		settingsResilienceTimeoutSeconds = &resilienceTimeoutSeconds
	}
	// Persist resolved config so subsequent deploy/promote calls see the current values.
	agentConfig := agentConfigFromAPIConfig(ouID, projectName, agentName, req.EnvironmentName, apiCfg)
	agentConfig.EnableAutoInstrumentation = tracingCfg.EnableAutoInstrumentation
	agentConfig.InstrumentationVersion = resolvedInstrumentationVersion
	agentConfig.ResilienceTimeoutSeconds = settingsResilienceTimeoutSeconds
	agentConfig.SetCardCORSOverride(cardCORSOverride)
	if !publishes || legacyArtifact != nil {
		if err := s.agentConfigRepo.Upsert(ctx, agentConfig); err != nil {
			return fmt.Errorf("failed to persist agent deploy settings: %w", err)
		}
		return nil
	}
	artifact := s.agentEnvArtifactFunc(agent, ouID, projectName, agentName, targetEnv.UUID)
	if err := s.saveDeploySettings(ctx, agent, pubKey, artifact, agentConfig); err != nil {
		s.logger.Error("Failed to persist agent deploy settings", "agentName", agentName, "environment", req.EnvironmentName, "error", err)
		return fmt.Errorf("failed to persist agent deploy settings: %w", err)
	}

	s.logger.Info("Agent deploy settings updated successfully", "agentName", agentName, "environment", req.EnvironmentName)
	return nil
}

// deploySettingsApplyTo is true for API agents and for external agents, whose proxied environments take inbound auth and CORS at the gateway.
func deploySettingsApplyTo(agent *models.AgentResponse) bool {
	return isExternalProvisioned(agent) || agent.Type.Type == string(utils.AgentTypeAPI)
}

// applyReleaseBindingSettings writes the settings to the release binding in one pod-rolling update and returns the instrumentation version to persist.
// legacyArtifact, nil for a gateway-pushed release, is the artifact a legacy release's api-configuration trait serves.
func (s *agentManagerService) applyReleaseBindingSettings(
	ctx context.Context, ouID, agentName string, req *spec.UpdateAgentDeploySettingsRequest,
	agent *models.AgentResponse, targetEnv *models.EnvironmentResponse, policies []map[string]interface{},
	legacyArtifact *models.Artifact, resilienceTimeoutSeconds int32, enableAutoInstrumentation bool, existingInstrumentationVersion *string,
) (*string, error) {
	isPythonBuildpack := agent.Build != nil && agent.Build.Buildpack != nil && agent.Build.Buildpack.Language == string(utils.LanguagePython)
	isBallerinaBuildpack := agent.Build != nil && agent.Build.Buildpack != nil && agent.Build.Buildpack.Language == string(utils.LanguageBallerina)
	// Resolve the instrumentation version: request override (validated) -> the
	// env's currently-pinned version. Its image is written as a per-env override on the OTEL trait.
	languageVersion := ""
	if agent.Build != nil && agent.Build.Buildpack != nil {
		languageVersion = agent.Build.Buildpack.LanguageVersion
	}
	resolvedInstrumentationVersion, instrumentationImage, err := s.resolveInstrumentationImageOverride(
		isPythonBuildpack, languageVersion, req.InstrumentationVersion.Get(), existingInstrumentationVersion,
	)
	if err != nil {
		return nil, err
	}
	legacyArtifactID := ""
	if legacyArtifact != nil {
		legacyArtifactID = legacyArtifact.UUID.String()
	}
	traitEnvConfigs := buildTraitEnvConfigs(agentName, policies, legacyArtifactID, resilienceTimeoutSeconds,
		isPythonBuildpack, isBallerinaBuildpack, enableAutoInstrumentation, instrumentationImage, legacyArtifact != nil)

	// Apply to the release binding (atomic: trait configs + component-type configs + restartedAt in a single update).
	settingsCTConfigs := buildComponentTypeEnvConfigs(targetEnv)
	if err := s.ocClient.UpdateReleaseBindingTraitConfigs(ctx, ouID, agentName, req.EnvironmentName, traitEnvConfigs, settingsCTConfigs); err != nil {
		s.logger.Error("Failed to update release binding deploy settings", "agentName", agentName, "environment", req.EnvironmentName, "error", err)
		return nil, fmt.Errorf("failed to update deploy settings: %w", err)
	}
	return resolvedInstrumentationVersion, nil
}

// UpdateAgentConfigurations replaces the per-environment env vars and file mounts on the
// agent's release binding. System-managed env vars (LLM_PROVIDER_*, MCP, OTEL, agent API key)
// are filtered out of req.Env server-side and re-injected from the agent's DB-tracked config,
// so the caller never has to know about them (mirrors the deploy/promote flow).
// Triggers a pod rollout via the same Get→mutate→Update cycle that writes the overrides.
func (s *agentManagerService) UpdateAgentConfigurations(ctx context.Context, ouID, projectName, agentName string, req *spec.UpdateAgentConfigurationsRequest) error {
	s.logger.Info("Updating agent configurations", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", req.EnvironmentName)

	if req.EnvironmentName == "" {
		return fmt.Errorf("%w: environmentName is required", utils.ErrInvalidInput)
	}
	if err := utils.ValidateFileMounts(req.Files); err != nil {
		return fmt.Errorf("%w: %s", utils.ErrInvalidInput, err.Error())
	}

	// Validate org/agent/env exist.
	org, err := s.ocClient.GetOrganization(ctx, ouID)
	if err != nil {
		return translateOrgError(err)
	}
	if _, err := s.ocClient.GetComponent(ctx, org.Name, projectName, agentName); err != nil {
		return translateAgentError(err)
	}
	// Validating the environment and authorizing the caller against its tier are
	// the same lookup. This path replaces the environment's entire env var and
	// file mount set on a running deployment, so it needs the tier check for the
	// same reason deploy does.
	if _, err := s.requireEnvTier(ctx, ouID, req.EnvironmentName); err != nil {
		return err
	}

	// Only a request that carries env rewrites the overrides; a files-only request
	// leaves them alone, has nothing to protect and must not depend on the
	// system-managed, identity or pipeline lookups.
	var systemManagedEnvVars []client.EnvVar
	var systemManagedKeys map[string]bool
	var identityEnvVars []client.EnvVar
	identityNeutralized := false
	if req.Env != nil {
		// Fetch system-managed env vars + their keys for the target env. We must filter the user's
		// env list to drop these before processEnvVars (which would otherwise mangle their secret
		// key refs), then re-append the canonical system values.
		var sysEnvErr error
		systemManagedEnvVars, systemManagedKeys, sysEnvErr = s.getSystemManagedEnvVars(ctx, ouID, projectName, req.EnvironmentName, agentName)
		// Aborts like the deploy path: the override rewrite below replaces the environment's entire
		// env var set, and the agent API key is carried only through these vars.
		if sysEnvErr != nil {
			s.logger.Error("Failed to fetch system-managed env vars, aborting configurations update to prevent data loss", "agentName", agentName, "error", sysEnvErr)
			return fmt.Errorf("failed to fetch system-managed env vars for agent %s: %w", agentName, sysEnvErr)
		}

		// AgentID credentials must survive the override rewrite below, which replaces
		// the environment's entire env var set. An error here aborts too: rewriting
		// overrides without re-appending the identity vars would silently strip the
		// agent's credentials.
		//
		// An environment whose identity is not ready yet (CP_MANAGED) keeps its empty
		// placeholders, or the replace would hand it the lowest environment's
		// credential through the shared Workload.
		var idErr error
		identityEnvVars, identityNeutralized, idErr = s.identityEnvVarsOrPlaceholders(ctx, ouID, projectName, agentName, req.EnvironmentName)
		if idErr != nil {
			s.logger.Error("Failed to build agent identity env vars, aborting configurations update to prevent credential loss",
				"agentName", agentName, "environment", req.EnvironmentName, "error", idErr)
			return fmt.Errorf("failed to build agent identity env vars: %w", idErr)
		}
	}
	// The agent API key is reserved only when getSystemManagedEnvVars found the system's own,
	// so agents that never receive one keep AMP_AGENT_API_KEY as an ordinary variable.
	systemManagedKeys = mergeAgentIdentityEnvVarKeys(systemManagedKeys)

	// Build env overrides (nil-vs-empty has meaning at the client layer: nil = leave existing,
	// empty slice = clear).
	var envOverrides []client.EnvVar
	if req.Env != nil {
		userEnv := req.Env
		if len(systemManagedKeys) > 0 {
			userEnv = make([]spec.EnvironmentVariable, 0, len(req.Env))
			for _, env := range req.Env {
				if !systemManagedKeys[env.Key] {
					userEnv = append(userEnv, env)
				} else {
					s.logger.Debug("Filtering system-managed env var from configurations request", "key", env.Key)
				}
			}
		}
		processed, err := s.processEnvVars(ctx, ouID, projectName, req.EnvironmentName, agentName, userEnv, req.Files)
		if err != nil {
			s.logger.Error("Failed to process env vars", "agentName", agentName, "environment", req.EnvironmentName, "error", err)
			return fmt.Errorf("failed to process env vars: %w", err)
		}
		envOverrides = append(processed, systemManagedEnvVars...)
		envOverrides = append(envOverrides, identityEnvVars...)
		if envOverrides == nil {
			// Caller sent an empty list and there are no system-managed vars to inject —
			// preserve the "clear all" intent rather than collapsing to nil.
			envOverrides = []client.EnvVar{}
		}
	}

	// Build file overrides.
	var fileOverrides []client.FileVar
	if req.Files != nil {
		processed, err := s.processFileVars(ctx, ouID, projectName, req.EnvironmentName, agentName, req.Files)
		if err != nil {
			s.logger.Error("Failed to process file mounts", "agentName", agentName, "environment", req.EnvironmentName, "error", err)
			return fmt.Errorf("failed to process file mounts: %w", err)
		}
		fileOverrides = processed
		if fileOverrides == nil {
			fileOverrides = []client.FileVar{}
		}
	}

	if envOverrides == nil && fileOverrides == nil {
		// Nothing requested — surface as a clear error rather than silently no-op'ing.
		return fmt.Errorf("%w: request must include env or files", utils.ErrInvalidInput)
	}

	if err := s.ocClient.ReplaceReleaseBindingWorkloadOverrides(ctx, ouID, agentName, req.EnvironmentName, envOverrides, fileOverrides); err != nil {
		s.logger.Error("Failed to replace release binding workload overrides", "agentName", agentName, "environment", req.EnvironmentName, "error", err)
		return fmt.Errorf("failed to update agent configurations: %w", err)
	}

	if identityNeutralized && envOverrides != nil {
		s.logger.Warn("Kept empty AgentID placeholders while updating configurations; the environment's own AgentID is not ready",
			"ouID", ouID, "projectName", projectName, "agentName", agentName, "environment", req.EnvironmentName)
	}

	s.logger.Info("Agent configurations updated successfully", "agentName", agentName, "environment", req.EnvironmentName)
	return nil
}

// isValidPromotionPath checks if the given source → target promotion is allowed by the pipeline
func isValidPromotionPath(promotionPaths []models.PromotionPath, source, target string) bool {
	for _, path := range promotionPaths {
		if path.SourceEnvironmentRef == source {
			for _, t := range path.TargetEnvironmentRefs {
				if t.Name == target {
					return true
				}
			}
		}
	}
	return false
}

// getSystemManagedEnvVars fetches existing env vars from the Component CR / ReleaseBinding and
// identifies system-managed env vars (e.g., LLM provider config URL and API key).
//
// System-managed secret env vars are identified by looking up the secretRef in the DB: if it is
// recorded in agent_env_config_variables_mapping for this agent's LLM configurations, it is
// system-managed. This is provider-agnostic — it does not rely on secret reference name
// patterns. The agent API key env var (agentAPIKeyEnvVar) is recognized by its key instead,
// since its SecretReference is not recorded there.
//
// These must be handled separately from processEnvVars because processEnvVars would use the
// env var name (e.g., "CUSTOM_API_KEY") as the SecretKeyRef.Key, but the actual key in the
// K8s Secret is different (e.g., "api-key").
//
// Returns:
//   - []client.EnvVar: system-managed env vars with correct SecretKeyRef or live plain value
//   - map[string]bool: set of system-managed env var keys (for filtering from deploy request)
func (s *agentManagerService) getSystemManagedEnvVars(
	ctx context.Context,
	ouID, projectName, environmentName, componentName string,
) ([]client.EnvVar, map[string]bool, error) {
	existingConfigs, err := s.ocClient.GetComponentConfigurations(ctx, ouID, projectName, componentName, environmentName)
	if err != nil {
		return nil, nil, err
	}
	if len(existingConfigs) == 0 {
		s.logger.Debug("No existing env vars found in component configurations", "agentName", componentName)
		return nil, nil, nil
	}

	// Fetch the set of SecretReference names that belong to LLM configurations for this agent
	// and environment from the DB. These are the source of truth — provider-agnostic.
	llmSecretRefs, err := s.agentConfigurationService.ListAgentLLMConfigSecretReferences(ctx, componentName, ouID, environmentName)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to fetch LLM config secret references: %w", err)
	}

	s.logger.Debug("Identifying system-managed env vars",
		"agentName", componentName, "existingCount", len(existingConfigs),
		"llmSecretRefCount", len(llmSecretRefs))

	var result []client.EnvVar
	keySet := make(map[string]bool)

	for _, existing := range existingConfigs {
		if !existing.IsSensitive || existing.SecretRef == "" {
			continue
		}
		// The agent API key is system-owned whatever its SecretReference is named, but only the
		// system's own: a user's AMP_AGENT_API_KEY in the agent's secret has another secret key.
		_, isLLMRef := llmSecretRefs[existing.SecretRef]
		if !isLLMRef && !isSystemAgentAPIKeyEnvVar(existing.Key, existing.SecretKey) {
			continue
		}
		secretKey := existing.SecretKey
		if secretKey == "" {
			secretKey = existing.Key
			s.logger.Warn("System-managed secret env var missing SecretKey, falling back to env var name",
				"key", existing.Key, "secretRef", existing.SecretRef)
		}
		result = append(result, client.EnvVar{
			Key: existing.Key,
			ValueFrom: &client.EnvVarValueFrom{
				SecretKeyRef: &client.SecretKeyRef{
					Name: existing.SecretRef,
					Key:  secretKey,
				},
			},
		})
		keySet[existing.Key] = true
		s.logger.Info("Identified system-managed secret env var",
			"key", existing.Key, "secretRef", existing.SecretRef, "secretKey", secretKey)
	}

	// The scan above only catches secret-backed vars; add any plain system-managed vars
	// (e.g. the LLM provider URL) it missed, using their current live value.
	systemKeys, err := s.agentConfigurationService.ListSystemManagedEnvVarKeys(ctx, componentName, ouID, projectName, environmentName)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list system-managed env var keys: %w", err)
	}
	for _, existing := range existingConfigs {
		// Never flatten a secret-backed var to a plain value — its live Value is always empty.
		if keySet[existing.Key] || !systemKeys[existing.Key] || existing.IsSensitive || existing.SecretRef != "" {
			continue
		}
		result = append(result, client.EnvVar{Key: existing.Key, Value: existing.Value})
		keySet[existing.Key] = true
		s.logger.Info("Identified system-managed plain env var", "key", existing.Key)
	}

	return result, keySet, nil
}

// cloneEnvSecretForPromotion gives the target environment its own copy of the
// source environment's agent secret. Workload overrides cloned from the source
// environment reference the source secret by name; without a copy, both
// environments would share one secret and a later secret edit in either
// environment could break the other's rendering. Env var and file mount
// references to the source secret are re-pointed at the target copy.
// No-op when the cloned overrides don't reference the source env secret.
func (s *agentManagerService) cloneEnvSecretForPromotion(
	ctx context.Context,
	ouID, projectName, agentName, sourceEnv, targetEnv string,
	envVars []client.EnvVar,
	fileVars []client.FileVar,
) ([]client.EnvVar, []client.FileVar, error) {
	srcLocation := secretmanagersvc.SecretLocation{
		OrgName:         ouID,
		ProjectName:     projectName,
		EnvironmentName: sourceEnv,
		EntityName:      agentName,
	}
	srcSecretName := srcLocation.SecretRefName()

	refersToSrc := func(vf *client.EnvVarValueFrom) bool {
		return vf != nil && vf.SecretKeyRef != nil && vf.SecretKeyRef.Name == srcSecretName
	}
	referenced := false
	for _, ev := range envVars {
		if refersToSrc(ev.ValueFrom) {
			referenced = true
			break
		}
	}
	if !referenced {
		for _, fv := range fileVars {
			if refersToSrc(fv.ValueFrom) {
				referenced = true
				break
			}
		}
	}
	if !referenced {
		return envVars, fileVars, nil
	}

	if s.secretMgmtClient == nil {
		return nil, nil, fmt.Errorf("secret management is not initialized; cannot clone secret for promotion")
	}

	srcSecret, err := s.ocClient.GetSecret(ctx, ouID, srcSecretName)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read source environment secret %q: %w", srcSecretName, err)
	}
	data := make(map[string]string, len(srcSecret.Data))
	for k, v := range srcSecret.Data {
		data[k] = string(v)
	}

	tgtLocation := srcLocation
	tgtLocation.EnvironmentName = targetEnv
	tgtSecretName, err := s.secretMgmtClient.CreateSecret(ctx, tgtLocation, data)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create target environment secret: %w", err)
	}

	for i := range envVars {
		if refersToSrc(envVars[i].ValueFrom) {
			envVars[i].ValueFrom.SecretKeyRef.Name = tgtSecretName
		}
	}
	for i := range fileVars {
		if refersToSrc(fileVars[i].ValueFrom) {
			fileVars[i].ValueFrom.SecretKeyRef.Name = tgtSecretName
		}
	}

	s.logger.Info("Cloned environment secret for promotion",
		"agentName", agentName, "sourceSecret", srcSecretName, "targetSecret", tgtSecretName,
		"sourceEnv", sourceEnv, "targetEnv", targetEnv)
	return envVars, fileVars, nil
}

// processEnvVars handles environment variables, separating secrets from plain values.
// This function handles configuration updates including:
//   - Adding new secret keys to KV and SecretReference
//   - Updating existing secret values in KV
//   - Preserving existing secrets when secretRef is provided without a new value
//   - Removing keys that are no longer in the request from KV and SecretReference
//
// For sensitive env vars (isSensitive=true):
//   - If secretRef is provided and value is empty: preserves existing secret (no KV update)
//   - If value is provided: stores/updates the secret value in the secret store
//   - Returns env var with secretKeyRef (Name=K8s Secret name, Key=property)
//
// For plain env vars:
//   - Returns env var with the value directly
//
// fileMounts are also processed for secrets: sensitive file mount values are stored in the
// same KV path alongside env var secrets.
func (s *agentManagerService) processEnvVars(
	ctx context.Context,
	ouID, projectName, environmentName, componentName string,
	envVars []spec.EnvironmentVariable,
	fileMounts []spec.FileMount,
) ([]client.EnvVar, error) {
	secretData := make(map[string]string)
	var preservedSecretKeys []string

	// Build secret location for the secret store
	location := secretmanagersvc.SecretLocation{
		OrgName:         ouID,
		ProjectName:     projectName,
		EnvironmentName: environmentName,
		EntityName:      componentName,
	}

	// Track per-env-var secretRef overrides for system-managed secrets (e.g., LLM config keys).
	// Keys not in this map use the agent's own secretRefName and the env var name as the
	// secret property. A system-managed secret keeps the property it was issued under (an
	// MCP/LLM proxy secret stores its value under "api-key", not under the variable's name),
	// so the override carries both.
	secretRefOverrides := make(map[string]client.SecretKeyRef)

	// Fetch existing secret keys upfront so we can correctly classify sensitive env vars
	// that come back with secretRef + empty value as either "ours" (key exists in our
	// agent's secret) or "system-managed" (key lives in another secret like an LLM config).
	var existingInfo *secretmanagersvc.SecretInfo
	existingKeys := make(map[string]struct{})
	if s.secretMgmtClient != nil {
		kvPath, kvErr := location.KVPath()
		if kvErr != nil {
			return nil, fmt.Errorf("failed to construct KV path for secrets lookup: %w", kvErr)
		}
		info, getErr := s.secretMgmtClient.GetSecret(ctx, kvPath)
		if getErr != nil && !errors.Is(getErr, secretmanagersvc.ErrSecretNotFound) {
			return nil, fmt.Errorf("failed to read existing secret metadata: %w", getErr)
		}
		existingInfo = info
		if existingInfo != nil {
			for _, k := range existingInfo.Keys {
				existingKeys[k] = struct{}{}
			}
		}
	}

	// A client-supplied secretRef for a key not in existingKeys is claimed to be
	// "system-managed" (e.g. an LLM config secret). That claim must be checked against
	// this exact agent/environment's own current configuration — never trusted as-is —
	// or any caller holding only read+update on their own agent could wire another
	// agent's secretRef (recovered from that agent's own config-read response) into a
	// key here and exfiltrate its value into a workload they control. See CVE-worthy
	// finding: agent config update accepts unowned secretRef with no ownership check.
	//
	// Fetched lazily: only sensitive env vars/file mounts with an empty value and a
	// secretRef not already in existingKeys need this lookup at all.
	var systemManagedSecretRefByKey map[string]client.SecretKeyRef
	getSystemManagedSecretRefByKey := func() (map[string]client.SecretKeyRef, error) {
		if systemManagedSecretRefByKey != nil {
			return systemManagedSecretRefByKey, nil
		}
		existingConfigs, cfgErr := s.ocClient.GetComponentConfigurations(ctx, ouID, projectName, componentName, environmentName)
		if cfgErr != nil {
			return nil, fmt.Errorf("failed to fetch existing configurations for secretRef validation: %w", cfgErr)
		}
		systemManagedSecretRefByKey = make(map[string]client.SecretKeyRef)
		for _, ec := range existingConfigs {
			if ec.IsSensitive && ec.SecretRef != "" {
				secretKey := ec.SecretKey
				if secretKey == "" {
					secretKey = ec.Key
				}
				systemManagedSecretRefByKey[ec.Key] = client.SecretKeyRef{Name: ec.SecretRef, Key: secretKey}
			}
		}
		return systemManagedSecretRefByKey, nil
	}

	// First pass: collect secret data from env vars
	for _, env := range envVars {
		if env.GetIsSensitive() {
			if env.HasSecretRef() && env.GetValue() == "" {
				if _, ours := existingKeys[env.Key]; ours {
					preservedSecretKeys = append(preservedSecretKeys, env.Key)
					s.logger.Debug("Preserving existing secret", "key", env.Key)
				} else {
					refsByKey, refErr := getSystemManagedSecretRefByKey()
					if refErr != nil {
						return nil, refErr
					}
					realRef, known := refsByKey[env.Key]
					if !known {
						return nil, fmt.Errorf("%w: no existing secret reference for key %q; provide a value to set it", utils.ErrInvalidInput, env.Key)
					}
					if env.GetSecretRef() != realRef.Name {
						return nil, fmt.Errorf("%w: secretRef for key %q does not match this agent's own secret reference", utils.ErrInvalidInput, env.Key)
					}
					s.logger.Info("Preserving existing system-managed secret-ref",
						"key", env.Key, "secretRef", realRef.Name, "secretKey", realRef.Key,
						"ouID", ouID, "projectName", projectName, "environmentName", environmentName, "componentName", componentName)
					secretRefOverrides[env.Key] = realRef
				}
			} else if env.GetValue() != "" {
				secretData[env.Key] = env.GetValue()
			} else {
				return nil, fmt.Errorf("sensitive environment variable %q requires either a value or secretRef", env.Key)
			}
		}
	}

	// Also collect secret data from file mounts (same KV path)
	for _, f := range fileMounts {
		if f.GetIsSensitive() {
			if f.HasSecretRef() && f.GetValue() == "" {
				if _, ours := existingKeys[f.Key]; ours {
					preservedSecretKeys = append(preservedSecretKeys, f.Key)
					s.logger.Debug("Preserving existing file mount secret", "key", f.Key)
				} else {
					refsByKey, refErr := getSystemManagedSecretRefByKey()
					if refErr != nil {
						return nil, refErr
					}
					realRef, known := refsByKey[f.Key]
					if !known || f.GetSecretRef() != realRef.Name {
						return nil, fmt.Errorf("%w: secretRef for file mount %q does not match this agent's own secret reference", utils.ErrInvalidInput, f.Key)
					}
				}
			} else if f.GetValue() != "" {
				secretData[f.Key] = f.GetValue()
			} else {
				return nil, fmt.Errorf("sensitive file mount %q requires either a value or secretRef", f.Key)
			}
		}
	}

	// Sync secrets to KV store and get the secretRefName
	secretRefName, err := s.syncSecrets(ctx, location, secretData, preservedSecretKeys, existingInfo)
	if err != nil {
		return nil, err
	}

	// New keys are synced when OpenChoreo renders the new ExternalSecret spec.
	// Existing keys can retain the same remote reference across the rollout.
	if existingInfo != nil && len(secretData) > 0 {
		var editedKeys []string
		for _, key := range existingInfo.Keys {
			if _, edited := secretData[key]; edited {
				editedKeys = append(editedKeys, key)
			}
		}
		if len(editedKeys) > 0 {
			if err := s.ocClient.SyncEditedWorkloadSecrets(ctx, ouID, componentName, environmentName, editedKeys); err != nil {
				return nil, fmt.Errorf("%w: %w", utils.ErrWorkloadSecretSyncUnconfirmed, err)
			}
		}
	}

	// Second pass: build result for env vars only (file mounts are handled by processFileVars)
	var result []client.EnvVar
	for _, env := range envVars {
		if env.GetIsSensitive() {
			ref := client.SecretKeyRef{Name: secretRefName, Key: env.Key}
			if override, ok := secretRefOverrides[env.Key]; ok {
				ref = override
			}
			result = append(result, client.EnvVar{
				Key: env.Key,
				ValueFrom: &client.EnvVarValueFrom{
					SecretKeyRef: &ref,
				},
			})
		} else {
			result = append(result, client.EnvVar{
				Key:   env.Key,
				Value: env.GetValue(),
			})
		}
	}

	return result, nil
}

// processFileVars converts spec.FileMount entries to client.FileVar entries.
// Sensitive file mounts use secretKeyRef pointing to the K8s Secret (secrets are
// already stored in KV by processEnvVars which handles both env and file secrets).
func (s *agentManagerService) processFileVars(
	ctx context.Context,
	ouID, projectName, environmentName, componentName string,
	fileMounts []spec.FileMount,
) ([]client.FileVar, error) {
	if len(fileMounts) == 0 {
		return make([]client.FileVar, 0), nil
	}

	// Build secret location to derive the secretRefName
	location := secretmanagersvc.SecretLocation{
		OrgName:         ouID,
		ProjectName:     projectName,
		EnvironmentName: environmentName,
		EntityName:      componentName,
	}
	secretRefName := location.SecretRefName()

	var result []client.FileVar
	for _, f := range fileMounts {
		if f.GetIsSensitive() {
			result = append(result, client.FileVar{
				Key:       f.Key,
				MountPath: f.MountPath,
				ValueFrom: &client.EnvVarValueFrom{
					SecretKeyRef: &client.SecretKeyRef{
						Name: secretRefName,
						Key:  f.Key,
					},
				},
			})
		} else {
			result = append(result, client.FileVar{
				Key:       f.Key,
				MountPath: f.MountPath,
				Value:     f.GetValue(),
			})
		}
	}

	return result, nil
}

// syncSecrets synchronizes secrets between the request and the secret store / SecretReference.
// It handles:
//   - Creating new secrets when none exist
//   - Updating secrets with new data (adds/updates keys)
//   - Preserving existing secrets (keys in preservedSecretKeys are kept without KV update)
//   - Removing keys that are no longer present
//   - Deleting SecretReference if all secrets are removed
//
// Parameters:
//   - newSecretData: map of secret keys to values that need to be written to KV
//   - preservedSecretKeys: keys of existing secrets to preserve (no KV update, but included in SecretReference)
//   - existingInfo: secret metadata pre-fetched by the caller (nil if no secret exists at the location)
//
// Returns the secretRefName on success, empty string if no secrets to sync.
func (s *agentManagerService) syncSecrets(
	ctx context.Context,
	location secretmanagersvc.SecretLocation,
	newSecretData map[string]string,
	preservedSecretKeys []string,
	existingInfo *secretmanagersvc.SecretInfo,
) (string, error) {
	secretRefName := location.SecretRefName()
	totalSecretCount := len(newSecretData) + len(preservedSecretKeys)

	// Case 1: No secrets in current request (neither new nor preserved) - cleanup any existing secrets
	if totalSecretCount == 0 {
		// Delete secret from KV and SecretReference
		if s.secretMgmtClient != nil {
			if err := s.secretMgmtClient.DeleteSecret(ctx, location, secretRefName); err != nil {
				kvPath, _ := location.KVPath()
				s.logger.Warn("Failed to delete secret during cleanup", "kvPath", kvPath, "error", err)
			} else {
				kvPath, _ := location.KVPath()
				s.logger.Debug("Deleted secret", "kvPath", kvPath)
			}
		}
		return "", nil
	}

	kvPath, err := location.KVPath()
	if err != nil {
		s.logger.Warn("Failed to construct KV path for secrets sync", "location", location, "error", err)
		return "", fmt.Errorf("failed to construct KV path for secrets sync: %w", err)
	}

	// Case 2: Have secrets to store/update in KV (either new or preserved)
	// Use PatchSecret for efficient server-side merge instead of read-modify-write
	if len(newSecretData) > 0 || len(preservedSecretKeys) > 0 {
		if s.secretMgmtClient == nil {
			return "", fmt.Errorf("secret management is not enabled but secret env vars were provided")
		}

		s.logger.Debug("Storing secrets in KV", "kvPath", kvPath, "newSecretCount", len(newSecretData), "preservedCount", len(preservedSecretKeys))

		// Build set of keys that should remain (new + preserved)
		keysToKeep := make(map[string]struct{})
		for key := range newSecretData {
			keysToKeep[key] = struct{}{}
		}
		for _, key := range preservedSecretKeys {
			keysToKeep[key] = struct{}{}
		}

		// existingInfo was pre-fetched by the caller (processEnvVars). Use it to compute deletions.
		var keysToDelete []string
		if existingInfo != nil {
			// Validate that preserved keys exist in the secret
			existingKeysSet := make(map[string]struct{})
			for _, key := range existingInfo.Keys {
				existingKeysSet[key] = struct{}{}
			}
			for _, key := range preservedSecretKeys {
				if _, ok := existingKeysSet[key]; !ok {
					return "", fmt.Errorf("preserved secret key %q not found in existing secrets at %s", key, kvPath)
				}
			}
			// Compute keys to delete: existing keys not in keysToKeep
			for _, key := range existingInfo.Keys {
				if _, keep := keysToKeep[key]; !keep {
					keysToDelete = append(keysToDelete, key)
				}
			}
		} else if len(preservedSecretKeys) > 0 {
			// No existing secret but trying to preserve keys - error
			return "", fmt.Errorf("no existing secrets found at %s to preserve keys", kvPath)
		}

		if existingInfo != nil {
			// Secret exists — use PatchSecret for server-side merge
			secretRefName, err = s.secretMgmtClient.PatchSecret(ctx, location, newSecretData, keysToDelete)
			if err != nil {
				if errors.Is(err, secretmanagersvc.ErrNotManaged) {
					return "", fmt.Errorf("secret path %q is already owned by another system and cannot be overwritten; manual cleanup may be required: %w", kvPath, utils.ErrSecretPathConflict)
				}
				return "", fmt.Errorf("failed to patch secrets: %w", err)
			}
		} else {
			// Secret doesn't exist — use CreateSecret
			secretRefName, err = s.secretMgmtClient.CreateSecret(ctx, location, newSecretData)
			if err != nil {
				if errors.Is(err, secretmanagersvc.ErrNotManaged) {
					return "", fmt.Errorf("secret path %q is already owned by another system and cannot be overwritten; manual cleanup may be required: %w", kvPath, utils.ErrSecretPathConflict)
				}
				return "", fmt.Errorf("failed to create secrets: %w", err)
			}
		}
	}

	// SecretReference creation/update is handled internally by secretMgmtClient.PatchSecret
	s.logger.Info("Secrets synchronized successfully", "componentName", location.EntityName, "kvPath", kvPath, "newSecretCount", len(newSecretData), "preservedSecretCount", len(preservedSecretKeys))
	return secretRefName, nil
}

func (s *agentManagerService) ListAgentBuilds(ctx context.Context, ouID string, projectName string, agentName string, limit int32, offset int32) ([]*models.BuildResponse, int32, error) {
	s.logger.Info("Listing agent builds", "agentName", agentName, "ouID", ouID, "projectName", projectName, "limit", limit, "offset", offset)
	// Validate organization exists
	_, err := s.ocClient.GetOrganization(ctx, ouID)
	if err != nil {
		s.logger.Error("Failed to validate organization", "ouID", ouID, "error", err)
		return nil, 0, translateOrgError(err)
	}

	// Check if component already exists
	agent, err := s.ocClient.GetComponent(ctx, ouID, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to fetch component", "agentName", agentName, "ouID", ouID, "projectName", projectName, "error", err)
		return nil, 0, translateAgentError(err)
	}

	if agent.Provisioning.Type != string(utils.InternalAgent) {
		return nil, 0, fmt.Errorf("build operation is not supported for agent type: '%s'", agent.Provisioning.Type)
	}

	// Fetch all builds from OpenChoreo first
	allBuilds, err := s.ocClient.ListBuilds(ctx, ouID, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to list builds from OpenChoreo", "agentName", agentName, "ouID", ouID, "projectName", projectName, "error", err)
		return nil, 0, err
	}

	total := int32(len(allBuilds))
	paginatedBuilds := paginateSlice(allBuilds, offset, limit)

	s.logger.Info("Listed builds successfully", "agentName", agentName, "ouID", ouID, "projectName", projectName, "totalBuilds", total, "returnedBuilds", len(paginatedBuilds))
	return paginatedBuilds, total, nil
}

func (s *agentManagerService) GetBuild(ctx context.Context, ouID string, projectName string, agentName string, buildName string) (*models.BuildDetailsResponse, error) {
	s.logger.Info("Getting build details", "agentName", agentName, "buildName", buildName, "ouID", ouID, "projectName", projectName)
	// Validate organization exists
	org, err := s.ocClient.GetOrganization(ctx, ouID)
	if err != nil {
		s.logger.Error("Failed to find organization", "ouID", ouID, "error", err)
		return nil, translateOrgError(err)
	}
	agent, err := s.ocClient.GetComponent(ctx, org.Name, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to fetch agent from OpenChoreo", "agentName", agentName, "error", err)
		return nil, translateAgentError(err)
	}
	if agent.Provisioning.Type != string(utils.InternalAgent) {
		return nil, fmt.Errorf("build operation is not supported for agent type: '%s'", agent.Provisioning.Type)
	}
	// Fetch the build from OpenChoreo
	build, err := s.ocClient.GetBuild(ctx, ouID, projectName, agentName, buildName)
	if err != nil {
		s.logger.Error("Failed to get build from OpenChoreo", "buildName", buildName, "agentName", agentName, "ouID", ouID, "projectName", projectName, "error", err)
		return nil, translateBuildError(err)
	}
	// As for the agent (applyA2ABasePath): an A2A build's inputInterface.basePath is its A2A base path, not the "/"
	// on its endpoint. Only here: kind creation reads the endpoint path through GetBuildByName.
	if utils.IsA2AAgentSubType(agent.Type.SubType) && build.InputInterface != nil {
		build.InputInterface.BasePath = build.A2ABasePath
	}

	s.logger.Info("Fetched build successfully", "agentName", agentName, "ouID", ouID, "projectName", projectName, "buildName", build.Name)
	return build, nil
}

func (s *agentManagerService) GetAgentDeployments(ctx context.Context, ouID string, projectName string, agentName string) ([]*models.DeploymentResponse, error) {
	s.logger.Info("Getting agent deployments", "agentName", agentName, "ouID", ouID, "projectName", projectName)
	project, err := s.ocClient.GetProject(ctx, ouID, projectName)
	if err != nil {
		s.logger.Error("Failed to find project", "projectName", projectName, "org", ouID, "error", err)
		return nil, translateProjectError(err)
	}
	// Get deployment pipeline name from project
	pipelineName := project.DeploymentPipeline
	deployments, err := s.ocClient.GetDeployments(ctx, ouID, pipelineName, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to get deployments from OpenChoreo", "agentName", agentName, "pipelineName", pipelineName, "ouID", ouID, "projectName", projectName, "error", err)
		return nil, fmt.Errorf("failed to get deployments for agent %s: %w", agentName, err)
	}

	s.logger.Info("Fetched deployments successfully", "agentName", agentName, "ouID", ouID, "projectName", projectName, "deploymentCount", len(deployments))

	// Reconcile isolation-tier runtimeClassName on out-of-band bindings. The build workflow
	// creates a release binding when a build completes, WITHOUT the backend's deploy-time config
	// write — so an agent in a gVisor/Kata environment first comes up on the default runtime. The
	// deploy-status poll is the natural point to detect that the binding now exists and correct it.
	// Only platform-hosted API agents carry a SandboxTemplate (and thus a runtimeClassName);
	// external agents have no pod to reconcile, so skip the work — and its per-environment API
	// calls — entirely for them. Best-effort and idempotent: it never fails the read, is a no-op
	// for all-runc setups, and converges in a single write per binding.
	agent, err := s.ocClient.GetComponent(ctx, ouID, projectName, agentName)
	if err != nil {
		s.logger.Warn("isolation reconcile: failed to fetch agent for type gate", "agentName", agentName, "error", err)
		return deployments, nil
	}
	if agent.Type.Type == string(utils.AgentTypeAPI) {
		s.reconcileIsolationRuntimeClass(ctx, ouID, agentName, deployments)
	}
	s.resolveDeployedKindVersions(ctx, ouID, agent.KindName, deployments)
	if s.exposesAgent(agent) {
		s.resolveGatewayDeployments(ctx, agent, ouID, projectName, agentName, deployments)
	}
	return deployments, nil
}

// resolveGatewayDeployments shows each bound environment's deployment as the gateway serves it: every endpoint at
// the agent's gateway URL, and the gateway deployment's status. Best-effort: an environment whose gateway deployment
// can't be read keeps its OpenChoreo URLs and shows no gateway status.
func (s *agentManagerService) resolveGatewayDeployments(
	ctx context.Context, agent *models.AgentResponse, ouID, projectName, agentName string, deployments []*models.DeploymentResponse,
) {
	for _, deployment := range deployments {
		if deployment == nil || deployment.EnvironmentUUID == "" || deployment.Status == client.DeploymentStatusNotDeployed {
			continue
		}
		url, err := s.resolveAgentURL(ctx, agent, ouID, projectName, agentName, deployment.Environment, deployment.EnvironmentUUID)
		if err != nil {
			s.logger.Warn("Failed to resolve the agent's gateway deployment; showing its OpenChoreo URL",
				"agentName", agentName, "environment", deployment.Environment, "error", err)
			continue
		}
		for i := range deployment.Endpoints {
			deployment.Endpoints[i].URL = url.For(deployment.Endpoints[i].URL)
		}
		if url.Status != nil {
			deployment.GatewayStatus = string(url.Status.Status)
			deployment.GatewayStatusReason = url.Status.Reason
		}
	}
}

// resolveAgentURL says where the agent is reached in the environment and what its gateway deployment shows.
func (s *agentManagerService) resolveAgentURL(
	ctx context.Context, agent *models.AgentResponse, ouID, projectName, agentName, environmentName, environmentUUID string,
) (AgentURL, error) {
	key, err := agentExposureKeyOf(agent, ouID, projectName, agentName, environmentName, environmentUUID)
	if err != nil {
		return AgentURL{}, err
	}
	url, err := s.exposure.ResolveURL(ctx, key)
	if err != nil {
		return AgentURL{}, fmt.Errorf("failed to resolve agent %s's gateway URL in %s: %w", agentName, environmentName, err)
	}
	return url, nil
}

// resolveDeployedKindVersions stamps each deployment with the Agent Kind version
// its image was published as, mutating deployments in place.
//
// The version an agent runs is a property of the deployment, not of the agent:
// redeploying on a newer kind version — or promoting one environment and not
// another — changes it per environment, while the component's kind-version label
// records only what the agent was created from. The image is the link between the
// two, since a published version's image is unique.
//
// Best-effort: a kind that can't be read leaves the versions empty rather than
// failing the deployments read, which must keep working for the rest of its data.
func (s *agentManagerService) resolveDeployedKindVersions(ctx context.Context, ouID, kindName string, deployments []*models.DeploymentResponse) {
	if kindName == "" || len(deployments) == 0 {
		return
	}
	kind, err := s.agentKindService.GetKind(ctx, ouID, kindName)
	if err != nil {
		s.logger.Warn("Failed to resolve deployed kind versions", "kindName", kindName, "error", err)
		return
	}
	versionByImage := make(map[string]string, len(kind.Versions))
	for _, v := range kind.Versions {
		if v.ImageId != "" {
			versionByImage[v.ImageId] = v.Version
		}
	}
	for _, deployment := range deployments {
		if deployment == nil {
			continue
		}
		// No entry means the image predates the kind or its version was deleted;
		// leaving it empty is the honest answer, and callers render nothing.
		deployment.KindVersion = versionByImage[deployment.ImageId]
	}
}

// reconcileIsolationRuntimeClass ensures every deployment whose environment has an isolation tier
// carries the matching runtimeClassName on its release binding. See EnsureReleaseBindingRuntimeClass
// for why this is needed (AutoDeploy bypasses the deploy-time config write). Best-effort: failures
// are logged and ignored so they never break the deployments read.
func (s *agentManagerService) reconcileIsolationRuntimeClass(ctx context.Context, ouID, agentName string, deployments []*models.DeploymentResponse) {
	if len(deployments) == 0 {
		return
	}
	envs, err := s.ocClient.ListEnvironments(ctx, ouID)
	if err != nil {
		s.logger.Warn("isolation reconcile: failed to list environments", "agentName", agentName, "error", err)
		return
	}
	// Map only the environments that actually have an isolation tier; for all-runc setups this
	// stays empty and we skip the work entirely.
	rcByEnv := make(map[string]string)
	for _, e := range envs {
		if rc := runtimeClassForIsolationTier(e.IsolationTier); rc != "" {
			rcByEnv[e.Name] = rc
		}
	}
	if len(rcByEnv) == 0 {
		return
	}
	for _, d := range deployments {
		rc, ok := rcByEnv[d.Environment]
		if !ok {
			continue
		}
		if err := s.ocClient.EnsureReleaseBindingRuntimeClass(ctx, ouID, agentName, d.Environment, rc); err != nil {
			s.logger.Warn("isolation reconcile: failed to set runtimeClassName",
				"agentName", agentName, "environment", d.Environment, "runtimeClass", rc, "error", err)
		}
	}
}

// UpdateAgentDeploymentState updates the deployment state of an agent in a specific environment
func (s *agentManagerService) UpdateAgentDeploymentState(ctx context.Context, ouID string, projectName string, agentName string, environment string, state string) error {
	s.logger.Info("Updating agent deployment state", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", environment, "state", state)

	// Validate organization exists
	org, err := s.ocClient.GetOrganization(ctx, ouID)
	if err != nil {
		s.logger.Error("Failed to find organization", "ouID", ouID, "error", err)
		return translateOrgError(err)
	}

	// Validate agent exists and is an internal agent
	agent, err := s.ocClient.GetComponent(ctx, org.Name, projectName, agentName)
	if err != nil {
		s.logger.Error("Failed to fetch agent from OpenChoreo", "agentName", agentName, "error", err)
		return translateAgentError(err)
	}
	if agent.Provisioning.Type != string(utils.InternalAgent) {
		return fmt.Errorf("deployment state update is not supported for agent type: '%s'", agent.Provisioning.Type)
	}

	// This both validates the environment exists and authorizes the caller
	// against its tier — one lookup, because requireEnvTier resolves the same
	// environment and translates the same not-found error. The route's
	// agent:suspend is the capability; this is the environment axis, and holding
	// one does not imply the other.
	env, err := s.requireEnvTier(ctx, ouID, environment)
	if err != nil {
		return err
	}

	// Convert string state to gen.ReleaseBindingSpecState
	var bindingState gen.ReleaseBindingSpecState
	switch state {
	case utils.DeploymentStateActive:
		bindingState = gen.ReleaseBindingSpecStateActive
	case utils.DeploymentStateUndeploy:
		bindingState = gen.ReleaseBindingSpecStateUndeploy
	default:
		return fmt.Errorf("%w: invalid state '%s', must be '%s' or '%s'", utils.ErrBadRequest, state, utils.DeploymentStateActive, utils.DeploymentStateUndeploy)
	}

	// Update the deployment state via OpenChoreo client
	err = s.ocClient.UpdateDeploymentState(ctx, ouID, projectName, agentName, environment, bindingState)
	if err != nil {
		s.logger.Error("Failed to update deployment state", "agentName", agentName, "environment", environment, "state", state, "error", err)
		return fmt.Errorf("failed to update deployment state for agent %s in environment %s: %w", agentName, environment, err)
	}
	if bindingState == gen.ReleaseBindingSpecStateUndeploy {
		s.dropPlatformCard(ctx, ouID, projectName, agentName, environment)
		err = s.teardownAgentEnv(ctx, agent, ouID, projectName, agentName, env)
	} else {
		err = s.reexposeAgentEnv(ctx, agent, ouID, projectName, agentName, env)
	}
	if err != nil {
		s.logger.Error("Updated deployment state but not the agent's gateway exposure", "agentName", agentName, "environment", environment, "state", state, "error", err)
		return fmt.Errorf("agent %s is %s in %s but its gateway exposure was not updated (retry to reconcile): %w", agentName, state, environment, err)
	}

	s.logger.Info("Updated deployment state successfully", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", environment, "state", state)
	return nil
}

// dropPlatformCard removes an undeployed agent's gateway card; a user-registered URL stays. Best effort.
func (s *agentManagerService) dropPlatformCard(ctx context.Context, ouID, projectName, agentName, environment string) {
	if s.a2aCardRepo == nil {
		return
	}
	if err := s.a2aCardRepo.DeletePlatformForAgentEnv(ctx, ouID, projectName, agentName, environment); err != nil {
		s.logger.Warn("Undeployed agent but failed to drop its A2A card",
			"agentName", agentName, "environment", environment, "error", err)
	}
}

func (s *agentManagerService) GetAgentEndpoints(ctx context.Context, ouID string, projectName string, agentName string, environmentName string) (map[string]models.EndpointsResponse, error) {
	s.logger.Info("Getting agent endpoints", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", environmentName)
	// Validate organization exists
	org, err := s.ocClient.GetOrganization(ctx, ouID)
	if err != nil {
		s.logger.Error("Failed to find organization", "ouID", ouID, "error", err)
		return nil, translateOrgError(err)
	}
	project, err := s.ocClient.GetProject(ctx, ouID, projectName)
	if err != nil {
		s.logger.Error("Failed to find project", "projectName", projectName, "ouID", ouID, "error", err)
		return nil, translateProjectError(err)
	}
	agent, err := s.ocClient.GetComponent(ctx, org.Name, project.Name, agentName)
	if err != nil {
		s.logger.Error("Failed to fetch agent", "agentName", agentName, "projectName", projectName, "ouID", ouID, "error", err)
		return nil, translateAgentError(err)
	}
	if agent.Provisioning.Type != string(utils.InternalAgent) {
		return nil, fmt.Errorf("endpoints are not supported for agent type: '%s'", agent.Provisioning.Type)
	}
	// Check if environment exists
	env, err := s.ocClient.GetEnvironment(ctx, ouID, environmentName)
	if err != nil {
		s.logger.Error("Failed to validate environment", "environment", environmentName, "ouID", ouID, "error", err)
		return nil, translateEnvironmentError(err)
	}
	s.logger.Debug("Fetching agent endpoints from OpenChoreo", "agentName", agentName, "environment", environmentName, "ouID", ouID, "projectName", projectName)
	endpoints, err := s.ocClient.GetComponentEndpoints(ctx, ouID, projectName, agentName, environmentName)
	if err != nil {
		s.logger.Error("Failed to fetch endpoints", "agentName", agentName, "environment", environmentName, "ouID", ouID, "projectName", projectName, "error", err)
		return nil, fmt.Errorf("failed to get endpoints for agent %s: %w", agentName, err)
	}
	if s.exposesAgent(agent) {
		url, err := s.resolveAgentURL(ctx, agent, ouID, projectName, agentName, environmentName, env.UUID)
		if err != nil {
			return nil, err
		}
		for name, endpoint := range endpoints {
			endpoint.URL = url.For(endpoint.URL)
			endpoints[name] = endpoint
		}
	}

	s.logger.Info("Fetched endpoints successfully", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", environmentName, "endpointCount", len(endpoints))
	return endpoints, nil
}

func (s *agentManagerService) GetAgentConfigurations(ctx context.Context, ouID string, projectName string, agentName string, environment string) ([]models.EnvVars, error) {
	s.logger.Info("Getting agent configurations", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", environment)
	if _, err := s.ocClient.GetOrganization(ctx, ouID); err != nil {
		s.logger.Error("Failed to find organization", "ouID", ouID, "error", err)
		return nil, translateOrgError(err)
	}
	// Check if environment exists
	_, err := s.ocClient.GetEnvironment(ctx, ouID, environment)
	if err != nil {
		s.logger.Error("Failed to validate environment", "environment", environment, "ouID", ouID, "error", err)
		return nil, translateEnvironmentError(err)
	}

	s.logger.Debug("Fetching agent configurations from OpenChoreo", "agentName", agentName, "environment", environment, "ouID", ouID, "projectName", projectName)
	configurations, err := s.ocClient.GetComponentConfigurations(ctx, ouID, projectName, agentName, environment)
	if err != nil {
		s.logger.Error("Failed to fetch configurations", "agentName", agentName, "environment", environment, "ouID", ouID, "projectName", projectName, "error", err)
		return nil, fmt.Errorf("failed to get configurations for agent %s: %w", agentName, err)
	}

	// Build the set of system-managed env var keys for this agent + env. The
	// authoritative source is the env_variables table (populated when the user
	// connects an LLM provider, MCP server, etc.) — not the static
	// SystemInjectedEnvVars allowlist, which only covers platform-injected
	// boot-time vars (OTEL, agent API key).
	systemKeys := map[string]bool{}
	if agent, agentErr := s.ocClient.GetComponent(ctx, ouID, projectName, agentName); agentErr == nil && agent != nil && agent.UUID != "" {
		if dbKeys, listErr := s.agentConfigurationService.ListSystemManagedEnvVarKeys(ctx, agent.Name, ouID, projectName, environment); listErr == nil {
			systemKeys = dbKeys
		} else {
			s.logger.Warn("Failed to list system-managed env var keys; falling back to allowlist only", "agentName", agentName, "environment", environment, "error", listErr)
		}
	}
	// Also mark statically-injected platform vars (OTEL endpoint, agent API key)
	// so they show as read-only regardless of DB state.
	for i := range configurations {
		key := configurations[i].Key
		if systemKeys[key] {
			configurations[i].IsSystem = true
			continue
		}
		if _, ok := client.SystemInjectedEnvVars[key]; ok {
			configurations[i].IsSystem = true
		}
	}

	s.logger.Info("Fetched configurations successfully", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", environment, "configCount", len(configurations))
	return configurations, nil
}

func (s *agentManagerService) GetAgentFileMounts(ctx context.Context, ouID string, projectName string, agentName string, environment string) ([]models.FileMountEntry, error) {
	s.logger.Info("Getting agent file mounts", "agentName", agentName, "ouID", ouID, "projectName", projectName, "environment", environment)

	fileMounts, err := s.ocClient.GetComponentFileMounts(ctx, ouID, projectName, agentName, environment)
	if err != nil {
		s.logger.Error("Failed to fetch file mounts", "agentName", agentName, "error", err)
		return nil, fmt.Errorf("failed to get file mounts for agent %s: %w", agentName, err)
	}

	s.logger.Info("Fetched file mounts successfully", "agentName", agentName, "count", len(fileMounts))
	return fileMounts, nil
}

// GetAgentEnvConfig returns the full per-environment agent_configs row for (agent, environment)
// — tracing/instrumentation plus CORS and endpoint-authentication settings — or nil when none is
// persisted yet. Unlike GetAgent (which reads only the lowest environment's config), this is scoped
// to the requested environment so the console seeds the correct per-env values.
func (s *agentManagerService) GetAgentEnvConfig(ctx context.Context, ouID, projectName, agentName, environment string) (*models.AgentConfig, error) {
	cfg, err := s.agentConfigRepo.Get(ctx, ouID, projectName, agentName, environment)
	if errors.Is(err, repositories.ErrAgentConfigNotFound) {
		return nil, nil //nolint:nilnil // "no config yet" is a valid, expected state distinct from an error
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get agent env config: %w", err)
	}
	return cfg, nil
}

// modelBuildToSpecBuild converts a models.Build (from GetComponent) into a spec.Build for CreateAgent enrichment.
func modelBuildToSpecBuild(b *models.Build) *spec.Build {
	if b == nil {
		return nil
	}
	if b.Buildpack != nil {
		bpCfg := spec.BuildpackConfig{Language: b.Buildpack.Language}
		if b.Buildpack.LanguageVersion != "" {
			bpCfg.LanguageVersion = &b.Buildpack.LanguageVersion
		}
		if b.Buildpack.RunCommand != "" {
			bpCfg.RunCommand = &b.Buildpack.RunCommand
		}
		bp := spec.BuildpackBuildAsBuild(spec.NewBuildpackBuild("buildpack", bpCfg))
		return &bp
	}
	if b.Docker != nil {
		d := spec.DockerBuildAsBuild(spec.NewDockerBuild("docker", spec.DockerConfig{DockerfilePath: b.Docker.DockerfilePath}))
		return &d
	}
	return nil
}

// inputInterfaceToEndpoints converts an InputInterfaceConfig to the slice expected by CreateInternalAgentFromKindWorkload.
// Note: Workload CRs require inline schema content, not a file path. Kind-sourced agents have no git
// checkout/build step to resolve a schema path into content themselves, so CreateAgent must resolve
// the source agent's schema content up front and pass it in via cfg.SchemaContent.
func inputInterfaceToEndpoints(cfg *client.InputInterfaceConfig, componentName string) []client.InputInterfaceEndpoint {
	if cfg == nil {
		return nil
	}
	ep := client.InputInterfaceEndpoint{
		Name:       client.AgentEndpointName(componentName),
		Port:       int(cfg.Port),
		Type:       cfg.Type,
		BasePath:   cfg.BasePath,
		Visibility: []string{"external"},
	}
	if cfg.SchemaContent != "" {
		ep.Schema = &client.EndpointSchema{Content: cfg.SchemaContent, Type: client.SchemaTypeOpenAPI}
	}
	return []client.InputInterfaceEndpoint{ep}
}

// kindWorkloadEndpoints is the endpoint a kind agent's workload declares. An A2A agent's endpoint path is its service
// URL's path, not its base path (see client.CreateComponentRequest.A2AEndpointBasePath).
func kindWorkloadEndpoints(req client.CreateComponentRequest) []client.InputInterfaceEndpoint {
	endpoints := inputInterfaceToEndpoints(req.InputInterface, req.Name)
	if utils.IsA2AAgentSubType(req.AgentType.SubType) {
		for i := range endpoints {
			endpoints[i].BasePath = req.A2AEndpointBasePath()
		}
	}
	return endpoints
}

// buildNameOf returns a triggered build's name for an audit record, tolerating
// a nil response so the audit path cannot panic on a failed build.
// buildCommitOf returns the commit the build runs, which TriggerBuild may have
// resolved, falling back to the requested one when no build was started.
func buildCommitOf(build *models.BuildResponse, requested string) string {
	if build == nil || build.BuildParameters.CommitID == "" {
		return requested
	}
	return build.BuildParameters.CommitID
}

func buildNameOf(build *models.BuildResponse) string {
	if build == nil {
		return ""
	}
	return build.Name
}

// enqueueCreatedAPIAgent exposes a new API agent in its first environment, since neither the kind bind nor the
// source build workflow notifies AMS. Best effort: its first deploy exposes it otherwise. The render waits for the
// agent's endpoint until the build binds the environment.
func (s *agentManagerService) enqueueCreatedAPIAgent(
	ctx context.Context,
	subType, ouID, projectName, agentName, environmentName, environmentUUID string,
	artifact *models.Artifact,
) {
	shape, ok := agentGatewayShapeFor(subType)
	if !ok || artifact == nil || s.exposure == nil {
		return
	}
	envUUID, err := uuid.Parse(environmentUUID)
	if err != nil {
		s.logger.Error("Cannot expose the new agent on the gateway: environment UUID is unparseable",
			"agentName", agentName, "environment", environmentName, "environmentUUID", environmentUUID, "error", err)
		return
	}
	var agentUUID *uuid.UUID
	if agent, err := s.ocClient.GetComponent(ctx, ouID, projectName, agentName); err != nil {
		s.logger.Warn("Could not read the new agent's UUID; its exposure falls back to name checks",
			"agentName", agentName, "error", err)
	} else {
		agentUUID = parseAgentUUID(agent.UUID)
	}
	key := agentExposureKey{OUID: ouID, ProjectName: projectName, AgentName: agentName, EnvironmentName: environmentName, EnvironmentUUID: envUUID, AgentUUID: agentUUID}
	err = s.exposure.tx(ctx, func(tx *gorm.DB) error {
		return s.exposure.Publish(ctx, tx, s.gatewayKind(shape), key, agentArtifactRef(artifact), shape.Protocol)
	})
	if err != nil {
		s.logger.Error("Failed to record the new agent's gateway exposure; its first deploy records it",
			"agentName", agentName, "environment", environmentName, "error", err)
		return
	}
	s.exposure.Nudge()
}

// parseAgentUUID returns nil for a missing or malformed UUID; the reconciler then checks by name.
func parseAgentUUID(raw string) *uuid.UUID {
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil
	}
	return &id
}

// gatewayKind is the reconcile kind that renders an artifact of shape.
func (s *agentManagerService) gatewayKind(shape agentGatewayShape) reconcile.EnvironmentKind {
	if shape == restAgentShape {
		return s.restAgentKind
	}
	return s.a2aPublisher.kind
}

// exposesAgent is true for an agent its environment's ingress gateway serves, on a service wired to expose it.
func (s *agentManagerService) exposesAgent(agent *models.AgentResponse) bool {
	_, ok := agentGatewayShapeOf(agent)
	return ok && s.exposure != nil && s.a2aPublisher != nil
}

// agentEnvArtifactFunc ensures, in the exposure transaction, the agent's artifact in the environment with the kind
// its gateway shape names, switching a legacy REST agent's Agent row in place; nil for an agent the gateway does
// not serve.
func (s *agentManagerService) agentEnvArtifactFunc(
	agent *models.AgentResponse, ouID, projectName, agentName, envUUID string,
) func(tx *gorm.DB) (*models.Artifact, error) {
	shape, ok := agentGatewayShapeOf(agent)
	if !ok {
		return nil
	}
	return func(tx *gorm.DB) (*models.Artifact, error) {
		artifact, err := ensureExposedAgentEnvAPIArtifact(tx, s.artifactRepo, ouID, projectName, agentName, envUUID, shape)
		if err != nil {
			return nil, fmt.Errorf("failed to ensure the agent's API artifact for environment %s: %w", envUUID, err)
		}
		return artifact, nil
	}
}

// exposeAgentEnv ensures the agent's artifact, runs save (nil when there is nothing to save) and exposes the agent
// in the environment with its render queued on the ingress gateway, all in one transaction; the worker is nudged
// after commit. It returns the artifact it exposed.
func (s *agentManagerService) exposeAgentEnv(
	ctx context.Context, agent *models.AgentResponse, key agentExposureKey,
	artifact func(tx *gorm.DB) (*models.Artifact, error), save func(tx *gorm.DB) error,
) (models.ArtifactRef, error) {
	shape, ok := agentGatewayShapeOf(agent)
	if !ok {
		return models.ArtifactRef{}, fmt.Errorf("agent %s is not served through the gateway", agent.Name)
	}
	var exposed models.ArtifactRef
	err := s.exposure.tx(ctx, func(tx *gorm.DB) error {
		a, err := artifact(tx)
		if err != nil {
			return err
		}
		if save != nil {
			if err := save(tx); err != nil {
				return err
			}
		}
		exposed = agentArtifactRef(a)
		return s.exposure.Publish(ctx, tx, s.gatewayKind(shape), key, exposed, shape.Protocol)
	})
	if err != nil {
		return models.ArtifactRef{}, err
	}
	s.exposure.Nudge()
	return exposed, nil
}

// saveDeploySettings saves the environment's config in one transaction with the agent's gateway exposure, so
// neither lands without the other. A REST agent's re-render from the new settings is queued in that transaction
// (exposeAgentEnv). An A2A or external agent republishes as SaveAndRepublish describes.
func (s *agentManagerService) saveDeploySettings(
	ctx context.Context, agent *models.AgentResponse, key agentExposureKey,
	artifact func(tx *gorm.DB) (*models.Artifact, error), cfg *models.AgentConfig,
) error {
	save := func(tx *gorm.DB) error { return s.agentConfigRepo.WithTx(tx).Upsert(ctx, cfg) }
	if shape, _ := agentGatewayShapeOf(agent); shape != restAgentShape {
		return s.a2aPublisher.SaveAndRepublish(ctx, agent, key, artifact, save)
	}
	_, err := s.exposeAgentEnv(ctx, agent, key, artifact, save)
	return err
}

// recordAgentEnvDeploy saves what an agent deploy, promote or re-activation to the environment changed in AMS, once
// the OpenChoreo call has succeeded: the environment's config and, for an agent the gateway serves, its artifact and
// exposure, in one transaction (exposeAgentEnv). An error fails the request: the agent runs, and a retry
// reconciles. An external agent's record is its proxy row.
func (s *agentManagerService) recordAgentEnvDeploy(
	ctx context.Context, agent *models.AgentResponse, cfg *models.AgentConfig, environmentUUID string,
	artifact func(tx *gorm.DB) (*models.Artifact, error),
) error {
	if isExternalProvisioned(agent) || !s.exposesAgent(agent) {
		return s.agentConfigRepo.Upsert(ctx, cfg)
	}
	key, err := agentExposureKeyOf(agent, cfg.OUID, cfg.ProjectName, cfg.AgentName, cfg.EnvironmentName, environmentUUID)
	if err != nil {
		return err
	}
	_, err = s.exposeAgentEnv(ctx, agent, key, artifact, func(tx *gorm.DB) error {
		return s.agentConfigRepo.WithTx(tx).Upsert(ctx, cfg)
	})
	return err
}

// recordLegacyAgentEnvPromote saves the target's config for a promote that bound a legacy release, which its trait
// serves. Whatever a gateway-pushed release left exposed in the environment is torn down in the same transaction,
// so the environment has one writer.
func (s *agentManagerService) recordLegacyAgentEnvPromote(
	ctx context.Context, agent *models.AgentResponse, cfg *models.AgentConfig, environmentUUID string, artifact *models.Artifact,
) error {
	if !s.exposesAgent(agent) {
		return s.agentConfigRepo.Upsert(ctx, cfg)
	}
	key, err := agentExposureKeyOf(agent, cfg.OUID, cfg.ProjectName, cfg.AgentName, cfg.EnvironmentName, environmentUUID)
	if err != nil {
		return err
	}
	return s.exposure.tx(ctx, func(tx *gorm.DB) error {
		if err := s.agentConfigRepo.WithTx(tx).Upsert(ctx, cfg); err != nil {
			return err
		}
		return s.exposure.TeardownEnv(ctx, tx, key, agentArtifactRef(artifact))
	})
}

// reexposeAgentEnv exposes a re-activated agent in the environment again, against its existing artifact. A REST agent
// whose bound release is legacy stays on its trait.
func (s *agentManagerService) reexposeAgentEnv(
	ctx context.Context, agent *models.AgentResponse, ouID, projectName, agentName string, env *models.EnvironmentResponse,
) error {
	if !s.exposesAgent(agent) {
		return nil
	}
	if shape, _ := agentGatewayShapeOf(agent); shape == restAgentShape {
		traits, _, err := s.ocClient.GetReleaseBindingTraits(ctx, ouID, agentName, env.Name)
		if err != nil {
			return fmt.Errorf("failed to read the environment's release traits: %w", err)
		}
		if slices.Contains(traits, client.TraitAPIManagement) {
			return nil
		}
	}
	key, err := agentExposureKeyOf(agent, ouID, projectName, agentName, env.Name, env.UUID)
	if err != nil {
		return err
	}
	_, err = s.exposeAgentEnv(ctx, agent, key, s.agentEnvArtifactFunc(agent, ouID, projectName, agentName, env.UUID), nil)
	return err
}

// teardownAgentEnv undeploys an undeployed agent from its environment's gateways and drops its exposure; its
// artifact and API keys stay for a redeploy.
func (s *agentManagerService) teardownAgentEnv(
	ctx context.Context, agent *models.AgentResponse, ouID, projectName, agentName string, env *models.EnvironmentResponse,
) error {
	if !s.exposesAgent(agent) {
		return nil
	}
	key, err := agentExposureKeyOf(agent, ouID, projectName, agentName, env.Name, env.UUID)
	if err != nil {
		return err
	}
	return s.exposure.tx(ctx, func(tx *gorm.DB) error {
		var placed models.ArtifactRef
		artifact, err := agentEnvAPIArtifact(s.artifactRepo.WithTx(tx), ouID, projectName, agentName, env.UUID, models.AgentArtifactKinds...)
		switch {
		case err == nil:
			placed = agentArtifactRef(artifact)
		case !errors.Is(err, utils.ErrArtifactNotFound):
			return fmt.Errorf("failed to read the agent's API artifact: %w", err)
		}
		return s.exposure.TeardownEnv(ctx, tx, key, placed)
	})
}

// agentExposureKeyOf names the agent's exposure in the environment.
func agentExposureKeyOf(
	agent *models.AgentResponse, ouID, projectName, agentName, environmentName, environmentUUID string,
) (agentExposureKey, error) {
	envUUID, err := uuid.Parse(environmentUUID)
	if err != nil {
		return agentExposureKey{}, fmt.Errorf("environment %q has an unparseable UUID %q: %w", environmentName, environmentUUID, err)
	}
	return agentExposureKey{
		OUID: ouID, ProjectName: projectName, AgentName: agentName, EnvironmentName: environmentName,
		EnvironmentUUID: envUUID, AgentUUID: parseAgentUUID(agent.UUID),
	}, nil
}

// agentExposureKeyFor is the agent's exposure in the environment and whether a settings save there re-renders it on
// the gateway: always for a platform agent the gateway serves, and for an external agent only while the
// environment is proxied.
func (s *agentManagerService) agentExposureKeyFor(
	ctx context.Context,
	agent *models.AgentResponse,
	ouID, projectName, agentName, environmentName, environmentUUID string,
) (agentExposureKey, bool, error) {
	if !s.exposesAgent(agent) {
		return agentExposureKey{}, false, nil
	}
	key, err := agentExposureKeyOf(agent, ouID, projectName, agentName, environmentName, environmentUUID)
	if err != nil {
		return agentExposureKey{}, false, err
	}
	if !isExternalProvisioned(agent) {
		return key, true, nil
	}
	proxied, err := s.a2aPublisher.ShouldPublish(ctx, nil, agent, ouID, projectName, key.EnvironmentUUID)
	if err != nil || !proxied {
		return agentExposureKey{}, false, err
	}
	return key, true, nil
}
