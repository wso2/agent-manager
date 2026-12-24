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

package utils

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
	"k8s.io/apimachinery/pkg/api/resource"
)

// capitalize returns a string with the first letter capitalized
func capitalize(s string) string {
	if len(s) == 0 {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

type agentPayload struct {
	name           string
	displayName    string
	provisioning   spec.Provisioning
	agentType      *spec.AgentType
	build          *spec.Build
	configuration  *spec.Configurations
	inputInterface *spec.InputInterface
}

func ValidateAgentBasicInfoUpdatePayload(payload spec.UpdateAgentBasicInfoRequest) error {
	if err := ValidateResourceDisplayName(payload.DisplayName, "agent"); err != nil {
		return err
	}
	if payload.Labels != nil {
		if err := ValidateLabels(*payload.Labels); err != nil {
			return err
		}
	}
	return nil
}

func ValidateAgentBuildParametersUpdatePayload(payload spec.UpdateAgentBuildParametersRequest) error {
	// Validate agent provisioning
	if payload.Provisioning.Type != string(InternalAgent) {
		return fmt.Errorf("provisioning type must be internal")
	}
	if payload.AgentType.Type != string(AgentTypeAPI) {
		return fmt.Errorf("unsupported agent type: %s", payload.AgentType.Type)
	}
	// Validate repository details
	if err := validateRepoDetails(payload.Provisioning.Repository); err != nil {
		if IsValidationError(err) != nil {
			return err
		}
		return NewValidationError(
			"Invalid repository configuration",
			fmt.Sprintf("invalid repository details: %s", err.Error()),
		)
	}
	if err := validateInternalAgentPayload(
		agentPayload{
			provisioning:   payload.Provisioning,
			agentType:      &payload.AgentType,
			build:          &payload.Build,
			inputInterface: &payload.InputInterface,
		},
	); err != nil {
		return err
	}
	if err := validateHealthChecks(payload.HealthChecks); err != nil {
		return err
	}
	if err := validateImageScan(payload.ImageScan); err != nil {
		return err
	}

	return nil
}

func ValidateAgentResourceConfigsPayload(payload spec.UpdateAgentResourceConfigsRequest, limits config.ResourceLimitsConfig) error {
	// Check if autoscaling is enabled
	autoscalingEnabled := payload.AutoScaling.Enabled != nil && *payload.AutoScaling.Enabled

	// Validate autoscaling config
	if err := validateAutoScalingConfig(&payload.AutoScaling, limits.MaxReplicas); err != nil {
		return err
	}

	// Validate replicas only when autoscaling is disabled (static scaling)
	// When autoscaling is enabled, HPA manages replicas between minReplicas and maxReplicas
	if !autoscalingEnabled {
		if payload.Replicas < 0 || payload.Replicas > int32(limits.MaxReplicas) {
			return fmt.Errorf("replicas must be between 0 and %d", limits.MaxReplicas)
		}
	}

	// Validate resources
	if payload.Resources.Requests != nil {
		if err := validateResourceValue(payload.Resources.Requests.Cpu, "CPU request"); err != nil {
			return err
		}
		if err := validateResourceValue(payload.Resources.Requests.Memory, "memory request"); err != nil {
			return err
		}
		if err := validateResourceMaxCPU(payload.Resources.Requests.Cpu, limits.MaxCPU, "CPU request"); err != nil {
			return err
		}
		if err := validateResourceMaxMemory(payload.Resources.Requests.Memory, limits.MaxMemory, "memory request"); err != nil {
			return err
		}
	}
	if payload.Resources.Limits != nil {
		if err := validateResourceValue(payload.Resources.Limits.Cpu, "CPU limit"); err != nil {
			return err
		}
		if err := validateResourceValue(payload.Resources.Limits.Memory, "memory limit"); err != nil {
			return err
		}
		if err := validateResourceMaxCPU(payload.Resources.Limits.Cpu, limits.MaxCPU, "CPU limit"); err != nil {
			return err
		}
		if err := validateResourceMaxMemory(payload.Resources.Limits.Memory, limits.MaxMemory, "memory limit"); err != nil {
			return err
		}
	}

	return nil
}

func validateAutoScalingConfig(cfg *spec.AutoScalingConfig, maxReplicas int) error {
	if cfg == nil {
		return nil
	}

	// enabled is required when autoscaling config is provided
	if cfg.Enabled == nil {
		return fmt.Errorf("autoscaling enabled field is required when updating autoscaling configuration")
	}

	// When autoscaling is enabled, minReplicas and maxReplicas are required
	if *cfg.Enabled {
		if cfg.MinReplicas == nil {
			return fmt.Errorf("autoscaling minReplicas is required when autoscaling is enabled")
		}
		if cfg.MaxReplicas == nil {
			return fmt.Errorf("autoscaling maxReplicas is required when autoscaling is enabled")
		}
	}

	// Validate minReplicas if provided
	if cfg.MinReplicas != nil {
		if *cfg.MinReplicas < 1 {
			return fmt.Errorf("autoscaling minReplicas must be at least 1")
		}
	}

	// Validate maxReplicas if provided
	if cfg.MaxReplicas != nil {
		if *cfg.MaxReplicas < 1 {
			return fmt.Errorf("autoscaling maxReplicas must be at least 1")
		}
		if *cfg.MaxReplicas > int32(maxReplicas) {
			return fmt.Errorf("autoscaling maxReplicas must not exceed %d", maxReplicas)
		}
	}

	// Validate maxReplicas >= minReplicas when both are provided
	if cfg.MinReplicas != nil && cfg.MaxReplicas != nil {
		if *cfg.MaxReplicas < *cfg.MinReplicas {
			return fmt.Errorf("autoscaling maxReplicas (%d) must be greater than or equal to minReplicas (%d)", *cfg.MaxReplicas, *cfg.MinReplicas)
		}
	}

	return nil
}

func validateResourceValue(value *string, fieldName string) error {
	if value == nil || *value == "" {
		return nil // Optional field
	}

	// Validate Kubernetes resource-quantity format
	// Supports formats like: "500m", "2Gi", "1", "0.5", "256Mi", etc.
	resourceQuantityPattern := `^([0-9]+(\.[0-9]+)?)(m|Ki|Mi|Gi|Ti|Pi|Ei)?$`
	matched, err := regexp.MatchString(resourceQuantityPattern, *value)
	if err != nil {
		return fmt.Errorf("error validating %s: %w", fieldName, err)
	}
	if !matched {
		return fmt.Errorf("%s has invalid format '%s': must be a valid Kubernetes resource quantity (e.g., '500m', '2Gi', '1', '256Mi')", fieldName, *value)
	}

	return nil
}

func validateResourceMaxCPU(value *string, maxCPU string, fieldName string) error {
	if value == nil || *value == "" {
		return nil
	}
	submitted, err := resource.ParseQuantity(*value)
	if err != nil {
		return fmt.Errorf("%s has invalid format %q: %w", fieldName, *value, err)
	}
	max, err := resource.ParseQuantity(maxCPU)
	if err != nil {
		return fmt.Errorf("invalid server-side max CPU config %q: %w", maxCPU, err)
	}
	if submitted.Cmp(max) > 0 {
		return fmt.Errorf("%s %q exceeds the maximum allowed value of %s", fieldName, *value, maxCPU)
	}
	return nil
}

func validateResourceMaxMemory(value *string, maxMemory string, fieldName string) error {
	if value == nil || *value == "" {
		return nil
	}
	submitted, err := resource.ParseQuantity(*value)
	if err != nil {
		return fmt.Errorf("%s has invalid format %q: %w", fieldName, *value, err)
	}
	max, err := resource.ParseQuantity(maxMemory)
	if err != nil {
		return fmt.Errorf("invalid server-side max memory config %q: %w", maxMemory, err)
	}
	if submitted.Cmp(max) > 0 {
		return fmt.Errorf("%s %q exceeds the maximum allowed value of %s", fieldName, *value, maxMemory)
	}
	return nil
}

// ValidateResourceRequestsWithinLimits ensures that once `requested` is merged onto
// `current` (a partial update falls back to the agent's current effective value for
// whichever side it didn't touch — the same fallback the ComponentType template
// applies at render time), CPU/memory requests never exceed limits. Kubernetes
// rejects a requests>limits pod spec at admission time, and that failure happens deep
// in the sandbox/deployment controller — invisible to this API — so it must be caught
// here, before anything is written to OpenChoreo.
func ValidateResourceRequestsWithinLimits(requested spec.ResourceConfig, current *spec.ResourceConfig) error {
	var currentRequests *spec.ResourceRequests
	var currentLimits *spec.ResourceLimits
	if current != nil {
		currentRequests = current.Requests
		currentLimits = current.Limits
	}

	cpuRequest := effectiveResourceField(requestCPU(requested.Requests), requestCPU(currentRequests))
	memRequest := effectiveResourceField(requestMemory(requested.Requests), requestMemory(currentRequests))
	cpuLimit := effectiveResourceField(limitCPU(requested.Limits), limitCPU(currentLimits))
	memLimit := effectiveResourceField(limitMemory(requested.Limits), limitMemory(currentLimits))

	if err := ValidateRequestWithinLimit(cpuRequest, cpuLimit, "CPU"); err != nil {
		return err
	}
	if err := ValidateRequestWithinLimit(memRequest, memLimit, "memory"); err != nil {
		return err
	}
	return nil
}

func requestCPU(r *spec.ResourceRequests) *string {
	if r == nil {
		return nil
	}
	return r.Cpu
}

func requestMemory(r *spec.ResourceRequests) *string {
	if r == nil {
		return nil
	}
	return r.Memory
}

func limitCPU(l *spec.ResourceLimits) *string {
	if l == nil {
		return nil
	}
	return l.Cpu
}

func limitMemory(l *spec.ResourceLimits) *string {
	if l == nil {
		return nil
	}
	return l.Memory
}

// effectiveResourceField returns the requested value if set, else the current value.
func effectiveResourceField(requested, current *string) string {
	if v := StrPointerAsStr(requested, ""); v != "" {
		return v
	}
	return StrPointerAsStr(current, "")
}

// ValidateRequestWithinLimit rejects a request quantity that exceeds its limit.
// Either side may be empty (unresolved), in which case there is nothing to compare;
// rendering falls back to the ComponentType/component baseline for that side.
func ValidateRequestWithinLimit(request, limit, fieldName string) error {
	if request == "" || limit == "" {
		return nil
	}
	requestQty, err := resource.ParseQuantity(request)
	if err != nil {
		return fmt.Errorf("%w: %s request has invalid format %q: %w", ErrInvalidInput, fieldName, request, err)
	}
	limitQty, err := resource.ParseQuantity(limit)
	if err != nil {
		return fmt.Errorf("%w: %s limit has invalid format %q: %w", ErrInvalidInput, fieldName, limit, err)
	}
	if requestQty.Cmp(limitQty) > 0 {
		return fmt.Errorf("%w: %s request (%s) must be less than or equal to %s limit (%s)",
			ErrInvalidInput, fieldName, request, fieldName, limit)
	}
	return nil
}

func ValidateProjectUpdatePayload(payload spec.UpdateProjectRequest) error {
	if err := ValidateResourceDisplayName(payload.DisplayName, "project"); err != nil {
		return err
	}

	if payload.DeploymentPipeline == "" {
		return fmt.Errorf("deployment pipeline cannot be empty")
	}
	return nil
}

func ValidateAgentCreatePayload(payload spec.CreateAgentRequest) error {
	if payload.Labels != nil {
		if err := ValidateLabels(*payload.Labels); err != nil {
			return err
		}
	}
	// Only an agent built from source runs health checks of its own choosing. The platform
	// does not run an external agent, and a catalog agent runs the checks of its version's
	// build, so health checks sent for either would be dropped without effect.
	if payload.HealthChecks != nil &&
		(payload.Provisioning.Type != string(InternalAgent) || payload.Provisioning.AgentKind != nil) {
		return NewValidationErrorf(
			"Health checks can only be set for agents built from source",
			"healthChecks is only allowed for internal agents built from a repository",
		)
	}
	if err := validateHealthChecks(payload.HealthChecks); err != nil {
		return err
	}
	return validateAgentPayload(agentPayload{
		name:           payload.Name,
		displayName:    payload.DisplayName,
		provisioning:   payload.Provisioning,
		agentType:      payload.AgentType,
		build:          payload.Build,
		configuration:  payload.Configurations,
		inputInterface: payload.InputInterface,
	})
}

func validateAgentPayload(payload agentPayload) error {
	// Validate agent name
	if err := ValidateResourceName(payload.name, "agent"); err != nil {
		return err
	}
	if err := ValidateResourceDisplayName(payload.displayName, "agent"); err != nil {
		return err
	}
	// Validate agent provisioning
	if err := validateAgentProvisioning(payload.provisioning); err != nil {
		return err
	}
	// File mounts on the create payload (under .configuration.Files) — guard size /
	// key shape / dedup early so a bad request fails before we touch OpenChoreo.
	if payload.configuration != nil {
		if err := ValidateFileMounts(payload.configuration.Files); err != nil {
			return fmt.Errorf("invalid file mounts: %w", err)
		}
		if err := validateEnvironmentVariables(payload.configuration.Env); err != nil {
			return fmt.Errorf("invalid environment variables: %w", err)
		}
	}
	// For kind-sourced agents, agentType/build/inputInterface are enriched from the kind —
	// skip only those validations; all other checks (e.g. env-var keys) still apply.
	if payload.provisioning.AgentKind == nil {
		// For all non-kind agents (source and external), agentType is required.
		if payload.agentType == nil {
			return NewValidationError(
				"Agent type is required",
				"agentType is required",
			)
		}
		if err := validateAgentType(*payload.agentType); err != nil {
			return err
		}
		// Additional validations for internal agents
		if payload.provisioning.Type == string(InternalAgent) {
			if err := validateInternalAgentPayload(payload); err != nil {
				return err
			}
		}
	}

	return nil
}

// validateBuildConfiguration validates the build configuration (buildpack or docker)
func validateBuildConfiguration(build *spec.Build) error {
	if build == nil {
		return NewValidationError(
			"Build configuration is required for internal agents",
			"build is required for internal agents",
		)
	}

	// Validate based on build type
	if build.BuildpackBuild != nil {
		// Validate buildpack language configuration
		buildpackConfig := build.BuildpackBuild.Buildpack
		if err := validateLanguage(buildpackConfig.Language, buildpackConfig.LanguageVersion); err != nil {
			if ve := IsValidationError(err); ve != nil {
				return ve
			}
			return NewValidationError(
				"Invalid language configuration",
				fmt.Sprintf("invalid language: %s", err.Error()),
			)
		}

		// runCommand is required for all languages except Ballerina
		if buildpackConfig.Language != string(LanguageBallerina) {
			if buildpackConfig.RunCommand == nil || *buildpackConfig.RunCommand == "" {
				return NewValidationErrorf(
					"Run command is required for the selected language",
					"runCommand is required for %s buildpack", buildpackConfig.Language,
				)
			}
		}
	} else if build.DockerBuild != nil {
		// Validate docker configuration
		dockerConfig := build.DockerBuild.Docker
		if err := validateSafePath(
			dockerConfig.DockerfilePath,
			"dockerfilePath",
			"Please provide a valid Dockerfile path starting with /",
		); err != nil {
			return err
		}
	} else {
		return NewValidationError(
			"Please specify either a buildpack or Docker configuration",
			"build must specify either buildpack or docker configuration",
		)
	}

	return nil
}

// validateInternalAgentPayload performs validations specific to internal agents from source (non-kind).
func validateInternalAgentPayload(payload agentPayload) error {
	if payload.agentType == nil {
		return NewValidationError(
			"Agent type is required for internal agents",
			"agentType is required for internal agents",
		)
	}
	// Validate Agent Type
	if err := validateAgentSubType(*payload.agentType); err != nil {
		// If already a ValidationError, return as-is to preserve user-friendly message
		if IsValidationError(err) != nil {
			return err
		}
		return NewValidationError(
			"Invalid agent subtype configuration",
			fmt.Sprintf("invalid agent subtype: %s", err.Error()),
		)
	}
	// Validate API input interface for API agents
	if payload.agentType.Type == string(AgentTypeAPI) {
		if err := validateInputInterface(*payload.agentType, payload.inputInterface); err != nil {
			// If already a ValidationError, return as-is to preserve user-friendly message
			if IsValidationError(err) != nil {
				return err
			}
			return NewValidationError(
				"Invalid input interface configuration",
				fmt.Sprintf("invalid inputInterface: %s", err.Error()),
			)
		}
	}

	// Validate build configuration
	if err := validateBuildConfiguration(payload.build); err != nil {
		// If already a ValidationError, return as-is to preserve user-friendly message
		if IsValidationError(err) != nil {
			return err
		}
		return NewValidationError(
			"Invalid build configuration",
			fmt.Sprintf("invalid build configuration: %s", err.Error()),
		)
	}

	// Validate environment variables if present
	if payload.configuration != nil && len(payload.configuration.Env) > 0 {
		if err := validateEnvironmentVariables(payload.configuration.Env); err != nil {
			// If already a ValidationError, return as-is to preserve user-friendly message
			if IsValidationError(err) != nil {
				return err
			}
			return NewValidationError(
				"Invalid environment variable configuration",
				fmt.Sprintf("invalid environment variables: %s", err.Error()),
			)
		}
	}

	return nil
}

func validateAgentType(agentType spec.AgentType) error {
	if agentType.Type != string(AgentTypeAPI) && agentType.Type != string(AgentTypeExternalAPI) {
		return fmt.Errorf("unsupported agent type: %s", agentType.Type)
	}
	return nil
}

func validateAgentSubType(agentType spec.AgentType) error {
	if agentType.SubType == nil {
		return NewValidationError(
			"Please select an agent subtype",
			"agent subtype is required",
		)
	}
	if agentType.Type != string(AgentTypeAPI) {
		return NewValidationErrorf(
			"The selected agent type is not supported",
			"unsupported agent type: %s", agentType.Type,
		)
	}
	// Validate subtype for API agent type
	subType := StrPointerAsStr(agentType.SubType, "")
	if subType != string(AgentSubTypeChatAPI) &&
		subType != string(AgentSubTypeCustomAPI) &&
		subType != string(AgentSubTypeA2A) {
		return NewValidationErrorf(
			"The selected agent subtype is not supported for this agent type",
			"unsupported agent subtype for type %s: %s", agentType.Type, subType,
		)
	}

	return nil
}

func validateAgentProvisioning(provisioning spec.Provisioning) error {
	if provisioning.Type != string(InternalAgent) && provisioning.Type != string(ExternalAgent) {
		return NewValidationError(
			"Provisioning type must be either 'internal' or 'external'",
			"provisioning type must be either 'internal' or 'external'",
		)
	}
	if provisioning.Type == string(InternalAgent) {
		hasRepo := provisioning.Repository != nil
		hasKind := provisioning.AgentKind != nil
		if hasRepo && hasKind {
			return NewValidationError(
				"Specify either a repository or an agentKind, not both",
				"provisioning.repository and provisioning.agentKind are mutually exclusive",
			)
		}
		if !hasRepo && !hasKind {
			return NewValidationError(
				"Internal agents require either a repository or an agentKind",
				"provisioning.repository or provisioning.agentKind is required for internal agents",
			)
		}
		if hasRepo {
			// Validate repository details for source-based internal agents
			if err := validateRepoDetails(provisioning.Repository); err != nil {
				if IsValidationError(err) != nil {
					return err
				}
				return NewValidationError(
					"Invalid repository configuration",
					fmt.Sprintf("invalid repository details: %s", err.Error()),
				)
			}
		}
		if hasKind {
			if provisioning.AgentKind.Name == "" {
				return NewValidationError(
					"Agent kind name is required",
					"provisioning.agentKind.name cannot be empty",
				)
			}
			if provisioning.AgentKind.Version == "" {
				return NewValidationError(
					"Agent kind version is required",
					"provisioning.agentKind.version cannot be empty",
				)
			}
		}
	}
	return nil
}

func ValidateResourceDisplayName(displayName string, resourceType string) error {
	if displayName == "" {
		return fmt.Errorf("%s display name cannot be empty", capitalize(resourceType))
	}
	return nil
}

// validates that a resource name follows RFC 1035 DNS label standards
func ValidateResourceName(name string, resourceType string) error {
	rt := capitalize(resourceType)
	if name == "" {
		return fmt.Errorf("%s name cannot be empty", rt)
	}

	// Check length
	if len(name) > MaxResourceNameLength {
		return fmt.Errorf("%s name must be at most %d characters, got %d", rt, MaxResourceNameLength, len(name))
	}

	// Check if name contains only lowercase alphanumeric characters or '-'
	validChars := regexp.MustCompile(`^[a-z0-9-]+$`)
	if !validChars.MatchString(name) {
		return fmt.Errorf("%s name must contain only lowercase alphanumeric characters or '-'", rt)
	}

	// Check if name starts with an alphabetic character
	if !regexp.MustCompile(`^[a-z]`).MatchString(name) {
		return fmt.Errorf("%s name must start with an alphabetic character", rt)
	}

	// Check if name ends with an alphanumeric character
	if !regexp.MustCompile(`[a-z0-9]$`).MatchString(name) {
		return fmt.Errorf("%s name must end with an alphanumeric character", rt)
	}
	return nil
}

// ValidateCreateGitSecretRequest validates the CreateGitSecretRequest body
func ValidateCreateGitSecretRequest(req *spec.CreateGitSecretRequest) error {
	// Validate name using existing resource name validation
	if err := ValidateResourceName(req.Name, "git secret"); err != nil {
		return err
	}

	// Validate type
	if req.Type != GitSecretTypeBasicAuth {
		return fmt.Errorf("git secret type must be '%s'", GitSecretTypeBasicAuth)
	}

	// Validate credentials - username and password are required for basic-auth
	if req.Credentials.Username == "" {
		return fmt.Errorf("username is required for basic-auth type")
	}

	if req.Credentials.Password == "" {
		return fmt.Errorf("password is required for basic-auth type")
	}

	return nil
}

// safePathRe restricts the caller-supplied paths on an agent to a conservative
// POSIX subset. Most of them (application path, Dockerfile path, OpenAPI schema
// path) become directory and file arguments inside the build container; the
// endpoint base path lands in the Workload CR and in gateway routing. Nothing
// outside this set has a legitimate use in either place.
var safePathRe = regexp.MustCompile(`^/[A-Za-z0-9._\-/]*$`)

// validateSafePath checks one absolute path against safePathRe. userMessage is
// what the API caller sees; field names the payload field in the technical
// reason. Mirrors the file-mount mountPath rules (see fileMountPathRe).
func validateSafePath(path, field, userMessage string) error {
	if path == "" {
		return NewValidationErrorf(userMessage, "%s is required", field)
	}
	if len(path) > MaxSafePathLength {
		return NewValidationErrorf(userMessage, "%s is longer than %d characters", field, MaxSafePathLength)
	}
	if !safePathRe.MatchString(path) {
		return NewValidationErrorf(
			userMessage,
			"%s must be an absolute path containing only letters, digits, '.', '_', '-' and '/'",
			field,
		)
	}
	if strings.Contains(path, "..") {
		return NewValidationErrorf(userMessage, "%s must not contain '..' segments", field)
	}
	return nil
}

// validateRepoDetails checks that a RepositoryConfig contains a valid URL,
// branch, and app path for internal agent provisioning. GitHub URLs are
// validated via ParseGitHubURL; other HTTPS hosts with a proper registered
// domain are accepted via gitRepoURLRe and per-segment identifier checks,
// supporting GitLab group-namespaced paths at arbitrary nesting depth.
func validateRepoDetails(repo *spec.RepositoryConfig) error {
	if repo == nil {
		return NewValidationError(
			"Repository details are required for internal agents",
			"repository details are required for internal agents",
		)
	}
	if repo.Url == "" {
		return NewValidationError(
			"Please provide a repository URL",
			"repository URL cannot be empty",
		)
	}
	if len(repo.Url) > MaxRepositoryURLLength {
		return NewValidationErrorf(
			"The repository URL is too long",
			"repository URL is longer than %d characters", MaxRepositoryURLLength,
		)
	}
	if strings.HasPrefix(repo.Url, "https://github.com/") {
		// GitHub: exactly owner/repo — use the existing narrow parser.
		owner, repoName := ParseGitHubURL(repo.Url)
		if owner == "" || repoName == "" {
			return NewValidationError(
				"Invalid repository URL format. Please use: https://github.com/owner/repo",
				"invalid GitHub repository format (expected: https://github.com/owner/repo)",
			)
		}
		if !isValidGitHubIdentifier(owner) || !isValidGitHubIdentifier(repoName) {
			return NewValidationError(
				"Invalid repository URL. Please use: https://github.com/owner/repo",
				"repository owner and name may contain only letters, digits, '.', '_' and '-'",
			)
		}
	} else if gitRepoURLRe.MatchString(repo.Url) {
		// Non-GitHub HTTPS Git host (GitLab, Bitbucket, self-hosted, etc.).
		// Path may be deep: host/group/subgroup/.../repo — validate every segment.
		//
		// Reject cluster-internal hostnames. The regex accepts any name with a TLD
		// (e.g. *.svc.cluster.local), so we enforce a suffix denylist here as
		// defence-in-depth against a build pod being redirected to an internal service.
		host := strings.TrimPrefix(repo.Url, "https://")
		if slashIdx := strings.Index(host, "/"); slashIdx > 0 {
			host = host[:slashIdx]
		}
		if colonIdx := strings.LastIndex(host, ":"); colonIdx > 0 {
			host = host[:colonIdx]
		}
		for _, suffix := range []string{".svc.cluster.local", ".cluster.local", ".local", ".internal"} {
			if strings.HasSuffix(host, suffix) {
				return NewValidationError(
					"Cluster-internal hostnames are not supported. Use an externally-reachable Git hosting service (e.g. GitHub, GitLab, Bitbucket)",
					"repository hostname must not be a cluster-internal address",
				)
			}
		}
		segments := gitURLPathSegments(repo.Url)
		if len(segments) < 2 {
			return NewValidationError(
				"Invalid repository URL. The path must contain at least owner/group and repository name",
				"repository URL path must have at least two segments",
			)
		}
		for _, seg := range segments {
			if !isValidGitHubIdentifier(seg) {
				return NewValidationError(
					"Invalid repository URL. Path segments may only contain letters, digits, '.', '_' and '-'",
					"repository path segments may contain only letters, digits, '.', '_' and '-'",
				)
			}
		}
	} else {
		return NewValidationError(
			"Only HTTPS repositories are supported. For GitHub use https://github.com/owner/repo; for other Git providers use https://hostname/path/to/repo",
			"repository URL must use HTTPS with a valid domain (not localhost or an IP address)",
		)
	}
	if repo.Branch == "" {
		return NewValidationError(
			"Please specify a branch for the repository",
			"repository branch cannot be empty",
		)
	}
	if !isValidGitHubBranch(repo.Branch) {
		return NewValidationError(
			"Invalid branch name. Use letters, digits and '.', '_', '-', '@', '+', '/'",
			"repository branch is not a valid git ref name",
		)
	}
	if err := validateSafePath(
		repo.AppPath,
		"repository appPath",
		"Please provide a valid application path starting with /",
	); err != nil {
		return err
	}
	// If secretRef field is present (private repo), it must not be empty
	if repo.SecretRef.Get() != nil && *repo.SecretRef.Get() == "" {
		return NewValidationError(
			"Please select a git secret for private repository authentication",
			"secretRef cannot be empty when specified (private repository requires a git secret)",
		)
	}
	return nil
}

// ValidateInputInterface validates the inputInterface field in CreateAgentRequest
func validateInputInterface(agentType spec.AgentType, inputInterface *spec.InputInterface) error {
	if inputInterface == nil {
		return NewValidationError(
			"Input interface configuration is required for internal agents",
			"inputInterface is required for internal agents",
		)
	}
	if inputInterface.Type != string(InputInterfaceTypeHTTP) {
		return NewValidationErrorf(
			"The selected input interface type is not supported",
			"unsupported inputInterface type: %s", inputInterface.Type,
		)
	}
	// The base path is rendered into the Workload CR and into gateway routing, so
	// it is checked whenever it is set, not only for the sub-type that requires it.
	if basePath := StrPointerAsStr(inputInterface.BasePath, ""); basePath != "" {
		if err := validateSafePath(
			basePath,
			"inputInterface.basePath",
			"Please provide a valid base path starting with /",
		); err != nil {
			return err
		}
	}
	subType := StrPointerAsStr(agentType.SubType, "")
	if IsA2AAgentSubType(subType) {
		if err := validateA2ABasePath(StrPointerAsStr(inputInterface.BasePath, "")); err != nil {
			return err
		}
		return validateInputInterfacePort(inputInterface.Port)
	}
	if subType == string(AgentSubTypeCustomAPI) {
		if inputInterface.Schema == nil {
			return NewValidationError(
				"Please provide a valid schema path starting with /",
				"inputInterface.schema.path is required and must start with /",
			)
		}
		// The schema path is resolved against the checked-out source tree in the
		// build container, so it gets the same treatment as the other build paths.
		if err := validateSafePath(
			StrPointerAsStr(inputInterface.Schema.Path, ""),
			"inputInterface.schema.path",
			"Please provide a valid schema path starting with /",
		); err != nil {
			return err
		}
		if err := validateInputInterfacePort(inputInterface.Port); err != nil {
			return err
		}
		if StrPointerAsStr(inputInterface.BasePath, "") == "" {
			return NewValidationError(
				"Base path is required for custom API agents",
				"inputInterface.basePath is required",
			)
		}
	}

	return nil
}

// validateA2ABasePath refuses a base path the gateway would refuse as an A2A route prefix: it must be canonical,
// since Envoy matches the normalized request path.
func validateA2ABasePath(basePath string) error {
	if basePath == "" || path.Clean(basePath) == basePath {
		return nil
	}
	return NewValidationErrorf(
		"Base path must not end with / or contain empty or '.' segments",
		"inputInterface.basePath %q is not canonical; did you mean %q?", basePath, path.Clean(basePath),
	)
}

func validateInputInterfacePort(port *int32) error {
	if p := IntPointerAsInt(port, 0); p <= 0 || p > 65535 {
		return NewValidationError(
			"Please provide a valid port number between 1 and 65535",
			"inputInterface.port must be a valid port number (1-65535)",
		)
	}
	return nil
}

// HealthCheckDefaults are the values a check uses for a field that is not set. They must match
// the fallbacks in the agent-api ComponentType (agent-api.yaml).
type HealthCheckDefaults struct {
	InitialDelaySeconds int32
	PeriodSeconds       int32
	TimeoutSeconds      int32
	FailureThreshold    int32
}

var (
	// Exported because the deploy status also uses them: they decide how long an agent may
	// stay starting before its deployment is reported failed.
	StartupCheckDefaults   = HealthCheckDefaults{InitialDelaySeconds: 10, PeriodSeconds: 5, TimeoutSeconds: 1, FailureThreshold: 60}
	ReadinessCheckDefaults = HealthCheckDefaults{InitialDelaySeconds: 0, PeriodSeconds: 5, TimeoutSeconds: 1, FailureThreshold: 6}
	LivenessCheckDefaults  = HealthCheckDefaults{InitialDelaySeconds: 0, PeriodSeconds: 10, TimeoutSeconds: 1, FailureThreshold: 3}
)

// maxHealthCheckSeconds caps a health check's initial delay, interval and timeout, and the
// total time the startup check may take (initial delay + interval × failures allowed). A
// longer interval means a broken agent goes unnoticed for longer; a longer startup lets a
// broken agent sit in "starting" without being restarted.
const maxHealthCheckSeconds = 3600

// validateHealthChecks checks the startup, readiness and liveness checks when sent.
// OpenChoreo checks the same rules only when it renders the pod, so a bad value
// saved here would fail every later deploy instead of this request.
func validateHealthChecks(healthChecks *spec.HealthChecks) error {
	// Not sent: nothing to check.
	if healthChecks == nil {
		return nil
	}
	if err := validateHealthCheck("startup", healthChecks.Startup, StartupCheckDefaults); err != nil {
		return err
	}
	if err := validateHealthCheck("readiness", healthChecks.Readiness, ReadinessCheckDefaults); err != nil {
		return err
	}
	return validateHealthCheck("liveness", healthChecks.Liveness, LivenessCheckDefaults)
}

// imageScanSeverities are the severities an image scan can report and fail from, lowest last.
var imageScanSeverities = []string{"CRITICAL", "HIGH", "MEDIUM"}

// validateImageScan checks the image scan setting when sent. The build workflow reads the
// severity as is, so a value outside the list would be saved here and only misread later.
func validateImageScan(imageScan *spec.ImageScan) error {
	if imageScan == nil || imageScan.Severity == nil {
		return nil
	}
	if !slices.Contains(imageScanSeverities, *imageScan.Severity) {
		return NewValidationErrorf(
			"Invalid image scan severity",
			"imageScan.severity must be one of %s, got %q", strings.Join(imageScanSeverities, ", "), *imageScan.Severity,
		)
	}
	return nil
}

func validateHealthCheck(checkName string, check *spec.HealthCheck, defaults HealthCheckDefaults) error {
	// Not set: the default check is used.
	if check == nil {
		return nil
	}
	field := "healthChecks." + checkName
	// The type is TCP or HTTP; when not set it defaults to TCP.
	checkType := StrPointerAsStr(check.Type, string(HealthCheckTypeTCP))
	if checkType != string(HealthCheckTypeTCP) && checkType != string(HealthCheckTypeHTTP) {
		return NewValidationErrorf(
			"Health check type must be TCP or HTTP",
			"%s.type must be TCP or HTTP, got %q", field, checkType,
		)
	}
	// An HTTP check that runs needs its path: without one it would quietly check "/", a path
	// the user never chose. A check switched off never runs, so it needs none.
	if checkType == string(HealthCheckTypeHTTP) && check.Path == nil && BoolPointerAsBool(check.Enabled, true) {
		return NewValidationErrorf(
			"An HTTP health check needs a path, such as /health",
			"%s.path is required when %s.type is HTTP", field, field,
		)
	}
	// A path is only meaningful for an HTTP check; it becomes the GET request's path.
	if check.Path != nil {
		if checkType != string(HealthCheckTypeHTTP) {
			return NewValidationErrorf(
				"A health check path can only be set for an HTTP check",
				"%s.path is set but %s.type is %s", field, field, checkType,
			)
		}
		if err := validateSafePath(*check.Path, field+".path", "Please provide a valid health check path starting with /"); err != nil {
			return err
		}
	}
	// The port, when set, must be a real port; when not set the agent's port is used.
	if check.Port != nil && (*check.Port < 1 || *check.Port > 65535) {
		return NewValidationErrorf(
			"Please provide a valid health check port between 1 and 65535",
			"%s.port must be between 1 and 65535", field,
		)
	}
	// The first check may run immediately, so the initial delay can be 0.
	if check.InitialDelaySeconds != nil && *check.InitialDelaySeconds < 0 {
		return NewValidationErrorf(
			"Health check initial delay cannot be negative",
			"%s.initialDelaySeconds must be 0 or more", field,
		)
	}
	// The interval, timeout and failures allowed must each be at least 1.
	if check.PeriodSeconds != nil && *check.PeriodSeconds < 1 {
		return NewValidationErrorf("Health check interval must be at least 1 second", "%s.periodSeconds must be 1 or more", field)
	}
	if check.TimeoutSeconds != nil && *check.TimeoutSeconds < 1 {
		return NewValidationErrorf("Health check timeout must be at least 1 second", "%s.timeoutSeconds must be 1 or more", field)
	}
	if check.FailureThreshold != nil && *check.FailureThreshold < 1 {
		return NewValidationErrorf("Health check failures allowed must be at least 1", "%s.failureThreshold must be 1 or more", field)
	}
	// The rules below combine fields, so a field that is not set counts as its default.
	// int64, so interval × failures allowed can't overflow and slip under the cap.
	initialDelay := int64(IntPointerAsInt(check.InitialDelaySeconds, defaults.InitialDelaySeconds))
	period := int64(IntPointerAsInt(check.PeriodSeconds, defaults.PeriodSeconds))
	timeout := int64(IntPointerAsInt(check.TimeoutSeconds, defaults.TimeoutSeconds))
	failures := int64(IntPointerAsInt(check.FailureThreshold, defaults.FailureThreshold))
	// The initial delay, interval and timeout are each capped.
	if initialDelay > maxHealthCheckSeconds || period > maxHealthCheckSeconds || timeout > maxHealthCheckSeconds {
		return NewValidationErrorf(
			fmt.Sprintf("Health check initial delay, interval and timeout can each be at most %d seconds", maxHealthCheckSeconds),
			"%s initial delay, interval and timeout must each be %d or less", field, maxHealthCheckSeconds,
		)
	}
	// A check still waiting when the next one is due makes no sense.
	if timeout > period {
		return NewValidationErrorf(
			"Health check timeout cannot be longer than its interval",
			"%s.timeoutSeconds (%d) must not exceed %s.periodSeconds (%d)", field, timeout, field, period,
		)
	}
	// Startup may take at most maxHealthCheckSeconds in total before the agent is restarted.
	if checkName == "startup" && initialDelay+period*failures > maxHealthCheckSeconds {
		return NewValidationErrorf(
			fmt.Sprintf("Startup can take at most %d seconds: initial delay + interval × failures allowed", maxHealthCheckSeconds),
			"%s allows %d seconds (%d + %d × %d), more than %d", field, initialDelay+period*failures,
			initialDelay, period, failures, maxHealthCheckSeconds,
		)
	}
	// Readiness and liveness act after interval × failures allowed; capping that also caps
	// failures allowed, which otherwise has no upper limit.
	if checkName != "startup" && period*failures > maxHealthCheckSeconds {
		return NewValidationErrorf(
			fmt.Sprintf("Health check interval × failures allowed can be at most %d seconds", maxHealthCheckSeconds),
			"%s allows %d seconds (%d × %d), more than %d", field, period*failures,
			period, failures, maxHealthCheckSeconds,
		)
	}
	return nil
}

func validateLanguage(language string, languageVersion *string) error {
	if language == "" {
		return NewValidationError(
			"Please select a programming language",
			"language cannot be empty",
		)
	}
	if (languageVersion == nil || strings.TrimSpace(*languageVersion) == "") && language != string(LanguageBallerina) {
		return NewValidationError(
			"Please specify a language version",
			"language version cannot be empty",
		)
	}

	// Find the buildpack for the given language
	for _, buildpack := range Buildpacks {
		if buildpack.Language != language {
			continue
		}

		if language == string(LanguageBallerina) {
			// Ballerina does not require version validation
			return nil
		}

		// Language found, now check if version is supported
		supportedVersions := strings.Split(buildpack.SupportedVersions, ",")
		for _, version := range supportedVersions {
			version = strings.TrimSpace(version)
			if isVersionMatching(version, *languageVersion) {
				return nil
			}
		}

		// Language found but version not supported
		return NewValidationErrorf(
			"The selected language version is not supported",
			"unsupported language version '%s' for language '%s'", *languageVersion, language,
		)
	}

	// Language not found
	return NewValidationErrorf(
		"The selected programming language is not supported",
		"unsupported language '%s'", language,
	)
}

// ValidateDeployAgentRequest validates the deploy agent request payload.
func ValidateDeployAgentRequest(payload *spec.DeployAgentRequest) error {
	if payload == nil {
		return fmt.Errorf("request payload is required")
	}

	if payload.ImageId == "" {
		return fmt.Errorf("imageId is required")
	}

	if len(payload.Env) > 0 {
		if err := validateEnvironmentVariables(payload.Env); err != nil {
			return fmt.Errorf("invalid environment variables: %w", err)
		}
	}
	if len(payload.Files) > 0 {
		if err := ValidateFileMounts(payload.Files); err != nil {
			return fmt.Errorf("invalid file mounts: %w", err)
		}
	}
	return nil
}

// ValidatePromoteAgentRequest validates the promote agent request payload.
// Checks request shape (required fields, source/target distinctness), env-var
// and file-mount rules, and the useConfigFromSourceEnv mutual-exclusivity rule
// (when useConfigFromSourceEnv=true the per-env override fields must be unset
// — see the OpenAPI description on useConfigFromSourceEnv).
func ValidatePromoteAgentRequest(payload *spec.PromoteAgentRequest) error {
	if payload == nil {
		return fmt.Errorf("request payload is required")
	}

	if payload.SourceEnvironment == "" {
		return fmt.Errorf("sourceEnvironment is required")
	}
	if payload.TargetEnvironment == "" {
		return fmt.Errorf("targetEnvironment is required")
	}
	if payload.SourceEnvironment == payload.TargetEnvironment {
		return fmt.Errorf("sourceEnvironment and targetEnvironment must be different")
	}

	useSource := payload.UseConfigFromSourceEnv != nil && *payload.UseConfigFromSourceEnv
	if useSource {
		if len(payload.Env) > 0 || len(payload.Files) > 0 ||
			payload.EnableAutoInstrumentation != nil ||
			payload.InstrumentationVersion.IsSet() ||
			payload.EnableApiKeySecurity != nil ||
			payload.CorsConfig != nil ||
			payload.AgentCardCorsConfig != nil ||
			payload.EnableOAuthSecurity != nil ||
			payload.OauthConfig != nil ||
			payload.ResilienceTimeoutSeconds != nil {
			return fmt.Errorf("useConfigFromSourceEnv=true is mutually exclusive with env, files, enableAutoInstrumentation, instrumentationVersion, enableApiKeySecurity, corsConfig, agentCardCorsConfig, enableOAuthSecurity, oauthConfig, and resilienceTimeoutSeconds")
		}
	}

	if len(payload.Env) > 0 {
		if err := validateEnvironmentVariables(payload.Env); err != nil {
			return fmt.Errorf("invalid environment variables: %w", err)
		}
	}
	if len(payload.Files) > 0 {
		if err := ValidateFileMounts(payload.Files); err != nil {
			return fmt.Errorf("invalid file mounts: %w", err)
		}
	}
	return nil
}

// fileMountKeyRe matches Kubernetes' allowed character set for ConfigMap/Secret data keys.
var fileMountKeyRe = regexp.MustCompile(`^[-._a-zA-Z0-9]+$`)

// fileMountPathRe restricts mountPath to a conservative POSIX subset.
var fileMountPathRe = regexp.MustCompile(`^/[A-Za-z0-9._\-/]*$`)

// ValidateFileMounts validates a file-mounts payload. Returns nil for an empty
// slice — callers decide whether files are optional.
//
// Checks per entry: non-empty + well-formed key, absolute mountPath with no
// traversal segments, non-empty value (when not a secret reference), per-file
// size cap. Also enforces uniqueness on keys/paths and a total payload cap so
// the rendered ConfigMap/Secret stays within Kubernetes' 1 MiB object limit.
func ValidateFileMounts(files []spec.FileMount) error {
	if len(files) == 0 {
		return nil
	}
	limits := config.GetConfig().FileMountLimits
	seenKeys := make(map[string]bool, len(files))
	seenPaths := make(map[string]bool, len(files))
	total := 0
	for i, f := range files {
		// Key
		if f.Key == "" {
			return fmt.Errorf("file mount at index %d has an empty key", i)
		}
		if len(f.Key) > MaxFileMountKeyLength {
			return fmt.Errorf("file mount key %q is longer than %d characters", f.Key, MaxFileMountKeyLength)
		}
		if !fileMountKeyRe.MatchString(f.Key) {
			return fmt.Errorf("file mount key %q has invalid characters; allowed: letters, digits, '.', '_', '-'", f.Key)
		}
		if seenKeys[f.Key] {
			return fmt.Errorf("duplicate file mount key %q", f.Key)
		}
		seenKeys[f.Key] = true

		// Mount path
		if f.MountPath == "" {
			return fmt.Errorf("file mount %q has an empty mountPath", f.Key)
		}
		if len(f.MountPath) > MaxMountPathLength {
			return fmt.Errorf("file mount %q mountPath is longer than %d characters", f.Key, MaxMountPathLength)
		}
		if !strings.HasPrefix(f.MountPath, "/") {
			return fmt.Errorf("file mount %q mountPath %q must be an absolute path", f.Key, f.MountPath)
		}
		if strings.Contains(f.MountPath, "..") {
			return fmt.Errorf("file mount %q mountPath %q must not contain path traversal (..)", f.Key, f.MountPath)
		}
		if !fileMountPathRe.MatchString(f.MountPath) {
			return fmt.Errorf("file mount %q mountPath %q contains invalid characters", f.Key, f.MountPath)
		}
		if seenPaths[f.MountPath] {
			return fmt.Errorf("duplicate file mount mountPath %q", f.MountPath)
		}
		seenPaths[f.MountPath] = true

		// Size — only count direct values. Secret-ref mounts carry no inline
		// content here, so they don't consume the budget.
		valueLen := 0
		if f.Value != nil {
			valueLen = len(*f.Value)
		}
		if valueLen > limits.MaxFileBytes {
			return fmt.Errorf("file mount %q value is %d bytes; max %d", f.Key, valueLen, limits.MaxFileBytes)
		}
		total += valueLen
	}
	if total > limits.MaxTotalBytes {
		return fmt.Errorf("file mounts total size %d bytes exceeds limit %d", total, limits.MaxTotalBytes)
	}
	return nil
}

// validateEnvironmentVariables validates environment variables if present in the payload
// Environment variables are optional, but if provided, they must follow naming conventions
func validateEnvironmentVariables(envVars []spec.EnvironmentVariable) error {
	if len(envVars) == 0 {
		// Environment variables are optional
		return nil
	}

	// Pattern is K8s Secret key compliant (subset of allowed chars) and POSIX env var compliant.
	// Must start with letter or underscore, followed by letters, digits, or underscores.
	validKeyPattern := regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	seenKeys := make(map[string]bool)

	for i, envVar := range envVars {
		// Validate key is not empty
		if envVar.Key == "" {
			return fmt.Errorf("environment variable at index %d has an empty key", i)
		}

		// Validate key follows naming conventions
		if !validKeyPattern.MatchString(envVar.Key) {
			return fmt.Errorf("environment variable key '%s' is invalid. Must start with a letter or underscore and contain only letters, digits, or underscores", envVar.Key)
		}

		// Check for duplicate keys
		if seenKeys[envVar.Key] {
			return fmt.Errorf("duplicate environment variable key '%s'", envVar.Key)
		}
		seenKeys[envVar.Key] = true

		// Value can be any string, including empty string, so no validation needed for value
	}

	return nil
}

// isVersionMatching checks if a provided version matches against a supported version pattern
// Supports matching partial versions against patterns with 'x' wildcards
// Examples: "3.11" matches "3.11.x", "12.5" matches "12.x.x"
func isVersionMatching(supportedVersion, providedVersion string) bool {
	// Exact match
	if supportedVersion == providedVersion {
		return true
	}

	// If no wildcards, only exact match is valid
	if !strings.Contains(supportedVersion, "x") {
		return false
	}

	// Check if provided version is a valid prefix of the pattern
	// Replace 'x' with any digit pattern and check if provided version matches the prefix
	supportedParts := strings.Split(supportedVersion, ".")
	providedParts := strings.Split(providedVersion, ".")

	// Provided version can't be longer than supported pattern
	if len(providedParts) > len(supportedParts) {
		return false
	}

	// Check each part matches or is wildcarded
	for i, providedPart := range providedParts {
		supportedPart := supportedParts[i]
		if supportedPart != "x" && supportedPart != providedPart {
			return false
		}
	}

	return true
}

func ValidateResourceNameRequest(payload spec.ResourceNameRequest) error {
	if err := ValidateResourceDisplayName(payload.DisplayName, "resource"); err != nil {
		return fmt.Errorf("invalid resource display name: %w", err)
	}
	if payload.ResourceType != string(ResourceTypeAgent) && payload.ResourceType != string(ResourceTypeProject) && payload.ResourceType != string(ResourceTypeEnvironment) {
		return fmt.Errorf("invalid resource type")
	}
	if payload.ResourceType == string(ResourceTypeAgent) {
		if payload.ProjectName != nil && *payload.ProjectName == "" {
			return fmt.Errorf("projectName cannot be empty for agent resource type")
		}
	}
	return nil
}

// WriteSuccessResponse writes a successful API response
func WriteSuccessResponse[T any](w http.ResponseWriter, statusCode int, data T) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	if statusCode == http.StatusNoContent {
		return
	}
	_ = json.NewEncoder(w).Encode(data) // Ignore encoding errors for response
}

// WriteErrorResponse writes an error API response with auto-derived error code.
// For more control, use WriteErrorResponseWithReason.
func WriteErrorResponse(w http.ResponseWriter, statusCode int, message string) {
	code := statusCodeToErrorCode(statusCode)
	WriteErrorResponseWithReason(w, statusCode, message, "", code)
}

// WriteErrorResponseWithReason writes an error API response with full error details.
// - message: User-friendly message for display in UI
// - reason: Technical details for debugging (can be empty)
// - code: Machine-readable error code for programmatic handling
func WriteErrorResponseWithReason(w http.ResponseWriter, statusCode int, message, reason, code string) {
	if code == "" {
		// default error code based on status code if not provided
		code = statusCodeToErrorCode(statusCode)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	errPayload := spec.NewErrorResponse(message, code)
	if reason != "" {
		errPayload.SetReason(reason)
	}
	_ = json.NewEncoder(w).Encode(errPayload) // Ignore encoding errors for response
}

// WriteValidationErrorResponse writes a validation error response.
// If err is a ValidationError, uses its user-friendly Message and technical Reason.
// Otherwise the message is err's public text (see PublicReason), so a wrapped
// low-level error never reaches the caller, and no separate reason is sent.
func WriteValidationErrorResponse(w http.ResponseWriter, err error) {
	if ve := IsValidationError(err); ve != nil {
		WriteErrorResponseWithReason(w, http.StatusBadRequest, ve.Message, PublicReason(ve), ErrCodeValidation)
		return
	}
	WriteErrorResponseWithReason(w, http.StatusBadRequest, PublicMessage(err, "Invalid request"), "", ErrCodeValidation)
}

// statusCodeToErrorCode maps HTTP status codes to default error codes
func statusCodeToErrorCode(statusCode int) string {
	switch statusCode {
	case http.StatusBadRequest:
		return ErrCodeBadRequest
	case http.StatusUnauthorized:
		return ErrCodeUnauthorized
	case http.StatusForbidden:
		return ErrCodeForbidden
	case http.StatusNotFound:
		return ErrCodeNotFound
	case http.StatusConflict:
		return ErrCodeConflict
	case http.StatusInternalServerError:
		return ErrCodeInternalError
	case http.StatusServiceUnavailable:
		return ErrCodeServiceUnavailable
	default:
		// Classify unmapped status codes by range
		if statusCode >= 400 && statusCode < 500 {
			return ErrCodeBadRequest
		}
		return ErrCodeInternalError
	}
}

// generateRandomSuffix creates a random suffix of specified length using custom alphabet
func generateRandomSuffix(length int) string {
	result := make([]byte, length)
	for i := 0; i < length; i++ {
		result[i] = NameGenerationAlphabet[rand.Intn(len(NameGenerationAlphabet))]
	}

	return string(result)
}

// GenerateCandidateName transforms display name following the specified rules
func GenerateCandidateName(displayName string) string {
	// Trim whitespace
	candidate := strings.TrimSpace(displayName)

	// Convert to lowercase
	candidate = strings.ToLower(candidate)

	// Remove all non-alphanumeric characters except spaces and hyphens
	re := regexp.MustCompile(`[^a-zA-Z0-9\s-]`)
	candidate = re.ReplaceAllString(candidate, "")

	// Replace multiple spaces with single hyphen
	re = regexp.MustCompile(`\s+`)
	candidate = re.ReplaceAllString(candidate, "-")

	// Limit to max resource name length
	if len(candidate) > MaxResourceNameLength {
		candidate = candidate[:MaxResourceNameLength]
	}

	// Remove leading and trailing hyphens
	re = regexp.MustCompile(`^-+|-+$`)
	candidate = re.ReplaceAllString(candidate, "")

	return candidate
}

// MaxEnvNameLength returns the maximum environment name length for a given org.
// The constraint comes from the gateway runtime Service name shape:
//
//	api-platform-<org>-<env>-gw-gateway-gateway-runtime  ≤ 63 chars (k8s metadata.name)
//
// Fixed portion: len("api-platform-") + len("-") + len("-gw-gateway-gateway-runtime") = 13 + 1 + 27 = 41
// So: len(env) ≤ 63 - 41 - len(org) = 22 - len(org).
// The returned value is never less than 1.
func MaxEnvNameLength(orgName string) int {
	maxLen := 22 - len(orgName)
	if maxLen < 1 {
		return 1
	}
	return maxLen
}

// NameChecker is a function type that checks if a name is available
// Returns true if name is available, false if taken, error if check failed
type NameChecker func(name string) (bool, error)

// GenerateUniqueNameWithSuffix creates a unique name by appending a random suffix
func GenerateUniqueNameWithSuffix(baseName string, checker NameChecker) (string, error) {
	// Prepare base name for unique suffix
	var baseForUnique string
	if len(baseName) <= ValidCandidateLength {
		baseForUnique = baseName
	} else {
		baseForUnique = baseName[:ValidCandidateLength]
	}

	for attempts := 0; attempts < MaxNameGenerationAttempts; attempts++ {
		// Generate random suffix
		suffix := generateRandomSuffix(RandomSuffixLength)
		uniqueName := fmt.Sprintf("%s-%s", baseForUnique, suffix)

		// Check if this name is available
		available, err := checker(uniqueName)
		if err != nil {
			return "", err
		}
		if available {
			return uniqueName, nil
		}
		// Name is taken, try again with different suffix
	}

	return "", fmt.Errorf("failed to generate unique name after %d attempts", MaxNameGenerationAttempts)
}

// isValidGitHubIdentifier validates that a string contains only characters allowed in GitHub usernames/repos
// GitHub allows alphanumeric characters, hyphens, underscores, and periods
// This prevents path traversal attacks and URL manipulation
func isValidGitHubIdentifier(value string) bool {
	if value == "" {
		return false
	}
	// GitHub identifiers: alphanumeric, hyphens, underscores, and periods only
	// Must not contain: /, .., or other special characters that could be used for path traversal
	validPattern := regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)
	if !validPattern.MatchString(value) {
		return false
	}
	// Reject path traversal patterns and lone dots
	if strings.Contains(value, "..") || value == "." {
		return false
	}
	return true
}

// gitBranchRe is a positive allowlist for git ref names: letters, digits and the
// punctuation that real branch names use. An allowlist is used rather than a
// denylist of git's special characters because a branch name is handed to git
// inside the build container -- a denylist has to enumerate every character that
// could matter there, and the previous one permitted ";" among others.
var gitBranchRe = regexp.MustCompile(`^[A-Za-z0-9._@+/-]+$`)

// isValidGitHubBranch validates branch names. Deliberately stricter than git's
// own refname rules: it covers every branch name seen in practice while leaving
// no room for shell metacharacters or for a leading "-" that git would read as
// an option instead of a ref.
func isValidGitHubBranch(branch string) bool {
	if branch == "" || len(branch) > MaxGitBranchLength {
		return false
	}

	if !gitBranchRe.MatchString(branch) {
		return false
	}

	// A leading "-" is read by git as an option rather than a ref.
	if strings.HasPrefix(branch, "-") {
		return false
	}

	// Refname rules the character class above cannot express.
	if strings.HasPrefix(branch, "/") || strings.HasSuffix(branch, "/") ||
		strings.Contains(branch, "//") {
		return false
	}
	if strings.Contains(branch, "..") || strings.Contains(branch, "@{") {
		return false
	}
	if strings.HasSuffix(branch, ".") || strings.HasSuffix(branch, ".lock") {
		return false
	}

	return true
}

// gitCommitIDRe matches an abbreviated or full SHA-1 object name. The lower bound
// is git's own minimum abbreviation length rather than the 7 that
// "git rev-parse --short" happens to emit, so a caller passing a shorter
// abbreviation is not rejected here and left to fail against the real repository.
var gitCommitIDRe = regexp.MustCompile(`^[0-9a-fA-F]{4,40}$`)

// ValidateGitCommitID validates an optional commit to build. An empty value means
// "use the latest commit on the branch" and is accepted. The commit reaches git
// inside the build container, and its first eight characters also become part of
// the built image tag, so it is held to an object name and nothing else.
func ValidateGitCommitID(commitID string) error {
	if commitID == "" {
		return nil
	}
	if !gitCommitIDRe.MatchString(commitID) {
		return NewValidationError(
			"Invalid commit. Provide a commit SHA of 4 to 40 hexadecimal characters",
			"commitId must be a hexadecimal git object name of 4 to 40 characters",
		)
	}
	return nil
}

// ValidateListBranchesRequest validates the ListBranchesRequest payload
func ValidateListBranchesRequest(payload *spec.ListBranchesRequest) error {
	// Normalize and validate owner
	payload.Owner = strings.TrimSpace(payload.Owner)
	if payload.Owner == "" {
		return fmt.Errorf("owner cannot be empty")
	}

	// Validate owner contains only safe characters
	if !isValidGitHubIdentifier(payload.Owner) {
		return fmt.Errorf("owner contains invalid characters or path traversal patterns")
	}

	// Normalize and validate repository
	payload.Repository = strings.TrimSpace(payload.Repository)
	if payload.Repository == "" {
		return fmt.Errorf("repository cannot be empty")
	}

	// Validate repository contains only safe characters
	if !isValidGitHubIdentifier(payload.Repository) {
		return fmt.Errorf("repository contains invalid characters or path traversal patterns")
	}

	// The org that scopes the secretRef comes from the caller's token, not the
	// payload, so only the reference itself is validated here.
	if payload.HasSecretRef() && payload.GetSecretRef() == "" {
		return fmt.Errorf("secretRef cannot be empty")
	}
	return nil
}

// ValidateListCommitsRequest validates the ListCommitsRequest payload
func ValidateListCommitsRequest(payload *spec.ListCommitsRequest) error {
	// Normalize and validate owner
	payload.Owner = strings.TrimSpace(payload.Owner)
	if payload.Owner == "" {
		return fmt.Errorf("owner cannot be empty")
	}

	// Validate owner contains only safe characters
	if !isValidGitHubIdentifier(payload.Owner) {
		return fmt.Errorf("owner contains invalid characters or path traversal patterns")
	}

	// Normalize and validate repo
	payload.Repo = strings.TrimSpace(payload.Repo)
	if payload.Repo == "" {
		return fmt.Errorf("repo cannot be empty")
	}

	// Validate repo contains only safe characters
	if !isValidGitHubIdentifier(payload.Repo) {
		return fmt.Errorf("repo contains invalid characters or path traversal patterns")
	}

	// Normalize and validate optional branch field if provided
	if payload.Branch != nil {
		branchVal := strings.TrimSpace(*payload.Branch)
		if branchVal == "" {
			return fmt.Errorf("branch cannot be empty or whitespace")
		}
		if !isValidGitHubBranch(branchVal) {
			return fmt.Errorf("branch contains invalid characters or path traversal patterns")
		}
		*payload.Branch = branchVal // Normalize by writing back trimmed value
	}

	// Normalize and validate optional path field if provided
	if payload.Path != nil {
		pathVal := strings.TrimSpace(*payload.Path)
		if pathVal == "" {
			return fmt.Errorf("path cannot be empty or whitespace")
		}
		// Path can contain slashes, but reject path traversal patterns
		if strings.Contains(pathVal, "..") {
			return fmt.Errorf("path contains path traversal patterns")
		}
		*payload.Path = pathVal // Normalize by writing back trimmed value
	}

	// Normalize and validate optional author field if provided
	if payload.Author != nil {
		authorVal := strings.TrimSpace(*payload.Author)
		if authorVal == "" {
			return fmt.Errorf("author cannot be empty or whitespace")
		}
		// Author can be a username or email, so allow @ and . characters
		// But still reject path traversal patterns
		if strings.Contains(authorVal, "..") || strings.Contains(authorVal, "/") {
			return fmt.Errorf("author contains invalid characters or path traversal patterns")
		}
		*payload.Author = authorVal // Normalize by writing back trimmed value
	}

	// Validate time fields if both are provided
	if payload.Since != nil && payload.Until != nil {
		if payload.Until.Before(*payload.Since) {
			return fmt.Errorf("until time must be after since time")
		}
	}

	// Validate since time is not in the future
	if payload.Since != nil && payload.Since.After(time.Now()) {
		return fmt.Errorf("since time cannot be in the future")
	}

	// Validate until time is not in the future
	if payload.Until != nil && payload.Until.After(time.Now()) {
		return fmt.Errorf("until time cannot be in the future")
	}

	// The org that scopes the secretRef comes from the caller's token, not the
	// payload, so only the reference itself is validated here.
	if payload.HasSecretRef() && payload.GetSecretRef() == "" {
		return fmt.Errorf("secretRef cannot be empty")
	}

	if payload.HasProjectName() != payload.HasComponentName() {
		return fmt.Errorf("projectName and componentName must be provided together")
	}
	if payload.HasProjectName() {
		projectName := strings.TrimSpace(payload.GetProjectName())
		componentName := strings.TrimSpace(payload.GetComponentName())
		if projectName == "" || componentName == "" {
			return fmt.Errorf("projectName and componentName cannot be empty")
		}
		if !isValidGitHubIdentifier(projectName) || !isValidGitHubIdentifier(componentName) {
			return fmt.Errorf("projectName or componentName contains invalid characters or path traversal patterns")
		}
		payload.ProjectName = &projectName
		payload.ComponentName = &componentName
	}
	return nil
}

// gitRepoURLRe matches any HTTPS URL with a proper registered domain: at least
// one dot in the hostname, a TLD of two or more characters, and a non-empty
// path. Rejects plain HTTP, localhost, bare hostnames, and IPv4/v6 literals.
// GitHub URLs are handled separately via ParseGitHubURL; this regex is the
// gate for all other Git providers (GitLab, Bitbucket, self-hosted, etc.).
var gitRepoURLRe = regexp.MustCompile(
	`^https://` + // HTTPS only
		`(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?\.)+` + // one-or-more labels, each ending in a dot
		`[a-zA-Z]{2,}` + // TLD, no digits (rules out raw IPs)
		`(?::\d+)?` + // optional port
		`/[^?#]+$`, // non-empty path, no query/fragment
)

// gitURLPathSegments returns the individual path segments from a non-GitHub
// HTTPS repository URL, stripping a trailing ".git" suffix and ignoring empty
// segments caused by leading or trailing slashes.
// e.g. "https://gitlab.example.com/group/sub/repo.git" → ["group","sub","repo"]
// Returns nil if the URL has no path component.
func gitURLPathSegments(rawURL string) []string {
	// Strip scheme and host
	rest := rawURL
	if idx := strings.Index(rest, "://"); idx >= 0 {
		rest = rest[idx+3:]
	}
	// Remove host (up to first slash)
	if idx := strings.Index(rest, "/"); idx >= 0 {
		rest = rest[idx+1:]
	} else {
		return nil
	}
	// Strip optional .git suffix and trailing slash
	rest = strings.TrimSuffix(rest, "/")
	rest = strings.TrimSuffix(rest, ".git")
	var segs []string
	for _, s := range strings.Split(rest, "/") {
		if s != "" {
			segs = append(segs, s)
		}
	}
	return segs
}

// ParseGitHubURL extracts the owner and repository name from a GitHub URL.
// Supports formats:
// - https://github.com/owner/repo
// - https://github.com/owner/repo.git
// - https://github.com/owner/my.repo.git (dots allowed in repo names)
// - git@github.com:owner/repo.git
// Returns empty strings if the URL cannot be parsed.
func ParseGitHubURL(url string) (owner, repo string) {
	if url == "" {
		return "", ""
	}

	// Handle HTTPS URLs: https://github.com/owner/repo or https://github.com/owner/repo.git
	// Allow dots in repo name, strip optional .git suffix and trailing slash
	httpsPattern := regexp.MustCompile(`^https?://github\.com/([^/]+)/([^/]+?)(?:\.git)?/?$`)
	if matches := httpsPattern.FindStringSubmatch(url); len(matches) == 3 {
		return matches[1], matches[2]
	}

	// Handle SSH URLs: git@github.com:owner/repo.git
	// Allow dots in repo name, strip optional .git suffix
	sshPattern := regexp.MustCompile(`^git@github\.com:([^/]+)/([^/]+?)(?:\.git)?$`)
	if matches := sshPattern.FindStringSubmatch(url); len(matches) == 3 {
		return matches[1], matches[2]
	}

	return "", ""
}

// ToShortSHA converts a full git commit SHA to short format (first 8 characters).
// If the commit is already short or invalid, returns it as-is.
// This matches the behavior of the build workflow templates that use cut -c1-8.
func ToShortSHA(commit string) string {
	if commit == "" {
		return commit
	}

	// If commit is already 8 characters or less, return as-is
	if len(commit) <= 8 {
		return commit
	}

	// Return first 8 characters
	return commit[:8]
}

// BuildSecretRefName constructs the name for SecretReference CR.
// The name format is: {componentName}-secrets
func BuildSecretRefName(componentName string) string {
	return fmt.Sprintf("%s-secrets", componentName)
}

// SanitizeString converts s to a lowercase DNS-label-safe string.
// All characters that are not ASCII lowercase letters, digits, or hyphens
// are replaced with a hyphen. Uppercase letters are lowercased first.
// Used when generating Kubernetes secret names and environment variable prefixes
// from user-supplied config/env names.
func SanitizeString(s string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			return r
		}
		return '-'
	}, strings.ToLower(s))
}

