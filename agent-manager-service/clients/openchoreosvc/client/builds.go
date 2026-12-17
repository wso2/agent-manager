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

package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"sort"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/gen"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/logger"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
	"github.com/wso2/agent-manager/agent-manager-service/workloadpolicy"
)

// withRunEnvVars returns params with envVars appended to its environmentVariables, replacing
// any entry with the same name. The component's map is copied rather than modified, so the
// extra vars reach only this WorkflowRun.
func withRunEnvVars(params map[string]interface{}, envVars []EnvVar) map[string]interface{} {
	if len(envVars) == 0 {
		return params
	}
	runKeys := make(map[string]bool, len(envVars))
	for _, ev := range envVars {
		runKeys[ev.Key] = true
	}
	merged := make([]interface{}, 0)
	if existing, ok := params[workflowParamEnvironmentVariables].([]interface{}); ok {
		for _, item := range existing {
			if m, ok := item.(map[string]interface{}); ok {
				if name, _ := m["name"].(string); runKeys[name] {
					continue
				}
			}
			merged = append(merged, item)
		}
	}
	for _, env := range buildEnvironmentVariables(CreateComponentRequest{Configurations: &Configurations{Env: envVars}}) {
		merged = append(merged, env)
	}

	out := make(map[string]interface{}, len(params)+1)
	for k, v := range params {
		out[k] = v
	}
	out[workflowParamEnvironmentVariables] = merged
	return out
}

// workflowRunWorkloadAnnotationKey is set by AMP's generate-workload workflow on successful runs
// to the JSON workload object (including spec.container.image).
const workflowRunWorkloadAnnotationKey = "openchoreo.dev/workload"

func (c *openChoreoClient) TriggerBuild(ctx context.Context, ouID, projectName, componentName, commitID string, resolveCommit CommitResolver, workflowRunName string, trigger BuildTrigger, runEnvVars []EnvVar, buildClient BuildClientSource) (*models.BuildResponse, error) {
	if err := workloadpolicy.Check(ctx, ouID); err != nil {
		return nil, err
	}
	namespaceName := c.NamespaceFor(ouID)
	// Get the component to find its workflow configuration
	compResp, err := c.ocClient.GetComponentWithResponse(ctx, namespaceName, componentName)
	if err != nil {
		return nil, fmt.Errorf("failed to get component: %w", err)
	}
	if compResp.StatusCode() != http.StatusOK || compResp.JSON200 == nil {
		return nil, fmt.Errorf("failed to get component for build trigger")
	}

	component := compResp.JSON200
	if component.Spec == nil || component.Spec.Workflow == nil {
		return nil, fmt.Errorf("component has no workflow configuration")
	}

	workflowName := component.Spec.Workflow.Name

	// Get workflow kind from component (defaults to ClusterWorkflow)
	workflowKind := gen.WorkflowRunConfigKindClusterWorkflow
	if component.Spec.Workflow.Kind != nil {
		workflowKind = gen.WorkflowRunConfigKind(*component.Spec.Workflow.Kind)
	}

	// Build labels for the workflow run
	labels := map[string]string{
		string(LabelKeyProjectName):   projectName,
		string(LabelKeyComponentName): componentName,
	}
	// Copy language label from component if present
	if componentLanguage := getLabel(component.Metadata.Labels, string(LabelKeyAgentLanguage)); componentLanguage != "" {
		labels[string(LabelKeyAgentLanguage)] = componentLanguage
	}
	if trigger != "" {
		labels[string(LabelKeyBuildTrigger)] = string(trigger)
	}

	// Build parameters
	var params map[string]interface{}
	if component.Spec.Workflow.Parameters != nil {
		params = *component.Spec.Workflow.Parameters
	} else {
		params = make(map[string]interface{})
	}
	// The commit is resolved from this read of the component, the one the run is
	// made from, so a build-settings change racing the build cannot pin one
	// repository's commit onto another's run.
	if commitID == "" && resolveCommit != nil {
		commitID = resolveCommit(ctx, extractRepositoryFromTyped(component.Spec.Workflow))
	}
	if commitID != "" {
		// Set commit in nested repository.revision.commit format expected by workflow
		if repo, ok := params["repository"].(map[string]interface{}); ok {
			if revision, ok := repo["revision"].(map[string]interface{}); ok {
				revision["commit"] = commitID
			}
		}
	}
	params = withRunEnvVars(params, runEnvVars)
	// The build token is issued only for a workflow that takes it, so an
	// identity provider or secret store outage cannot fail a build that would
	// never carry the token. Once the workflow does take it, a failure to issue
	// it fails the build rather than starting one that cannot publish its
	// Workload. The cause is reported as text, not wrapped: its sentinel (a
	// secret store's not-found, say) is not this build's 404. A namespaced
	// Workflow that cannot be read fails the build here too; a ClusterWorkflow is
	// not read (see attachBuildClient).
	attach, err := c.attachBuildClient(ctx, namespaceName, workflowKind, workflowName, buildClient != nil)
	if err != nil {
		return nil, err
	}
	if attach {
		buildToken, err := buildClient(ctx)
		if err != nil {
			// A temporary outage (identity provider or secret store) is answered
			// as retryable, with a message that names no upstream detail; the
			// cause is logged here instead.
			if errors.Is(err, utils.ErrServiceUnavailable) {
				slog.ErrorContext(ctx, "Could not issue the build token", "workflow", workflowName, "error", err)
				return nil, fmt.Errorf("%w: could not prepare the build's credentials, try again in a moment", utils.ErrServiceUnavailable)
			}
			return nil, fmt.Errorf("failed to issue the build token: %v", err) //nolint:errorlint // deliberately not wrapped, see above
		}
		if buildToken == nil {
			return nil, fmt.Errorf("failed to issue the build token: none was returned")
		}
		if buildToken.SecretStore == "" {
			buildToken.SecretStore = config.GetConfig().BuildClient.SecretStore
		}
		params = withBuildClient(params, buildToken)
	}

	// Preserve the open-source behavior when no deployment-specific name is supplied.
	if workflowRunName == "" {
		workflowRunName = fmt.Sprintf("%s-%d", componentName, time.Now().UnixMilli())
	}

	apiReq := gen.CreateWorkflowRunJSONRequestBody{
		Metadata: gen.ObjectMeta{
			Name:      workflowRunName,
			Namespace: &namespaceName,
			Labels:    &labels,
		},
		Spec: &gen.WorkflowRunSpec{
			Workflow: gen.WorkflowRunConfig{
				Kind:       &workflowKind,
				Name:       workflowName,
				Parameters: &params,
			},
		},
	}

	resp, err := c.ocClient.CreateWorkflowRunWithResponse(ctx, namespaceName, apiReq)
	if err != nil {
		return nil, fmt.Errorf("failed to trigger build: %w", err)
	}

	if resp.StatusCode() != http.StatusCreated {
		return nil, handleErrorResponse(resp.StatusCode(), ErrorResponses{
			JSON400: resp.JSON400,
			JSON401: resp.JSON401,
			JSON403: resp.JSON403,
			JSON404: resp.JSON404,
			JSON500: resp.JSON500,
		})
	}

	if resp.JSON201 == nil {
		return nil, fmt.Errorf("empty response from trigger build")
	}

	return toWorkflowRunBuild(resp.JSON201, componentName, projectName)
}

