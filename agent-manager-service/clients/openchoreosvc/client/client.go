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

// Package client provides the OpenChoreo API client.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg clientmocks -out ../../clientmocks/openchoreo_client_fake.go . OpenChoreoClient:OpenChoreoClientMock
package client

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/gen"
	"github.com/wso2/agent-manager/agent-manager-service/clients/requests"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/orgctx"
)

// HeaderImpersonateOrg carries the org UUID the call is performed on behalf
// of, resolved from the request context (see middleware.GetResolvedOrg).
const HeaderImpersonateOrg = "X-Impersonate-Org"

// Config contains configuration for the OpenChoreo client
type Config struct {
	BaseURL      string
	AuthProvider AuthProvider
	RetryConfig  requests.RequestRetryConfig
	// DefaultNamespace is the OpenChoreo namespace (organization) all API
	// calls are scoped to. The deployment runs single-namespace, so every
	// method overrides its namespace/org argument with this value.
	DefaultNamespace string
	// ResourceLabels are stamped on every Component and ReleaseBinding the
	// client writes, overwriting any existing value for the same key. Empty by
	// default; a deployment injects its own (e.g. WSO2 Cloud's product label,
	// which product-scoped suspension selects ReleaseBindings by).
	ResourceLabels map[string]string
}

// OpenChoreoClient defines the interface for OpenChoreo operations
type OpenChoreoClient interface {
	// NamespaceFor resolves the OpenChoreo namespace an OU's workloads run in.
	// Callers that address that namespace outside this client (e.g. observability
	// log/metric queries) use this so the resolution stays in one place.
	NamespaceFor(ouID string) string

	// Organization Operations (maps to OC namespaces)
	GetOrganization(ctx context.Context, ouID string) (*models.OrganizationResponse, error)
	ListOrganizations(ctx context.Context) ([]*models.OrganizationResponse, error)

	// Project Operations
	CreateProject(ctx context.Context, ouID string, req CreateProjectRequest) error
	GetProject(ctx context.Context, ouID, projectName string) (*models.ProjectResponse, error)
	PatchProject(ctx context.Context, ouID, projectName string, req PatchProjectRequest) error
	DeleteProject(ctx context.Context, ouID, projectName string) error
	ListProjects(ctx context.Context, ouID string) ([]*models.ProjectResponse, error)
	EnsureProjectReleaseBinding(ctx context.Context, ouID, projectName, environmentName string) error

	// Component Operations
	CreateComponent(ctx context.Context, ouID, projectName string, req CreateComponentRequest) error
	GetComponent(ctx context.Context, ouID, projectName, componentName string) (*models.AgentResponse, error)
	// GetComponentReconcileBlock reports why OpenChoreo cannot reconcile the component, or nil when
	// nothing is blocking it. Used to refuse writes the Component controller would silently discard.
	GetComponentReconcileBlock(ctx context.Context, ouID, componentName string) (*ComponentReconcileBlock, error)
	UpdateComponentBasicInfo(ctx context.Context, ouID, projectName, componentName string, req UpdateComponentBasicInfoRequest) error
	GetEnvResourceConfigs(ctx context.Context, ouID, projectName, componentName, environment string) (*ComponentResourceConfigsResponse, error)
	UpdateEnvResourceConfigs(ctx context.Context, ouID, projectName, componentName, environment string, req UpdateComponentResourceConfigsRequest) error
	DeleteComponent(ctx context.Context, ouID, projectName, componentName string) error
	// ListComponents returns only the agent components in the project. Projects are shared
	// across WSO2 Cloud products, so a project can also hold components another product
	// created; those are deliberately left out (see isAgentComponentType).
	ListComponents(ctx context.Context, ouID, projectName string) ([]*models.AgentResponse, error)
	// ListAgentDeploymentStates returns the release bindings of the named agents, each as one
	// agent's status and last deploy time in one environment. Bindings of other components in
	// the namespace (another product's, in a shared project) are not read. It reads the bindings only:
	// unlike GetDeployments it does not fetch each binding's runtime state, so an agent
	// whose binding is Ready but whose pods never became ready is reported active.
	ListAgentDeploymentStates(ctx context.Context, ouID string, agentNames []string) ([]models.AgentDeploymentState, error)
	// CountProjectComponents counts every component in the project, including those other
	// products created. Emptiness checks must use this rather than ListComponents, which
	// would report a project still holding another product's components as empty.
	CountProjectComponents(ctx context.Context, ouID, projectName string) (int, error)
	ListComponentsByKind(ctx context.Context, ouID, projectName, kindName string) ([]*models.AgentResponse, error)
	ComponentExists(ctx context.Context, ouID, projectName, componentName string) (bool, error)
	AttachTraits(ctx context.Context, ouID, projectName, componentName string, traitRequests []TraitRequest) error
	DetachTrait(ctx context.Context, ouID, projectName, componentName string, traitType TraitType) error
	HasTrait(ctx context.Context, ouID, projectName, componentName string, traitType TraitType) (bool, error)
	UpdateComponentDeploymentConfig(ctx context.Context, ouID, projectName, componentName string, req ComponentDeploymentConfigRequest) error
	GetComponentBaseEnvVars(ctx context.Context, ouID, componentName string) ([]EnvVar, error)
	UpdateComponentEnvVars(ctx context.Context, ouID, projectName, componentName string, envVars []EnvVar) error
	ReplaceComponentEnvVars(ctx context.Context, ouID, projectName, componentName string, envVars []EnvVar) error
	ReplaceComponentFileMounts(ctx context.Context, ouID, projectName, componentName string, files []FileVar) error
	UpdateReleaseBindingEnvVars(ctx context.Context, ouID, projectName, componentName, envName string, envVars []EnvVar) error
	RemoveComponentEnvironmentVariables(ctx context.Context, ouID, projectName, componentName string, envVarKeys []string) error
	RemoveReleaseBindingEnvVars(ctx context.Context, ouID, projectName, componentName, envName string, envVarKeys []string) error
	SetReleaseBindingSecretSyncRevision(ctx context.Context, ouID, componentName, envName, revision string) error
	ComponentTypeDeclaresEnvironmentConfig(ctx context.Context, ouID, componentName, field string) (bool, error)
	IsSecretSyncRevisionApplied(ctx context.Context, ouID, componentName, envName, revision string) (bool, error)
	SyncEditedWorkloadSecrets(ctx context.Context, ouID, componentName, envName string, editedKeys []string) error
	ReplaceReleaseBindingEnvVars(ctx context.Context, ouID, projectName, componentName, envName string, keysToRemove []string, envVarsToAdd []EnvVar) error
	// GetReleaseBindingEnvVars returns the env vars the environment's ReleaseBinding sets itself,
	// without the Workload values it inherits; none when the component has no binding there.
	GetReleaseBindingEnvVars(ctx context.Context, ouID, componentName, envName string) ([]EnvVar, error)
	RemoveWorkloadEnvVars(ctx context.Context, ouID, componentName string, envVarKeys []string) error
	GetComponentEndpoints(ctx context.Context, ouID, projectName, componentName, environment string) (map[string]models.EndpointsResponse, error)

	// GetReleaseBindingServiceURL returns the in-cluster address of the
	// component's endpoint in one environment, as the release binding's status
	// reports it. Empty string with a nil error means the binding has not
	// published one yet.
	GetReleaseBindingServiceURL(ctx context.Context, ouID, componentName, environment string) (string, error)
	// GetReleaseBindingEndpointServiceURL returns the in-cluster service URL of one named endpoint
	// of a component's release binding, scoped to the project; releaseBindingName picks the binding when
	// the component has more than one in the environment. "" with a nil error means the binding has not
	// reconciled yet; ErrReleaseBindingNotFound, ErrAmbiguousReleaseBinding, ErrReleaseBindingMismatch or
	// ErrEndpointNotFound otherwise.
	GetReleaseBindingEndpointServiceURL(ctx context.Context, ouID, projectName, componentName, endpointName, environment, releaseBindingName string) (string, error)
	// GetReleaseBindingRollout reports the binding's release and whether its rollout has finished.
	GetReleaseBindingRollout(ctx context.Context, ouID, componentName, environment string) (ReleaseBindingRollout, error)
	// GetReleaseBindingTraits names the traits on the release bound in the environment; bound is false when the
	// environment has no binding.
	GetReleaseBindingTraits(ctx context.Context, ouID, componentName, environment string) (traits []TraitType, bound bool, err error)
	// GetComponentReleaseImage returns the image a component release was cut with, or "" when it carries none.
	GetComponentReleaseImage(ctx context.Context, ouID, releaseName string) (string, error)
	// GetReleaseAgentAPIKeyTrait reads how the env-injection trait frozen into the release bound in the
	// environment delivers the agent API key.
	GetReleaseAgentAPIKeyTrait(ctx context.Context, ouID, componentName, environment string) (ReleaseAgentAPIKeyTrait, error)
	// GetReleaseBindingAgentAPIKeySecretRef returns the env-injection trait's per-environment
	// agentApiKeySecretRef on the release binding in the environment, or "" when there is none.
	GetReleaseBindingAgentAPIKeySecretRef(ctx context.Context, ouID, componentName, environment string) (string, error)
	GetComponentConfigurations(ctx context.Context, ouID, projectName, componentName, environment string) ([]models.EnvVars, error)
	GetComponentFileMounts(ctx context.Context, ouID, projectName, componentName, environment string) ([]models.FileMountEntry, error)

	// Build Operations
	// workflowRunName may be supplied by the service when deployment-specific work must
	// happen before the run is created. An empty value preserves the default behavior and
	// lets the client generate the name. runEnvVars are added to this run's environment
	// variables only, never to the component; the build applies them only if it creates the
	// first environment's ReleaseBinding, so they don't change a binding that already exists.
	// buildClient, when non-nil, issues the run's organization-scoped build token; it is
	// called, and the token attached to this run as the ampBuild parameter, only when the
	// component's build workflow is listed in config.BuildClient.Workflows and, for a
	// namespaced Workflow, declares ampBuild; a listed ClusterWorkflow is not read (see
	// attachBuildClient and withBuildClient). trigger is what started the build; it is
	// recorded on the run as LabelKeyBuildTrigger, and left off when empty. When commitID
	// is empty and resolveCommit is non-nil, the run is pinned to the commit resolveCommit
	// returns for the component's repository; an empty answer builds the branch tip.
	TriggerBuild(ctx context.Context, ouID, projectName, componentName, commitID string, resolveCommit CommitResolver, workflowRunName string, trigger BuildTrigger, runEnvVars []EnvVar, buildClient BuildClientSource) (*models.BuildResponse, error)
	// GetBuildRun returns what the build publisher endpoint needs to know about a
	// WorkflowRun: its owner labels, the workflow it runs and its status. A run that
	// does not exist in the organization's namespace is utils.ErrNotFound.
	GetBuildRun(ctx context.Context, ouID, runName string) (*BuildRunInfo, error)
	// PublishBuildWorkload performs what a build's workload step does once it has
	// generated the Workload: write it, record it on the WorkflowRun, cut a
	// ComponentRelease named after the run and bind the project's first environment
	// to it. See publishBuildWorkload for the exact contract.
	PublishBuildWorkload(ctx context.Context, ouID string, req PublishBuildWorkloadRequest) error
	GetBuild(ctx context.Context, ouID, projectName, componentName, buildName string) (*models.BuildDetailsResponse, error)
	GetBuildByName(ctx context.Context, ouID, buildName string) (*models.BuildDetailsResponse, error)
	ListBuilds(ctx context.Context, ouID, projectName, componentName string) ([]*models.BuildResponse, error)
	UpdateComponentBuildParameters(ctx context.Context, ouID, projectName, componentName string, req UpdateComponentBuildParametersRequest) error

	// Deployment Operations
	Deploy(ctx context.Context, ouID, projectName, componentName string, req DeployRequest) error
	CreateInternalAgentFromKindWorkload(ctx context.Context, ouID, projectName, componentName string, req InternalAgentFromKindWorkloadRequest) error
	// EnsureReleaseAndBinding cuts a ComponentRelease from the component's current state and
	// binds it to the environment, carrying that environment's configuration as workloadOverrides,
	// plus (when non-nil) traitEnvConfigs/componentTypeConfigs in the same Get→mutate→Update cycle.
	// Components are created with autoDeploy off, so this is the only thing that advances what an
	// environment runs outside the build workflow: every deploy and every kind-sourced agent
	// creation goes through it. Trait/component-type configs must land in this same write, not a
	// follow-up call: a second write to the same binding races this one's resourceVersion and can
	// let OpenChoreo's controllers observe (and successfully apply) two different renders for what
	// is logically one deploy, each standing up its own pod.
	EnsureReleaseAndBinding(ctx context.Context, ouID, projectName, componentName, environment string, envOverrides []EnvVar, fileOverrides []FileVar, traitEnvConfigs map[string]interface{}, componentTypeConfigs map[string]interface{}) error
	GetDeployments(ctx context.Context, ouID, pipelineName, projectName, componentName string) ([]*models.DeploymentResponse, error)
	UpdateDeploymentState(ctx context.Context, ouID, projectName, componentName, environment string, state gen.ReleaseBindingSpecState) error
	IsDeploymentInProgress(ctx context.Context, ouID, componentName, environment string) (bool, error)

	// Environment Operations
	CreateEnvironment(ctx context.Context, ouID string, req CreateEnvironmentRequest) (*models.EnvironmentResponse, error)
	GetEnvironment(ctx context.Context, ouID, environmentName string) (*models.EnvironmentResponse, error)
	UpdateEnvironment(ctx context.Context, ouID, environmentName string, req UpdateEnvironmentRequest) (*models.EnvironmentResponse, error)
	DeleteEnvironment(ctx context.Context, ouID, environmentName string) error
	ListEnvironments(ctx context.Context, ouID string) ([]*models.EnvironmentResponse, error)

	// Release Binding Operations
	UpdateReleaseBindingTraitConfigs(ctx context.Context, ouID, componentName, environment string, traitConfigs map[string]interface{}, componentTypeConfigs map[string]interface{}) error
	// EnsureReleaseBindingRuntimeClass idempotently reconciles runtimeClassName on a binding created
	// out-of-band by the build workflow. Writes only when the value differs (see impl).
	EnsureReleaseBindingRuntimeClass(ctx context.Context, ouID, componentName, environment, desiredRuntimeClass string) error
	ReplaceReleaseBindingWorkloadOverrides(ctx context.Context, ouID, componentName, environment string, envOverrides []EnvVar, fileOverrides []FileVar) error

	// Promotion Operations
	PromoteComponent(ctx context.Context, ouID, projectName, componentName, sourceEnvironment, targetEnvironment string, envOverrides []EnvVar, fileOverrides []FileVar, traitEnvConfigs map[string]interface{}, componentTypeConfigs map[string]interface{}) error
	// GetSourceEnvWorkloadOverrides fetches the workload overrides (env vars and file mounts)
	// from the source environment's release binding, converted to client types.
	GetSourceEnvWorkloadOverrides(ctx context.Context, ouID, componentName, sourceEnvironment string) ([]EnvVar, []FileVar, error)

	// Infrastructure Operations
	GetProjectDeploymentPipeline(ctx context.Context, ouID, projectName string) (*models.DeploymentPipelineResponse, error)
	CreateDeploymentPipeline(ctx context.Context, ouID, pipelineName string, displayName *string, description *string, promotionPaths []models.PromotionPath) (*models.DeploymentPipelineResponse, error)
	UpdateDeploymentPipeline(ctx context.Context, ouID, pipelineName string, displayName *string, description *string, promotionPaths []models.PromotionPath) (*models.DeploymentPipelineResponse, error)
	DeleteOrgDeploymentPipeline(ctx context.Context, ouID string, pipelineName string) error
	ListDeploymentPipelines(ctx context.Context, ouID string) ([]*models.DeploymentPipelineResponse, error)
	ListDataPlanes(ctx context.Context) ([]*models.DataPlaneResponse, error)

	// WorkflowRun Operations
	CreateWorkflowRun(ctx context.Context, ouID string, req CreateWorkflowRunRequest) (*WorkflowRunResponse, error)
	GetWorkflowRun(ctx context.Context, ouID, runName string) (*WorkflowRunResponse, error)
	ExpireWorkflowRun(ctx context.Context, ouID, runName string) error

	// Secret Reference Operations
	CreateSecretReference(ctx context.Context, ouID string, req CreateSecretReferenceRequest) (*SecretReferenceInfo, error)
	GetSecretReference(ctx context.Context, ouID, secretRefName string) (*SecretReferenceInfo, error)
	ListSecretReferences(ctx context.Context, ouID string, componentName string) ([]*SecretReferenceInfo, error)
	UpdateSecretReference(ctx context.Context, ouID, secretRefName string, req CreateSecretReferenceRequest) (*SecretReferenceInfo, error)
	DeleteSecretReference(ctx context.Context, ouID, secretRefName string) error

	// Workload Operations
	GetWorkloadSecretRefNames(ctx context.Context, ouID, projectName, componentName string) ([]string, error)

	// Secret Operations (OpenChoreo-managed secret storage; the API stores
	// values in the target plane's secret store and manages the underlying
	// SecretReference internally)
	CreateSecret(ctx context.Context, ouID string, req CreateSecretRequest) (*SecretInfo, error)
	GetSecret(ctx context.Context, ouID, secretName string) (*SecretInfo, error)
	UpdateSecret(ctx context.Context, ouID, secretName string, req UpdateSecretRequest) (*SecretInfo, error)
	DeleteSecret(ctx context.Context, ouID, secretName string) error

	// Git Secret Operations
	CreateGitSecret(ctx context.Context, ouID string, req CreateGitSecretRequest) (*GitSecretInfo, error)
	ListGitSecrets(ctx context.Context, ouID string) ([]*GitSecretInfo, error)
	DeleteGitSecret(ctx context.Context, ouID, secretName string) error

	// Authz Operations
	// EnsureClusterRoleBinding creates a ClusterAuthzRoleBinding binding the given clientID (sub claim)
	// to the named ClusterAuthzRole. Idempotent — succeeds silently if the binding already exists.
	EnsureClusterRoleBinding(ctx context.Context, clientID, roleName string) error
}

