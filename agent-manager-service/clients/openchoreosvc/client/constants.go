//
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
//

package client

import (
	"context"

	"github.com/wso2/agent-manager/agent-manager-service/models"
)

// -----------------------------------------------------------------------------
// Trait types
// -----------------------------------------------------------------------------

const (
	TraitOTELInstrumentation          TraitType = "python-otel-instrumentation-trait"
	TraitEnvInjection                 TraitType = "instrumentation-trait-env-injection"
	TraitBallerinaOTELInstrumentation TraitType = "ballerina-otel-instrumentation-trait"
	TraitAPIManagement                TraitType = "api-configuration"
	TraitA2AGatewayRoute              TraitType = "a2a-gateway-route"
	TraitAutoscaling                  TraitType = "horizontal-pod-autoscaler"
)

// -----------------------------------------------------------------------------
// Provisioning types
// -----------------------------------------------------------------------------

const (
	ProvisioningInternal ProvisioningType = "internal"
	ProvisioningExternal ProvisioningType = "external"
)

// -----------------------------------------------------------------------------
// Component type identifiers
// -----------------------------------------------------------------------------
type ComponentType string

// DefaultProjectTypeName is the (Cluster)ProjectType every project created by
// agent-manager references. OpenChoreo 1.2.0+ requires spec.type.
//
// The reference is deliberately to the NAMESPACED ProjectType rather than the
// cluster-scoped ClusterProjectType: a cluster-wide type is shared by every
// tenant in the cluster, which is not acceptable in a multi-tenant deployment.
// Each organization's namespace carries its own ProjectType of this name.
const DefaultProjectTypeName = "default"

const (
	ComponentTypeInternalAgentAPI ComponentType = "proxy/agent-api"
	ComponentTypeExternalAgentAPI ComponentType = "proxy/external-agent-api"
)

// -----------------------------------------------------------------------------
// Build types
// -----------------------------------------------------------------------------

const (
	BuildTypeDocker    = "docker"
	BuildTypeBuildpack = "buildpack"
)

// -----------------------------------------------------------------------------
// Workflow names
// -----------------------------------------------------------------------------

const (
	WorkflowNameGoogleCloudBuildpacks = "amp-google-cloud-buildpacks"
	WorkflowNameBallerinaBuilpack     = "amp-ballerina-buildpack"
	WorkflowNameDocker                = "amp-docker"
)

// -----------------------------------------------------------------------------
// Buildpack environment variable names
// Reference: https://cloud.google.com/docs/buildpacks/set-environment-variables
// -----------------------------------------------------------------------------

const (
	BuildEnvGoogleEntrypoint = "GOOGLE_ENTRYPOINT"
)

// -----------------------------------------------------------------------------
// Schema types
// -----------------------------------------------------------------------------

const (
	SchemaTypeOpenAPI = "OPENAPI"
)

// -----------------------------------------------------------------------------
// OTEL instrumentation image
// -----------------------------------------------------------------------------

const (
	InstrumentationImageRegistry = "ghcr.io/wso2"
	InstrumentationImageName     = "amp-python-instrumentation-provider"

	// DefaultInstrumentationImageRepository is the fallback used when the
	// instrumentation catalog carries no entry for the requested version.
	DefaultInstrumentationImageRepository = InstrumentationImageRegistry + "/" + InstrumentationImageName
)

// -----------------------------------------------------------------------------
// Trace attribute keys
// -----------------------------------------------------------------------------

const (
	TraceAttributeKeyEnvironment = "openchoreo.dev/environment-uid"
	TraceAttributeKeyComponent   = "openchoreo.dev/component-uid"
)

// -----------------------------------------------------------------------------
// System environment variable names for docker-based agents
// -----------------------------------------------------------------------------