func (c *openChoreoClient) GetBuild(ctx context.Context, ouID, projectName, componentName, buildName string) (*models.BuildDetailsResponse, error) {
	run, err := c.getWorkflowRun(ctx, ouID, buildName)
	if err != nil {
		return nil, err
	}
	// Workflow runs are looked up by name across the whole namespace, so a
	// build of another agent must not pass as one of this agent's.
	labels := run.Metadata.Labels
	if getLabel(labels, string(LabelKeyComponentName)) != componentName || getLabel(labels, string(LabelKeyProjectName)) != projectName {
		return nil, fmt.Errorf("%w: build %q does not belong to agent %q", utils.ErrNotFound, buildName, componentName)
	}

	return toBuildDetailsResponse(run, componentName, projectName)
}

// GetBuildByName looks a build up by name alone. Use it only when the caller
// does not know which agent ran the build, as with a kind version, which
// records just the build name.
func (c *openChoreoClient) GetBuildByName(ctx context.Context, ouID, buildName string) (*models.BuildDetailsResponse, error) {
	run, err := c.getWorkflowRun(ctx, ouID, buildName)
	if err != nil {
		return nil, err
	}
	labels := run.Metadata.Labels
	return toBuildDetailsResponse(run, getLabel(labels, string(LabelKeyComponentName)), getLabel(labels, string(LabelKeyProjectName)))
}

func (c *openChoreoClient) getWorkflowRun(ctx context.Context, ouID, buildName string) (*gen.WorkflowRun, error) {
	resp, err := c.ocClient.GetWorkflowRunWithResponse(ctx, c.NamespaceFor(ouID), buildName)
	if err != nil {
		return nil, fmt.Errorf("failed to get workflow run %q: %w", buildName, err)
	}
	// A 404 is a missing run whether or not OpenChoreo sent an error body;
	// handleErrorResponse recognizes it only when it did.
	if resp.StatusCode() == http.StatusNotFound {
		return nil, fmt.Errorf("%w: workflow run %q", utils.ErrNotFound, buildName)
	}

	if resp.StatusCode() != http.StatusOK {
		return nil, handleErrorResponse(resp.StatusCode(), ErrorResponses{
			JSON401: resp.JSON401,
			JSON403: resp.JSON403,
			JSON404: resp.JSON404,
			JSON500: resp.JSON500,
		})
	}

	if resp.JSON200 == nil {
		return nil, fmt.Errorf("empty response from get workflow run %q", buildName)
	}
	return resp.JSON200, nil
}