type openChoreoClient struct {
	ocClient *gen.ClientWithResponses
	// defaultNamespace is the OpenChoreo namespace all API calls resolve to;
	// see NamespaceFor.
	defaultNamespace string
	// resourceLabels are stamped on every Component and ReleaseBinding write;
	// see Config.ResourceLabels and withResourceLabels.
	resourceLabels map[string]string
}

// withResourceLabels returns labels with every configured resource label set,
// allocating the map only when there is something to add. Every Component
// create and ReleaseBinding write goes through it, so a full-object update of
// a binding the OpenChoreo controller created without them still gains them.
func (c *openChoreoClient) withResourceLabels(labels *map[string]string) *map[string]string {
	if len(c.resourceLabels) == 0 {
		return labels
	}
	if labels == nil {
		labels = &map[string]string{}
	}
	if *labels == nil {
		*labels = make(map[string]string, len(c.resourceLabels))
	}
	maps.Copy(*labels, c.resourceLabels)
	return labels
}

// validateResourceLabels rejects keys and values the API server would refuse,
// so a bad deployment config fails at startup rather than on every write.
func validateResourceLabels(labels map[string]string) error {
	for key, value := range labels {
		if errs := validation.IsQualifiedName(key); len(errs) > 0 {
			return fmt.Errorf("invalid resource label key %q: %s", key, strings.Join(errs, "; "))
		}
		if errs := validation.IsValidLabelValue(value); len(errs) > 0 {
			return fmt.Errorf("invalid value %q for resource label %q: %s", value, key, strings.Join(errs, "; "))
		}
	}
	return nil
}