const (
	EnvVarOTELEndpoint = "AMP_OTEL_ENDPOINT"
	EnvVarAgentAPIKey  = "AMP_AGENT_API_KEY"
	// Ballerina reads the OTEL endpoint and agent API key as Ballerina config
	// variables, so the env-injection trait injects them under these names instead.
	BalConfigVarOTELEndpoint = "BAL_CONFIG_VAR_BALLERINAX_AMP_OTELENDPOINT"
	BalConfigVarAgentAPIKey  = "BAL_CONFIG_VAR_BALLERINAX_AMP_APIKEY"

	// AgentID (per-environment Thunder OAuth2 identity) credentials injected into
	// internal agents' pods. The client secret is delivered via a SecretKeyRef into
	// the SecretReference-backed Kubernetes Secret — never as a literal value.
	EnvVarAgentIDClientID      = "AMP_AGENTID_CLIENT_ID"
	EnvVarAgentIDClientSecret  = "AMP_AGENTID_CLIENT_SECRET" //nolint:gosec // env var NAME, not a credential value
	EnvVarAgentIDTokenEndpoint = "AMP_AGENTID_TOKEN_ENDPOINT"
	EnvVarAgentIDScopes        = "AMP_AGENTID_SCOPES"
)

// SystemInjectedEnvVars is a set of environment variable names that are automatically
// injected by the system and should be filtered out from user-facing configuration APIs
var SystemInjectedEnvVars = map[string]struct{}{
	EnvVarOTELEndpoint:         {},
	EnvVarAgentAPIKey:          {},
	BalConfigVarOTELEndpoint:   {},
	BalConfigVarAgentAPIKey:    {},
	EnvVarAgentIDClientID:      {},
	EnvVarAgentIDClientSecret:  {},
	EnvVarAgentIDTokenEndpoint: {},
	EnvVarAgentIDScopes:        {},
}

// -----------------------------------------------------------------------------
// Deployment status values
// -----------------------------------------------------------------------------

const (
	DeploymentStatusFailed      = "failed"
	DeploymentStatusNotDeployed = "not-deployed"
	DeploymentStatusInProgress  = "in-progress"
	DeploymentStatusActive      = "active"
	DeploymentStatusSuspended   = "suspended"
)

// resourceKindSandboxWarmPool is the kind of the dataplane resource that owns agent pods.
// Its status carries the replica counts used to tell whether an agent can serve traffic.
const resourceKindSandboxWarmPool = "SandboxWarmPool"

// -----------------------------------------------------------------------------
// Component reconcile-blocking condition reasons
// -----------------------------------------------------------------------------

// componentBlockingReasons are the Ready=False reasons that stop the Component controller before
// it cuts a new ComponentRelease. While one holds, writes to the Component and Workload are
// accepted but never reach a pod — the ReleaseBinding keeps rendering the previous snapshot.
//
// An allow-list, not "any Ready=False": WorkloadNotFound is the normal pre-build state and
// Progressing is healthy, so blocking on those would refuse legitimate deploys. Unknown reasons
// therefore fail open.
var componentBlockingReasons = map[string]struct{}{
	"ComponentTypeNotFound":      {},
	"InvalidConfiguration":       {},
	"ProjectNotFound":            {},
	"DeploymentPipelineNotFound": {},
	"TraitNotFound":              {},
	"WorkflowNotFound":           {},
	"WorkflowNotAllowed":         {},
}

// -----------------------------------------------------------------------------
// OpenChoreo binding status values
// -----------------------------------------------------------------------------

const (
	BindingStatusReady       = "Ready"
	BindingStatusActive      = "Active"
	BindingStatusFailed      = "Failed"
	BindingStatusError       = "Error"
	BindingStatusProgressing = "Progressing"
	BindingStatusPending     = "Pending"
)

// -----------------------------------------------------------------------------
// OpenChoreo resource API version
// -----------------------------------------------------------------------------

const (
	ResourceAPIVersion = "openchoreo.dev/v1alpha1"
)

// -----------------------------------------------------------------------------
// Kubernetes resource kinds
// -----------------------------------------------------------------------------