func (c *openChoreoClient) ListBuilds(ctx context.Context, ouID, projectName, componentName string) ([]*models.BuildResponse, error) {
	namespaceName := c.NamespaceFor(ouID)
	// Use label selector to filter workflow runs by component
	labelSelector := fmt.Sprintf("%s=%s,%s=%s", LabelKeyComponentName, componentName, LabelKeyProjectName, projectName)

	// The OpenChoreo list API caps each response at a single page, and Kubernetes returns
	// items in name-ascending (i.e. chronologically ascending) order. Fetching only the
	// first page would therefore return the OLDEST builds and hide every recent one once a
	// component accumulates more builds than the page size. Page through with the cursor so
	// callers always see the complete set.
	var workflowRuns []gen.WorkflowRun
	var cursor *string
	for page := 0; page < maxListPages; page++ {
		resp, err := c.ocClient.ListWorkflowRunsWithResponse(ctx, namespaceName, &gen.ListWorkflowRunsParams{
			LabelSelector: &labelSelector,
			Limit:         &defaultListLimit,
			Cursor:        cursor,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to list builds: %w", err)
		}

		if resp.StatusCode() != http.StatusOK {
			return nil, handleErrorResponse(resp.StatusCode(), ErrorResponses{
				JSON401: resp.JSON401,
				JSON403: resp.JSON403,
				JSON500: resp.JSON500,
			})
		}

		if resp.JSON200 == nil {
			// Nothing more to read, so this is a clean end of the list rather than
			// a truncation. Clear the cursor or the check below reports the build
			// list as truncated on the strength of the PREVIOUS page's cursor.
			cursor = nil
			break
		}

		workflowRuns = append(workflowRuns, resp.JSON200.Items...)

		nextCursor := resp.JSON200.Pagination.NextCursor
		if nextCursor == nil || *nextCursor == "" {
			cursor = nil
			break
		}
		// A cursor that points back at the page just fetched is a broken pagination
		// response: continuing would append the same builds again until the page cap,
		// returning duplicates and a wrong count. Fail loudly instead — a silently
		// wrong build list is the bug this pagination exists to fix.
		if cursor != nil && *nextCursor == *cursor {
			return nil, fmt.Errorf("failed to list builds: pagination cursor did not advance past %q", *cursor)
		}
		cursor = nextCursor
	}
	if cursor != nil {
		logger.GetLogger(ctx).Warn("build list truncated after reaching the maximum number of pages",
			"ouID", ouID, "componentName", componentName, "projectName", projectName, "maxPages", maxListPages)
	}

	buildResponses := make([]*models.BuildResponse, 0, len(workflowRuns))
	for _, workflowRun := range workflowRuns {
		build, err := toWorkflowRunBuild(&workflowRun, componentName, projectName)
		if err != nil {
			slog.Error("failed to convert workflow run", "workflowRun", workflowRun.Metadata.Name, "error", err)
			continue
		}
		buildResponses = append(buildResponses, build)
	}
	// Sort newest first so that callers paginating this slice see recent builds at the top.
	sort.Slice(buildResponses, func(i, j int) bool {
		return buildResponses[i].StartedAt.After(buildResponses[j].StartedAt)
	})

	return buildResponses, nil
}

func (c *openChoreoClient) UpdateComponentBuildParameters(ctx context.Context, ouID, projectName, componentName string, req UpdateComponentBuildParametersRequest) error {
	namespaceName := c.NamespaceFor(ouID)
	// Get the component
	resp, err := c.ocClient.GetComponentWithResponse(ctx, namespaceName, componentName)
	if err != nil {
		return fmt.Errorf("failed to get component: %w", err)
	}
	if resp.StatusCode() != http.StatusOK {
		return handleErrorResponse(resp.StatusCode(), ErrorResponses{
			JSON401: resp.JSON401,
			JSON403: resp.JSON403,
			JSON404: resp.JSON404,
			JSON500: resp.JSON500,
		})
	}
	if resp.JSON200 == nil || resp.JSON200.Spec == nil {
		return fmt.Errorf("invalid component response")
	}

	component := resp.JSON200

	if err := c.refuseUndeclaredImageScan(ctx, namespaceName, component.Spec.Workflow, req.ImageScan); err != nil {
		return err
	}

	// Ensure workflow exists
	if component.Spec.Workflow == nil {
		component.Spec.Workflow = &gen.ComponentWorkflowConfig{}
	}

	// Get or create workflow parameters
	if component.Spec.Workflow.Parameters == nil {
		params := make(map[string]interface{})
		component.Spec.Workflow.Parameters = &params
	}
	workflowParams := *component.Spec.Workflow.Parameters

	// Build updated workflow parameters
	updatedParams, err := buildUpdatedWorkflowParameters(componentName, workflowParams, req)
	if err != nil {
		return fmt.Errorf("failed to build workflow parameters: %w", err)
	}
	component.Spec.Workflow.Parameters = &updatedParams

	// If repository is updated, add to workflow parameters in nested format
	if req.Repository != nil {
		repoParams := map[string]any{
			"url":     req.Repository.URL,
			"appPath": normalizePath(req.Repository.AppPath),
			"revision": map[string]any{
				"branch": req.Repository.Branch,
			},
		}
		if req.Repository.SecretRef != "" {
			repoParams["secretRef"] = req.Repository.SecretRef
		}
		workflowParams["repository"] = repoParams
	}

	// Update spec.parameters.basePath and port if InputInterface is provided
	if req.InputInterface != nil {
		if component.Spec.Parameters == nil {
			params := make(map[string]interface{})
			component.Spec.Parameters = &params
		}
		parameters := *component.Spec.Parameters

		// An A2A agent's base path is a build parameter of its own (a2aBasePath), not the component's.
		if req.InputInterface.BasePath != "" && !utils.IsA2AAgentSubType(req.AgentType.SubType) {
			parameters["basePath"] = req.InputInterface.BasePath
		}
		if req.InputInterface.Port > 0 {
			parameters["port"] = req.InputInterface.Port
		}

		// Update the gateway-routing trait if attached
		if component.Spec.Traits != nil {
			for i, trait := range *component.Spec.Traits {
				if trait.Name == string(TraitAPIManagement) || trait.Name == string(TraitA2AGatewayRoute) {
					if trait.Parameters == nil {
						params := make(map[string]interface{})
						trait.Parameters = &params
					}
					traitParams := *trait.Parameters
					if req.InputInterface.Port > 0 {
						traitParams["upstreamPort"] = req.InputInterface.Port
					}
					if req.InputInterface.BasePath != "" && trait.Name == string(TraitAPIManagement) {
						traitParams["upstreamBasePath"] = req.InputInterface.BasePath
					}
					(*component.Spec.Traits)[i] = trait
					break
				}
			}
		}
	}

	// Initialize labels if needed
	if component.Metadata.Labels == nil {
		newLabels := make(map[string]string)
		component.Metadata.Labels = &newLabels
	}
	labels := *component.Metadata.Labels

	// Update language label if build config is provided
	if req.Build != nil {
		if req.Build.Buildpack != nil {
			labels[string(LabelKeyAgentLanguage)] = req.Build.Buildpack.Language
		} else if req.Build.Docker != nil {
			labels[string(LabelKeyAgentLanguage)] = "docker"
		}
	}

	// Update agent subtype label
	labels[string(LabelKeyAgentSubType)] = req.AgentType.SubType

	// Update the component — strip read-only status to avoid JSON parse errors on the server
	component.Status = nil
	updateResp, err := c.ocClient.UpdateComponentWithResponse(ctx, namespaceName, componentName, *component)
	if err != nil {
		return fmt.Errorf("failed to update component build parameters: %w", err)
	}
	if updateResp.StatusCode() != http.StatusOK {
		return handleErrorResponse(updateResp.StatusCode(), ErrorResponses{
			JSON401: updateResp.JSON401,
			JSON403: updateResp.JSON403,
			JSON404: updateResp.JSON404,
			JSON500: updateResp.JSON500,
		})
	}

	return nil
}

// buildUpdatedWorkflowParameters builds workflow parameters from existing params
func buildUpdatedWorkflowParameters(componentName string, existingParams map[string]any, req UpdateComponentBuildParametersRequest) (map[string]any, error) {
	// Update build configs based on build type
	if req.Build != nil {
		if req.Build.Buildpack != nil {
			// Update buildEnv for buildpack configuration
			buildEnv := buildBuildpackEnv(req.Build.Buildpack)
			existingParams["buildEnv"] = buildEnv
			// Clean up docker configs when build type is Buildpack
			delete(existingParams, "docker")
			delete(existingParams, "buildArgs")
		} else if req.Build.Docker != nil {
			// Update docker configs in nested format expected by ClusterWorkflow
			// Get context from request or fall back to existing docker config
			var context string
			if req.Repository != nil {
				context = req.Repository.AppPath
			} else if existingDocker, ok := existingParams["docker"].(map[string]any); ok {
				if existingContext, ok := existingDocker["context"].(string); ok {
					context = existingContext
				}
			}
			dockerfilePath := resolveDockerfilePath(context, req.Build.Docker.DockerfilePath)
			dockerParams := map[string]any{
				"context":  context,
				"filePath": dockerfilePath,
			}
			existingParams["docker"] = dockerParams
			// Initialize empty buildEnv and buildArgs for docker builds
			existingParams["buildEnv"] = []map[string]any{}
			existingParams["buildArgs"] = []map[string]any{}
		}
	}

	// Update endpoints if InputInterface provided
	if req.InputInterface != nil {
		endpoints, err := buildEndpointsFromInputInterface(componentName, req.InputInterface, req.AgentType)
		if err != nil {
			return nil, fmt.Errorf("failed to build endpoints: %w", err)
		}
		a2aBasePath := req.InputInterface.BasePath
		if legacyPath := savedLegacyA2AEndpointPath(existingParams); legacyPath != "" &&
			utils.IsA2AAgentSubType(req.AgentType.SubType) && (a2aBasePath == "" || a2aBasePath == legacyPath) {
			endpoints[0]["basePath"] = legacyPath
			a2aBasePath = ""
		}
		existingParams["endpoints"] = endpoints
		setA2ABasePathWorkflowParameter(existingParams, req.AgentType.SubType, a2aBasePath)
	}

	// Replace the saved health checks if sent; keep them if not
	setHealthChecksWorkflowParameter(existingParams, req.HealthChecks)
	// Replace the saved image scan setting if sent; keep it if not
	setImageScanWorkflowParameter(existingParams, req.ImageScan)

	return existingParams, nil
}

// savedLegacyA2AEndpointPath is the path on the saved endpoint of an A2A agent created through the API before the base
// path existed, which its upstream is forwarded to; empty for "/", none, or an agent already on the a2aBasePath model.
// A save that sets no base path, or resends this one (the agent reads back none, but a client may replay the path it
// created the agent with), keeps it, so the agent's next build still serves there; any other base path moves the
// agent to the a2aBasePath model.
func savedLegacyA2AEndpointPath(params map[string]any) string {
	if a2aBasePathFromWorkflowParameters(params) != "" {
		return ""
	}
	endpoints, _ := params["endpoints"].([]any)
	if len(endpoints) == 0 {
		return ""
	}
	endpoint, _ := endpoints[0].(map[string]any)
	path, _ := endpoint["basePath"].(string)
	if path == "/" {
		return ""
	}
	return path
}

// buildEndpointsFromInputInterface builds endpoint configuration from InputInterface
// For chat-api agents, uses default port from config; for custom-api, uses the provided port
func buildEndpointsFromInputInterface(componentName string, inputInterface *InputInterfaceConfig, agentType AgentTypeConfig) ([]map[string]any, error) {
	var port int32
	var basePath string

	// Use default port and basePath for chat-api agents, similar to buildEndpoints in components.go.
	// custom-api and a2a-agent both carry their own port and base path.
	if agentType.Type == string(utils.AgentTypeAPI) && agentType.SubType == string(utils.AgentSubTypeChatAPI) {
		port = int32(config.GetConfig().DefaultChatAPI.DefaultHTTPPort)
		basePath = config.GetConfig().DefaultChatAPI.DefaultBasePath
	} else {
		port = inputInterface.Port
		basePath = inputInterface.BasePath
	}
	// As at create: an A2A endpoint's basePath is "/", and the agent's base path is the a2aBasePath parameter.
	if utils.IsA2AAgentSubType(agentType.SubType) {
		basePath = "/"
	}

	endpoints := []map[string]any{
		{
			"name":       AgentEndpointName(componentName),
			"type":       inputInterface.Type,
			"port":       port,
			"basePath":   basePath,
			"visibility": DefaultEndpointVisibility,
		},
	}

	if inputInterface.SchemaPath != "" {
		endpoints[0]["schemaFilePath"] = inputInterface.SchemaPath
		endpoints[0]["schemaType"] = SchemaTypeOpenAPI
	}
	return endpoints, nil
}

// toWorkflowRunBuild converts a gen.WorkflowRun to models.BuildResponse
func toWorkflowRunBuild(run *gen.WorkflowRun, componentName, projectName string) (*models.BuildResponse, error) {
	var workflowConfig *gen.WorkflowRunConfig
	if run.Spec != nil {
		workflowConfig = &run.Spec.Workflow
	}

	// Extract language from labels
	language := getLabel(run.Metadata.Labels, string(LabelKeyAgentLanguage))
	languageVersion, runCommand, _, err := extractWorkflowRunParameters(workflowConfig, language)
	if err != nil {
		return nil, fmt.Errorf("failed to extract build parameters: %w", err)
	}

	// Extract status from conditions
	status := extractWorkflowRunStatus(run)

	var startedAt, createdAt time.Time
	if run.Status != nil && run.Status.StartedAt != nil {
		startedAt = *run.Status.StartedAt
	}
	if run.Metadata.CreationTimestamp != nil {
		createdAt = *run.Metadata.CreationTimestamp
	}
	if startedAt.IsZero() {
		startedAt = createdAt
	}

	build := &models.BuildResponse{
		UUID:        utils.StrPointerAsStr(run.Metadata.Uid, ""),
		Name:        run.Metadata.Name,
		AgentName:   componentName,
		ProjectName: projectName,
		Status:      status,
		StartedAt:   startedAt,
		ImageId:     imageIDFromWorkflowRunWorkloadAnnotation(run),
		BuildParameters: models.BuildParameters{
			Language:        language,
			LanguageVersion: languageVersion,
			RunCommand:      runCommand,
		},
	}

	// Extract repo details from workflow parameters (nested repository format)
	if workflowConfig != nil && workflowConfig.Parameters != nil {
		params := *workflowConfig.Parameters
		if repo, ok := params["repository"].(map[string]interface{}); ok {
			if url, ok := repo["url"].(string); ok {
				build.BuildParameters.RepoUrl = url
			}
			if appPath, ok := repo["appPath"].(string); ok {
				build.BuildParameters.AppPath = appPath
			}
			if revision, ok := repo["revision"].(map[string]interface{}); ok {
				if branch, ok := revision["branch"].(string); ok {
					build.BuildParameters.Branch = branch
				}
				if commit, ok := revision["commit"].(string); ok && commit != "" {
					build.BuildParameters.CommitID = utils.ToShortSHA(commit)
				}
			}
		}
		if docker, ok := params["docker"].(map[string]interface{}); ok {
			if filePath, ok := docker["filePath"].(string); ok {
				filePath = path.Clean(filePath)
				if build.BuildParameters.AppPath != "" {
					filePath = strings.TrimPrefix(filePath, path.Clean(build.BuildParameters.AppPath))
				}
				build.BuildParameters.DockerfilePath = filePath
			}
		}
		// The health checks this build recorded when it started. One that can't be read is left
		// out, as when reading the agent, so the build is still listed.
		healthChecks, err := healthChecksFromWorkflowParameters(params)
		if err != nil {
			slog.Warn("failed to read a build's health checks", "build", run.Metadata.Name, "error", err)
		}
		build.HealthChecks = healthChecks
		build.A2ABasePath = a2aBasePathFromWorkflowParameters(params)
	}

	return build, nil
}

// imageIDFromWorkflowRunWorkloadAnnotation returns the OCI image reference from the WorkflowRun
// annotation written when the workload CR is generated (publish + generate-workload steps).
func imageIDFromWorkflowRunWorkloadAnnotation(run *gen.WorkflowRun) string {
	if run == nil || run.Metadata.Annotations == nil {
		return ""
	}
	raw, ok := (*run.Metadata.Annotations)[workflowRunWorkloadAnnotationKey]
	if !ok || raw == "" {
		return ""
	}
	var workload map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &workload); err != nil {
		return ""
	}
	return extractImageFromWorkloadMap(workload)
}