// riskyEvaluatorSourcePatterns are heuristics only, not a security boundary — evaluator
// source still runs unsandboxed regardless.
var riskyEvaluatorSourcePatterns = []struct {
	label   string
	pattern *regexp.Regexp
}{
	{"import os", regexp.MustCompile(`(?m)^\s*(?:from\s+os\b|import\s+(?:\w+(?:\s+as\s+\w+)?\s*,\s*)*os\b)`)},
	{"import subprocess", regexp.MustCompile(`(?m)^\s*(?:from\s+subprocess\b|import\s+(?:\w+(?:\s+as\s+\w+)?\s*,\s*)*subprocess\b)`)},
	{"import socket", regexp.MustCompile(`(?m)^\s*(?:from\s+socket\b|import\s+(?:\w+(?:\s+as\s+\w+)?\s*,\s*)*socket\b)`)},
	{"import ctypes", regexp.MustCompile(`(?m)^\s*(?:from\s+ctypes\b|import\s+(?:\w+(?:\s+as\s+\w+)?\s*,\s*)*ctypes\b)`)},
	{"import importlib", regexp.MustCompile(`(?m)^\s*(?:from\s+importlib\b|import\s+(?:\w+(?:\s+as\s+\w+)?\s*,\s*)*importlib\b)`)},
	{"import urllib", regexp.MustCompile(`(?m)^\s*(?:from\s+urllib\b|import\s+(?:\w+(?:\s+as\s+\w+)?\s*,\s*)*urllib\b)`)},
	{"import http", regexp.MustCompile(`(?m)^\s*(?:from\s+http\b|import\s+(?:\w+(?:\s+as\s+\w+)?\s*,\s*)*http\b)`)},
	{"import requests", regexp.MustCompile(`(?m)^\s*(?:from\s+requests\b|import\s+(?:\w+(?:\s+as\s+\w+)?\s*,\s*)*requests\b)`)},
	{"import ftplib", regexp.MustCompile(`(?m)^\s*(?:from\s+ftplib\b|import\s+(?:\w+(?:\s+as\s+\w+)?\s*,\s*)*ftplib\b)`)},
	{"import smtplib", regexp.MustCompile(`(?m)^\s*(?:from\s+smtplib\b|import\s+(?:\w+(?:\s+as\s+\w+)?\s*,\s*)*smtplib\b)`)},
	{"__import__() call", regexp.MustCompile(`__import__\s*\(`)},
}