const (
	ResourceKindProject    = "Project"
	ResourceKindComponent  = "Component"
	ResourceKindHTTPRoute  = "HTTPRoute"
	ResourceKindDeployment = "Deployment"
)

// -----------------------------------------------------------------------------
// OpenChoreo annotation keys
// -----------------------------------------------------------------------------

const (
	AnnotationKeyDisplayName   = "openchoreo.dev/display-name"
	AnnotationKeyDescription   = "openchoreo.dev/description"
	AnnotationKeyIsolationTier = "openchoreo.dev/isolation-tier"
	// AnnotationKeyA2ABasePath is a kind-sourced A2A agent's base path, copied from the kind's build at creation.
	AnnotationKeyA2ABasePath = "openchoreo.dev/a2a-base-path"
)

// / -----------------------------------------------------------------------------
// OpenChoreo label keys
// -----------------------------------------------------------------------------
type LabelKeys string

const (
	// LabelKeyOrgUUID carries the organization's UUID. Unlike the keys below it
	// is not an openchoreo.dev key: it belongs to the platform that provisions
	// the organization, and it is a UUID rather than a name because the systems
	// that consume it key on one. It is stamped onto the cell namespace so usage
	// measured from pod metrics can be attributed to an organization.
	LabelKeyOrgUUID LabelKeys = "cloud.wso2.com/orguuid"

	LabelKeyOrganizationName     LabelKeys = "openchoreo.dev/organization"
	LabelKeyProjectName          LabelKeys = "openchoreo.dev/project"
	LabelKeyComponentName        LabelKeys = "openchoreo.dev/component"
	LabelKeyEnvironmentName      LabelKeys = "openchoreo.dev/environment"
	LabelKeyAgentSubType         LabelKeys = "openchoreo.dev/agent-sub-type"
	LabelKeyAgentLanguage        LabelKeys = "openchoreo.dev/agent-language"
	LabelKeyAgentLanguageVersion LabelKeys = "openchoreo.dev/agent-language-version"
	LabelKeyProvisioningType     LabelKeys = "openchoreo.dev/provisioning-type"
	LabelKeyBuildSource          LabelKeys = "openchoreo.dev/build-source"
	LabelKeyAgentKindName        LabelKeys = "openchoreo.dev/agent-kind-name"
	LabelKeyAgentKindVersion     LabelKeys = "openchoreo.dev/agent-kind-version"
	// LabelKeyBuildTrigger records on a build's WorkflowRun what started it (see BuildTrigger).
	LabelKeyBuildTrigger LabelKeys = "openchoreo.dev/build-trigger"
)

// BuildTrigger is what started a build, stamped onto its WorkflowRun as
// LabelKeyBuildTrigger. Agent Manager starts a build only on create and from
// the build API; it never builds on a git push, so it has no automatic trigger.
type BuildTrigger string

const (
	// BuildTriggerInitial is the build started when the agent is created.
	BuildTriggerInitial BuildTrigger = "initial"
	// BuildTriggerManual is a build started through the build API.
	BuildTriggerManual BuildTrigger = "manual"
)

// CommitResolver returns the commit a build of repository should run, or "" to
// build the branch tip. TriggerBuild calls it with the repository of the same
// read of the component the run is made from, so the commit and the run's
// repository, branch and app path always agree.
type CommitResolver func(ctx context.Context, repository models.Repository) string

const (
	BuildSourceBuildpack = "buildpack"
	BuildSourceDocker    = "docker"
	BuildSourceKind      = "kind"
)

// -----------------------------------------------------------------------------
// Container and endpoint constants
// -----------------------------------------------------------------------------

const (
	MainContainerName        = "main"
	EndpointVisibilityPublic = "Public"
)

// -----------------------------------------------------------------------------
//  Workflow Run Status (from OpenChoreo ComponentWorkflowRun )
// -----------------------------------------------------------------------------

const (
	WorkflowStatusPending   = "Pending"
	WorkflowStatusRunning   = "Running"
	WorkflowStatusSucceeded = "Succeeded"
	WorkflowStatusFailed    = "Failed"
	WorkflowStatusCompleted = "Completed"
)