// schemaContentFromWorkflowRunWorkloadAnnotation returns the resolved endpoint schema content
// from the WorkflowRun workload annotation. The generate-workload step inlines the schema into
// the workload endpoint spec — reading the git file at schemaFilePath for custom agents — so
// this annotation is the per-build source of truth for schema content across both chat and
// custom agents. Returns the content of the first endpoint that carries one.
func schemaContentFromWorkflowRunWorkloadAnnotation(run *gen.WorkflowRun) string {
	if run == nil || run.Metadata.Annotations == nil {
		return ""
	}
	raw, ok := (*run.Metadata.Annotations)[workflowRunWorkloadAnnotationKey]
	if !ok || raw == "" {
		return ""
	}
	var workload map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &workload); err != nil {
		slog.Warn("failed to unmarshal workload annotation for schema content", "workflowRun", run.Metadata.Name, "error", err)
		return ""
	}
	endpoints, found, err := unstructured.NestedMap(workload, "spec", "endpoints")
	if err != nil || !found {
		slog.Warn("no endpoints found in workload annotation for schema content", "workflowRun", run.Metadata.Name, "error", err)
		return ""
	}
	for _, ep := range endpoints {
		epMap, ok := ep.(map[string]interface{})
		if !ok {
			continue
		}
		if content, ok, _ := unstructured.NestedString(epMap, "schema", "content"); ok && content != "" {
			return content
		}
	}
	slog.Warn("schema content is empty in workload annotation endpoints", "workflowRun", run.Metadata.Name)
	return ""
}