func validateEvaluatorSourceContent(source string) error {
	for _, p := range riskyEvaluatorSourcePatterns {
		if p.pattern.MatchString(source) {
			return fmt.Errorf(
				"source contains a disallowed pattern (%s); "+
					"custom evaluator source may not import or reference os, subprocess, socket, ctypes, importlib, "+
					"urllib, http, requests, ftplib, or smtplib, or use __import__()",
				p.label,
			)
		}
	}
	return nil
}

func ValidateCreateCustomEvaluatorPayload(payload spec.CreateCustomEvaluatorRequest) error {
	if strings.TrimSpace(payload.DisplayName) == "" {
		return fmt.Errorf("display name is required")
	}
	if payload.Type != "code" && payload.Type != "llm_judge" {
		return fmt.Errorf("type must be 'code' or 'llm_judge'")
	}
	if payload.Level != "trace" && payload.Level != "agent" && payload.Level != "llm" {
		return fmt.Errorf("level must be 'trace', 'agent', or 'llm'")
	}
	if strings.TrimSpace(payload.Source) == "" {
		return fmt.Errorf("source is required")
	}
	if err := validateEvaluatorSourceContent(payload.Source); err != nil {
		return err
	}
	return nil
}

func ValidateUpdateCustomEvaluatorPayload(payload spec.UpdateCustomEvaluatorRequest) error {
	if payload.DisplayName != nil && strings.TrimSpace(*payload.DisplayName) == "" {
		return fmt.Errorf("display name cannot be empty")
	}
	if payload.Source != nil {
		if strings.TrimSpace(*payload.Source) == "" {
			return fmt.Errorf("source cannot be empty")
		}
		if err := validateEvaluatorSourceContent(*payload.Source); err != nil {
			return err
		}
	}
	return nil
}