// NamespaceFor resolves the OpenChoreo namespace an OU's workloads run in.
// The deployment currently runs single-namespace, so every OU maps to the one
// configured default namespace (OPEN_CHOREO_DEFAULT_NAMESPACE). Exposed on the
// interface so other components that address the same namespace (e.g. the
// observability service reading a workload's logs) resolve it identically.
//
// Multi-tenancy TODO: when each org gets its own OpenChoreo namespace, replace
// this with a stable OU ID → OC namespace mapping. Namespace and org handle are
// NOT the same thing — key the mapping on the immutable OU ID, never the org
// handle. The handle is user-editable, and the namespace (plus the env-Thunder
// issuer/JWKS/token URLs derived from it) must stay fixed for an org's lifetime;
// deriving it from a value that can change would break addressing and invalidate
// already-issued tokens on every rename.
func (c *openChoreoClient) NamespaceFor(_ string) string {
	return c.defaultNamespace
}

func NewOpenChoreoClient(cfg *Config) (OpenChoreoClient, error) {
	if cfg.BaseURL == "" {
		return nil, fmt.Errorf("base URL is required")
	}
	if cfg.AuthProvider == nil {
		return nil, fmt.Errorf("auth provider is required")
	}
	if err := validateResourceLabels(cfg.ResourceLabels); err != nil {
		return nil, err
	}

	// Configure retry behavior to handle 401 Unauthorized by invalidating the token
	retryConfig := cfg.RetryConfig
	if retryConfig.RetryOnStatus == nil {
		// Custom retry logic that includes 401 handling + default transient errors
		retryConfig.RetryOnStatus = func(statusCode int) bool {
			// Handle 401 by invalidating cached token and retrying
			if statusCode == http.StatusUnauthorized {
				slog.Info("Received 401 Unauthorized, invalidating cached token")
				cfg.AuthProvider.InvalidateToken()
				return true
			}

			return slices.Contains(requests.TransientHTTPErrorCodes, statusCode)
		}
	}

	// Create the retryable HTTP client with 401 handling
	httpClient := requests.NewRetryableHTTPClient(&http.Client{}, retryConfig)

	// Create auth request editor
	authEditor := func(ctx context.Context, req *http.Request) error {
		token, err := cfg.AuthProvider.GetToken(ctx)
		if err != nil {
			return fmt.Errorf("failed to get auth token: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		// Use the new OpenAPI handlers instead of legacy handlers
		req.Header.Set("X-Use-OpenAPI", "true")
		return nil
	}

	// Propagate the resolved org so OpenChoreo can attribute the call to the
	// organization being operated on. Absent on contexts that don't originate
	// from an authenticated API request (e.g. background reconcilers).
	orgEditor := func(ctx context.Context, req *http.Request) error {
		if org, ok := orgctx.GetResolvedOrg(ctx); ok && org.OUID != "" {
			req.Header.Set(HeaderImpersonateOrg, org.OUID)
		}
		return nil
	}

	// Create the generated OpenAPI client with retryable HTTP client and auth
	ocClient, err := gen.NewClientWithResponses(
		cfg.BaseURL,
		gen.WithHTTPClient(httpClient),
		gen.WithRequestEditorFn(authEditor),
		gen.WithRequestEditorFn(orgEditor),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create OpenChoreo client: %w", err)
	}

	return &openChoreoClient{
		ocClient:         ocClient,
		defaultNamespace: cfg.DefaultNamespace,
		resourceLabels:   maps.Clone(cfg.ResourceLabels),
	}, nil
}