// toBuildDetailsResponse converts a gen.WorkflowRun to models.BuildDetailsResponse
func toBuildDetailsResponse(run *gen.WorkflowRun, componentName, projectName string) (*models.BuildDetailsResponse, error) {
	build, err := toWorkflowRunBuild(run, componentName, projectName)
	if err != nil {
		return nil, fmt.Errorf("failed to build response: %w", err)
	}

	// Extract status from conditions
	status := extractWorkflowRunStatus(run)

	// Extract inputInterface from workflow parameters
	var workflowConfig *gen.WorkflowRunConfig
	if run.Spec != nil {
		workflowConfig = &run.Spec.Workflow
	}
	// Extract language from labels
	language := getLabel(run.Metadata.Labels, string(LabelKeyAgentLanguage))
	_, _, inputInterface, err := extractWorkflowRunParameters(workflowConfig, language)
	if err != nil {
		return nil, fmt.Errorf("failed to extract workflow parameters: %w", err)
	}

	details := &models.BuildDetailsResponse{
		BuildResponse:  *build,
		InputInterface: inputInterface,
	}

	// Populate schema content from the resolved workload annotation. For custom agents the
	// WorkflowRun params carry only schemaFilePath; the generate-workload step resolves that
	// file into the workload endpoint schema, so the annotation is the per-build content source.
	// Chat agents already carry inline content in params, so only fill when it's missing.
	if details.InputInterface != nil && (details.InputInterface.Schema == nil || details.InputInterface.Schema.Content == "") {
		if content := schemaContentFromWorkflowRunWorkloadAnnotation(run); content != "" {
			if details.InputInterface.Schema == nil {
				details.InputInterface.Schema = &models.InputInterfaceSchema{}
			}
			details.InputInterface.Schema.Content = content
		}
	}

	// Map status to build steps
	details.Steps = mapStatusToBuildSteps(status)

	// Calculate build completion percentage
	if percentage := calculateBuildPercentage(details.Steps); percentage != nil {
		details.Percent = *percentage
	}

	return details, nil
}