// Workflow condition types (from WorkflowRun.Status.Conditions)
const (
	WorkflowConditionCompleted = "WorkflowCompleted"
	WorkflowConditionSucceeded = "WorkflowSucceeded"
	WorkflowConditionFailed    = "WorkflowFailed"
	WorkflowConditionRunning   = "WorkflowRunning"
)

// Workflow condition reasons
const (
	WorkflowReasonSucceeded = "WorkflowSucceeded"
)

// -----------------------------------------------------------------------------
// Internal Build Status (for UI representation)
// -----------------------------------------------------------------------------

type BuildStatus string

const (
	BuildStatusInitiated BuildStatus = "BuildInitiated"
	BuildStatusTriggered BuildStatus = "BuildTriggered"
	BuildStatusRunning   BuildStatus = "BuildRunning"
	BuildStatusCompleted BuildStatus = "BuildCompleted"
	BuildStatusSucceeded BuildStatus = "BuildSucceeded"
	BuildStatusFailed    BuildStatus = "BuildFailed"
	WorkloadUpdated      BuildStatus = "WorkloadUpdated"
)

type BuildStepStatus string

const (
	BuildStepStatusPending   BuildStepStatus = "Pending"
	BuildStepStatusRunning   BuildStepStatus = "Running"
	BuildStepStatusSucceeded BuildStepStatus = "Succeeded"
	BuildStepStatusFailed    BuildStepStatus = "Failed"
)

// Build step indices
const (
	StepIndexInitiated = iota
	StepIndexTriggered
	StepIndexRunning
	StepIndexCompleted
	StepIndexWorkloadUpdated
)

// Resource constants
const (
	DefaultCPURequest    = "100m"
	DefaultMemoryRequest = "256Mi"
	DefaultCPULimit      = "100m"
	DefaultMemoryLimit   = "256Mi"
	DefaultReplicaCount  = 1
)

// Ballerina agents need a higher baseline than the schema defaults, so their
// resource requests/limits are pinned at component creation time.
const (
	BallerinaCPURequest    = "250m"
	BallerinaMemoryRequest = "512Mi"
	BallerinaCPULimit      = "250m"
	BallerinaMemoryLimit   = "512Mi"
)

// Resource defaults as variables (for pointer access)
var (
	defaultReplicaCount32  = int32(DefaultReplicaCount)
	DefaultReplicaCountPtr = &defaultReplicaCount32
)

// Autoscaling defaults (must match agent-api.yaml AutoscalingEnvOverrides schema defaults)
var (
	defaultAutoscalingEnabled        = false
	defaultAutoscalingMinReplicas    = int32(2)
	defaultAutoscalingMaxReplicas    = int32(5)
	defaultAutoscalingTargetCPU      = int32(80)
	DefaultAutoscalingEnabledPtr     = &defaultAutoscalingEnabled
	DefaultAutoscalingMinReplicasPtr = &defaultAutoscalingMinReplicas
	DefaultAutoscalingMaxReplicasPtr = &defaultAutoscalingMaxReplicas
	DefaultAutoscalingTargetCPUPtr   = &defaultAutoscalingTargetCPU
)

// defaultListLimit is the default maximum number of items to return per page for OpenChoreo list API calls
var defaultListLimit = 100

// maxListPages bounds the number of pages fetched when paging through an OpenChoreo list API,
// guarding against an unbounded loop if the server keeps returning a next cursor.
const maxListPages = 100

// componentLabelKey is the label OpenChoreo puts on every release binding, naming its component.
const componentLabelKey = "openchoreo.dev/component"

// agentNamesPerBindingQuery is how many agent names one release binding query filters by, so the
// label selector stays well within a URL's length (agent names are at most 63 characters).
const agentNamesPerBindingQuery = 50

// maxConcurrentBindingQueries caps how many of those queries run at once.
const maxConcurrentBindingQueries = 4