// Initiated → Triggered → Running → Succeeded → Completed
func mapStatusToBuildSteps(apiStatus string) []models.BuildStep {
	steps := []models.BuildStep{
		{Type: string(BuildStatusInitiated), Status: string(BuildStepStatusSucceeded), Message: "Build initiated"},
		{Type: string(BuildStatusTriggered), Status: string(BuildStepStatusPending)},
		{Type: string(BuildStatusRunning), Status: string(BuildStepStatusPending)},
		{Type: string(BuildStatusSucceeded), Status: string(BuildStepStatusPending)},
		{Type: string(BuildStatusCompleted), Status: string(BuildStepStatusPending)},
	}

	switch apiStatus {
	// workflow succeeded AND the workload CR was successfully created/updated
	case WorkflowStatusCompleted:
		steps[StepIndexTriggered] = models.BuildStep{Type: string(BuildStatusTriggered), Status: string(BuildStepStatusSucceeded), Message: "Build triggered"}
		steps[StepIndexRunning] = models.BuildStep{Type: string(BuildStatusRunning), Status: string(BuildStepStatusSucceeded), Message: "Build execution finished"}
		steps[StepIndexCompleted] = models.BuildStep{Type: string(BuildStatusSucceeded), Status: string(BuildStepStatusSucceeded), Message: "Build workflow completed successfully"}
		steps[StepIndexWorkloadUpdated] = models.BuildStep{Type: string(BuildStatusCompleted), Status: string(BuildStepStatusSucceeded), Message: "Workload updated successfully"}
	// The workflow itself has completed, but the workload CR may not have been updated yet
	case WorkflowStatusSucceeded:
		steps[StepIndexTriggered] = models.BuildStep{Type: string(BuildStatusTriggered), Status: string(BuildStepStatusSucceeded), Message: "Build triggered"}
		steps[StepIndexRunning] = models.BuildStep{Type: string(BuildStatusRunning), Status: string(BuildStepStatusSucceeded), Message: "Build execution finished"}
		steps[StepIndexCompleted] = models.BuildStep{Type: string(BuildStatusSucceeded), Status: string(BuildStepStatusSucceeded), Message: "Build workflow completed successfully"}
		steps[StepIndexWorkloadUpdated] = models.BuildStep{Type: string(BuildStatusCompleted), Status: string(BuildStepStatusRunning), Message: "Updating workload"}
	case WorkflowStatusRunning:
		steps[StepIndexTriggered] = models.BuildStep{Type: string(BuildStatusTriggered), Status: string(BuildStepStatusSucceeded), Message: "Build triggered"}
		steps[StepIndexRunning] = models.BuildStep{Type: string(BuildStatusRunning), Status: string(BuildStepStatusRunning), Message: "Build running"}
	case WorkflowStatusPending:
		steps[StepIndexTriggered] = models.BuildStep{Type: string(BuildStatusTriggered), Status: string(BuildStepStatusSucceeded), Message: "Build triggered"}
	case WorkflowStatusFailed:
		steps[StepIndexTriggered] = models.BuildStep{Type: string(BuildStatusTriggered), Status: string(BuildStepStatusSucceeded), Message: "Build triggered"}
		steps[StepIndexRunning] = models.BuildStep{Type: string(BuildStatusRunning), Status: string(BuildStepStatusSucceeded), Message: "Build execution finished"}
		steps[StepIndexCompleted] = models.BuildStep{Type: string(BuildStatusSucceeded), Status: string(BuildStepStatusFailed), Message: "Build workflow failed"}
		steps[StepIndexWorkloadUpdated] = models.BuildStep{Type: string(BuildStatusCompleted), Status: string(BuildStepStatusPending), Message: "Workload update skipped"}
	}

	return steps
}

// calculateBuildPercentage determines completion percentage based on build steps.
// Each completed step advances the percentage; a running step counts as half.
func calculateBuildPercentage(steps []models.BuildStep) *float32 {
	percentage := float32(0)
	totalSteps := float32(len(steps))

	if totalSteps == 0 {
		return &percentage
	}

	completedSteps := float32(0)

	for _, step := range steps {
		if step.Status == string(BuildStepStatusSucceeded) {
			completedSteps++
		} else if step.Status == string(BuildStepStatusRunning) {
			// Running step counts as 0.5 completed
			completedSteps += 0.5
			break // Don't count subsequent steps
		} else if step.Status == string(BuildStepStatusFailed) {
			// If failed, stop counting and return current percentage
			break
		} else {
			// Pending steps, stop counting
			break
		}
	}

	percentage = (completedSteps / totalSteps) * 100
	return &percentage
}

// extractWorkflowRunParameters extracts language, languageVersion, runCommand and inputInterface
// from the WorkflowRunConfig parameters map.
func extractWorkflowRunParameters(workflow *gen.WorkflowRunConfig, language string) (string, string, *models.InputInterface, error) {
	if workflow == nil || workflow.Parameters == nil {
		return "", "", nil, nil
	}
	return extractParamsFromMap(*workflow.Parameters, language)
}

// extractParamsFromMap extracts build parameters from a parameters map
func extractParamsFromMap(params map[string]interface{}, language string) (string, string, *models.InputInterface, error) {
	// Marshal the parameters map to JSON, then unmarshal to our struct
	paramsJSON, err := json.Marshal(params)
	if err != nil {
		return "", "", nil, fmt.Errorf("failed to marshal workflow parameters: %w", err)
	}

	var wfParams workflowParameters
	if err := json.Unmarshal(paramsJSON, &wfParams); err != nil {
		return "", "", nil, fmt.Errorf("failed to unmarshal workflow parameters: %w", err)
	}

	var languageVersion, runCommand string

	// Extract from buildEnv array
	if len(wfParams.BuildEnv) > 0 {
		versionEnvVar := getLanguageVersionEnvVariable(language)
		for _, env := range wfParams.BuildEnv {
			// Check if this is the version env var for this language
			if env.Name != "" && env.Name == versionEnvVar {
				languageVersion = env.Value
			}
			// Check for Google entrypoint
			if env.Name == BuildEnvGoogleEntrypoint {
				runCommand = env.Value
			}
		}
	}

	// Extract inputInterface from endpoints
	var inputInterface *models.InputInterface
	if len(wfParams.Endpoints) > 0 {
		endpoint := wfParams.Endpoints[0]
		inputInterface = &models.InputInterface{
			Type:       endpoint.Type,
			Port:       endpoint.Port,
			BasePath:   endpoint.BasePath,
			Visibility: endpoint.Visibility,
		}
		if endpoint.SchemaFilePath != "" {
			inputInterface.Schema = &models.InputInterfaceSchema{
				Path: endpoint.SchemaFilePath,
			}
		}
	}

	return languageVersion, runCommand, inputInterface, nil
}

// extractWorkflowRunStatus extracts the overall status from WorkflowRun conditions
func extractWorkflowRunStatus(run *gen.WorkflowRun) string {
	if run.Status == nil || run.Status.Conditions == nil {
		return WorkflowStatusPending
	}

	// Scan all conditions and set flags (order-independent)
	var (
		isCompleted          bool
		completedWithSuccess bool
		isSucceeded          bool
		isFailed             bool
		isRunning            bool
	)

	for _, cond := range *run.Status.Conditions {
		if cond.Status != "True" {
			continue
		}
		switch cond.Type {
		case WorkflowConditionCompleted:
			isCompleted = true
			completedWithSuccess = cond.Reason == WorkflowReasonSucceeded
		case WorkflowConditionSucceeded:
			isSucceeded = true
		case WorkflowConditionFailed:
			isFailed = true
		case WorkflowConditionRunning:
			isRunning = true
		}
	}

	// Determine status with correct precedence (terminal states before running)
	if isCompleted {
		if completedWithSuccess {
			return WorkflowStatusCompleted
		}
		return WorkflowStatusFailed
	}
	if isSucceeded {
		return WorkflowStatusSucceeded
	}
	if isFailed {
		return WorkflowStatusFailed
	}
	if isRunning {
		return WorkflowStatusRunning
	}

	return WorkflowStatusPending
}
