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
	"slices"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
)

// Helper functions to convert between spec and models MonitorEvaluator types

// convertSpecEvaluatorsToModels converts []spec.MonitorEvaluator to []models.MonitorEvaluator
func convertSpecEvaluatorsToModels(specEvals []spec.MonitorEvaluator) []models.MonitorEvaluator {
	if len(specEvals) == 0 {
		return []models.MonitorEvaluator{}
	}
	modelsEvals := make([]models.MonitorEvaluator, len(specEvals))
	for i, eval := range specEvals {
		modelsEvals[i] = models.MonitorEvaluator{
			Identifier:  eval.Identifier,
			DisplayName: eval.DisplayName,
			Config:      eval.Config,
		}
	}
	return modelsEvals
}

// convertModelsEvaluatorsToSpec converts []models.MonitorEvaluator to []spec.MonitorEvaluator
func convertModelsEvaluatorsToSpec(modelsEvals []models.MonitorEvaluator) []spec.MonitorEvaluator {
	if len(modelsEvals) == 0 {
		return []spec.MonitorEvaluator{}
	}
	specEvals := make([]spec.MonitorEvaluator, len(modelsEvals))
	for i, eval := range modelsEvals {
		specEvals[i] = spec.MonitorEvaluator{
			Identifier:  eval.Identifier,
			DisplayName: eval.DisplayName,
			Config:      eval.Config,
		}
	}
	return specEvals
}

func ConvertToAgentListResponse(components []*models.AgentResponse) []spec.AgentResponse {
	if len(components) == 0 {
		return []spec.AgentResponse{}
	}
	responses := make([]spec.AgentResponse, len(components))
	for i, component := range components {
		responses[i] = ConvertToAgentResponse(component)
	}
	return responses
}

func ConvertToAgentSummaryListResponse(summaries []*models.AgentSummary) []spec.AgentSummary {
	responses := make([]spec.AgentSummary, len(summaries))
	for i, summary := range summaries {
		responses[i] = spec.AgentSummary{
			Name:               summary.Name,
			DisplayName:        summary.DisplayName,
			ProjectName:        summary.ProjectName,
			ProjectDisplayName: summary.ProjectDisplayName,
		}
		if summary.Registry != nil {
			registry := convertToAgentRegistryRecord(summary.Registry)
			responses[i].Registry = &registry
		}
	}
	return responses
}

// convertToAgentRegistryRecord maps an agent's registry record to its API shape;
// empty optional strings are left out.
func convertToAgentRegistryRecord(record *models.AgentRegistryRecord) spec.AgentRegistryRecord {
	out := spec.AgentRegistryRecord{
		Hosting:      record.Hosting,
		Labels:       record.Labels,
		CreatedAt:    record.CreatedAt,
		Environments: convertToAgentRegistryEnvironments(record.Environments),
	}
	if record.Description != "" {
		out.Description = &record.Description
	}
	if record.Interface != "" {
		out.Interface = &record.Interface
	}
	if record.KindName != "" {
		out.KindName = &record.KindName
	}
	if record.KindVersion != "" {
		out.KindVersion = &record.KindVersion
	}
	if record.CreatedBy != nil {
		out.CreatedBy = &spec.AgentRegistryCreatedBy{
			Id:          record.CreatedBy.ID,
			DisplayName: record.CreatedBy.Display,
		}
	}
	return out
}

// convertToAgentRegistryEnvironments maps an agent's registry environments to their API shape.
func convertToAgentRegistryEnvironments(envs []models.AgentRegistryEnvironment) []spec.AgentRegistryEnvironment {
	out := make([]spec.AgentRegistryEnvironment, len(envs))
	for i, env := range envs {
		out[i] = spec.AgentRegistryEnvironment{
			Name:             env.Name,
			DisplayName:      env.DisplayName,
			IsProduction:     env.IsProduction,
			DeploymentStatus: env.DeploymentStatus,
			LastDeployedAt:   env.LastDeployedAt,
			LlmProviders:     convertToAgentRegistryResourceRefs(env.LLMProviders),
			McpServers:       convertToAgentRegistryResourceRefs(env.MCPServers),
			Governance:       convertToAgentRegistryGovernance(env.Governance),
		}
	}
	return out
}

func convertToAgentRegistryResourceRefs(refs []models.AgentRegistryResourceRef) []spec.AgentRegistryResourceRef {
	out := make([]spec.AgentRegistryResourceRef, len(refs))
	for i, ref := range refs {
		out[i] = spec.AgentRegistryResourceRef{Id: ref.ID, DisplayName: ref.DisplayName, Tools: ref.Tools}
	}
	return out
}

func convertToAgentRegistryGovernance(governance *models.AgentRegistryGovernance) *spec.AgentRegistryGovernance {
	if governance == nil {
		return nil
	}
	out := &spec.AgentRegistryGovernance{
		LlmConfigurations: make([]spec.AgentRegistryLLMConfiguration, len(governance.LLMConfigurations)),
		Monitors:          make([]spec.AgentRegistryMonitor, len(governance.Monitors)),
	}
	if governance.InboundSecurity != nil {
		out.InboundSecurity = &spec.AgentRegistryInboundSecurity{
			ApiKey: governance.InboundSecurity.APIKey,
			Oauth:  governance.InboundSecurity.OAuth,
		}
	}
	for i, c := range governance.LLMConfigurations {
		out.LlmConfigurations[i] = spec.AgentRegistryLLMConfiguration{
			Name:       c.Name,
			Provider:   spec.AgentRegistryResourceRef{Id: c.Provider.ID, DisplayName: c.Provider.DisplayName},
			Guardrails: c.Guardrails,
		}
	}
	if governance.AgentIDStatus != "" {
		out.AgentIdStatus = &governance.AgentIDStatus
	}
	if len(governance.Unavailable) > 0 {
		out.Unavailable = governance.Unavailable
	}
	for i, monitor := range governance.Monitors {
		out.Monitors[i] = spec.AgentRegistryMonitor{Name: monitor.Name, DisplayName: monitor.DisplayName, Status: monitor.Status}
	}
	if governance.A2ASkills != nil {
		out.A2aSkills = make([]spec.AgentRegistryA2ASkill, len(governance.A2ASkills))
		for i, skill := range governance.A2ASkills {
			out.A2aSkills[i] = spec.AgentRegistryA2ASkill{Id: skill.ID, Name: skill.Name, Tags: skill.Tags}
			if skill.Description != "" {
				out.A2aSkills[i].Description = &governance.A2ASkills[i].Description
			}
		}
	}
	return out
}

func ConvertToAgentResponse(component *models.AgentResponse) spec.AgentResponse {
	if component == nil {
		return spec.AgentResponse{}
	}

	var response spec.AgentResponse
	if component.Provisioning.Type == string(InternalAgent) {
		response = convertToInternalAgentResponse(component)
	} else {
		response = convertToExternalAgentResponse(component)
	}
	// Set only for the registry view (GET agent with view=registry).
	if component.Registry != nil {
		response.Registry = &spec.AgentRegistryDetail{
			Environments: convertToAgentRegistryEnvironments(component.Registry.Environments),
		}
		if component.Registry.ProjectDisplayName != "" {
			response.Registry.ProjectDisplayName = &component.Registry.ProjectDisplayName
		}
	}
	return response
}

func convertToInternalAgentResponse(component *models.AgentResponse) spec.AgentResponse {
	repoConfig := &spec.RepositoryConfig{
		Url:     component.Provisioning.Repository.Url,
		Branch:  component.Provisioning.Repository.Branch,
		AppPath: component.Provisioning.Repository.AppPath,
	}
	if component.Provisioning.Repository.SecretRef != "" {
		repoConfig.SetSecretRef(component.Provisioning.Repository.SecretRef)
	} else {
		repoConfig.SecretRef.Set(nil) // explicitly set to null for public repos
	}

	response := spec.AgentResponse{
		Uuid:        component.UUID,
		Name:        component.Name,
		DisplayName: component.DisplayName,
		Description: component.Description,
		ProjectName: component.ProjectName,
		CreatedAt:   component.CreatedAt,
		Status:      &component.Status,
		Provisioning: spec.Provisioning{
			Type:       component.Provisioning.Type,
			Repository: repoConfig,
		},
		AgentType: spec.AgentType{
			Type:    component.Type.Type,
			SubType: &component.Type.SubType,
		},
		InputInterface: convertToInputInterface(component.InputInterface),
		HealthChecks:   convertToHealthChecks(component.HealthChecks),
		ImageScan:      convertToImageScan(component.ImageScan),
		Build:          convertToBuild(component.Build),
		Configurations: convertToConfigurations(component.Configurations),
		KindName: func() *string {
			if component.KindName == "" {
				return nil
			}
			return &component.KindName
		}(),
		// Absent for source-built agents, and for kind-sourced agents created
		// before the version was recorded on the component.
		KindVersion: func() *string {
			if component.KindVersion == "" {
				return nil
			}
			return &component.KindVersion
		}(),
		CreatedBy: convertToCreatedBy(component.CreatedBy),
	}
	if len(component.Labels) > 0 {
		response.SetLabels(component.Labels)
	}
	return response
}

// convertToCreatedBy maps the best-effort agent-creator info resolved in
// AgentManagerService.GetAgent onto the wire type. Nil when unresolved.
func convertToCreatedBy(createdBy *models.AgentCreatedBy) *spec.AgentCreatedBy {
	if createdBy == nil {
		return nil
	}
	result := &spec.AgentCreatedBy{Id: createdBy.ID}
	if createdBy.Display != "" {
		result.Display = &createdBy.Display
	}
	return result
}

func convertToConfigurations(configs *models.Configurations) *spec.Configurations {
	if configs == nil {
		return nil
	}
	result := &spec.Configurations{
		EnableAutoInstrumentation: configs.EnableAutoInstrumentation,
		EnableApiKeySecurity:      configs.EnableApiKeySecurity,
		EnableOAuthSecurity:       configs.EnableOAuthSecurity,
		ResilienceTimeoutSeconds:  configs.ResilienceTimeoutSeconds,
	}
	// Surface the pinned AMP instrumentation version on reads so the deploy/promote
	// UI shows the currently-applied version instead of falling back to the platform
	// default. Left unset (omitted) when the agent has no pin.
	if configs.InstrumentationVersion != nil {
		result.InstrumentationVersion.Set(configs.InstrumentationVersion)
	}
	if configs.CorsConfig != nil {
		corsConfig := spec.CORSConfig{
			Enabled:          configs.CorsConfig.Enabled,
			AllowOrigin:      configs.CorsConfig.AllowOrigin,
			AllowMethods:     configs.CorsConfig.AllowMethods,
			AllowHeaders:     configs.CorsConfig.AllowHeaders,
			AllowCredentials: configs.CorsConfig.AllowCredentials,
		}
		result.CorsConfig = &corsConfig
	}
	if configs.OAuthConfig != nil {
		oauthConfig := spec.OAuthConfig{
			Issuers:          configs.OAuthConfig.Issuers,
			Audiences:        configs.OAuthConfig.Audiences,
			HeaderName:       &configs.OAuthConfig.HeaderName,
			AuthHeaderPrefix: &configs.OAuthConfig.AuthHeaderPrefix,
			ForwardToken:     &configs.OAuthConfig.ForwardToken,
		}
		result.OauthConfig = &oauthConfig
	}
	return result
}

// PopulateConfigurationResponseFromAgentConfig fills the per-environment tracing, CORS, and
// endpoint-authentication fields on a ConfigurationResponse from the agent_configs row. Unlike
// GetAgent (lowest-environment only), this lets the console seed the drawer per environment. No-op
// when cfg is nil ("no config persisted yet").
func PopulateConfigurationResponseFromAgentConfig(resp *spec.ConfigurationResponse, cfg *models.AgentConfig) {
	if resp == nil || cfg == nil {
		return
	}
	resp.EnableAutoInstrumentation = spec.PtrBool(cfg.EnableAutoInstrumentation)
	resp.InstrumentationVersion = cfg.InstrumentationVersion
	resp.EnableApiKeySecurity = spec.PtrBool(cfg.EnableApiKeySecurity)
	resp.EnableOAuthSecurity = spec.PtrBool(cfg.EnableOAuthSecurity)
	resp.ResilienceTimeoutSeconds = cfg.ResilienceTimeoutSeconds
	resp.CorsConfig = &spec.CORSConfig{
		Enabled:          spec.PtrBool(cfg.CORSEnabled),
		AllowOrigin:      cfg.CORSAllowOrigins,
		AllowMethods:     cfg.CORSAllowMethods,
		AllowHeaders:     cfg.CORSAllowHeaders,
		AllowCredentials: spec.PtrBool(cfg.CORSAllowCredentials),
	}
	resp.OauthConfig = &spec.OAuthConfig{
		Issuers:          cfg.OAuthIssuers,
		Audiences:        cfg.OAuthAudiences,
		HeaderName:       &cfg.OAuthHeaderName,
		AuthHeaderPrefix: &cfg.OAuthAuthHeaderPrefix,
		ForwardToken:     &cfg.OAuthForwardToken,
	}
	card := cfg.EffectiveCardCORS()
	resp.AgentCardCorsConfig = &spec.AgentCardCORSConfig{
		Inherit:          spec.PtrBool(card.Inherited),
		Enabled:          spec.PtrBool(card.Enabled),
		AllowOrigin:      card.AllowOrigins,
		AllowHeaders:     card.AllowHeaders,
		AllowCredentials: spec.PtrBool(card.AllowCredentials),
	}
}

func convertToExternalAgentResponse(component *models.AgentResponse) spec.AgentResponse {
	response := spec.AgentResponse{
		Uuid:        component.UUID,
		Name:        component.Name,
		DisplayName: component.DisplayName,
		Description: component.Description,
		ProjectName: component.ProjectName,
		CreatedAt:   component.CreatedAt,
		Status:      &component.Status,
		Provisioning: spec.Provisioning{
			Type: component.Provisioning.Type,
		},
		AgentType: spec.AgentType{
			Type: component.Type.Type,
		},
		CreatedBy: convertToCreatedBy(component.CreatedBy),
	}
	if len(component.Labels) > 0 {
		response.SetLabels(component.Labels)
	}
	return response
}

func ConvertToBuildResponse(build *models.BuildResponse) spec.BuildResponse {
	if build == nil {
		return spec.BuildResponse{}
	}
	return spec.BuildResponse{
		BuildId:         &build.UUID,
		AgentName:       build.AgentName,
		ProjectName:     build.ProjectName,
		Status:          &build.Status,
		StartedAt:       build.StartedAt,
		ImageId:         &build.ImageId,
		BuildName:       build.Name,
		EndedAt:         build.EndedAt,
		BuildParameters: convertToBuildParameters(build.BuildParameters),
		// The checks this build runs with wherever it is deployed; nil when it recorded none.
		HealthChecks: convertToHealthChecks(build.HealthChecks),
	}
}

func convertToBuildParameters(params models.BuildParameters) spec.BuildParameters {
	bp := spec.BuildParameters{
		CommitId:        params.CommitID,
		Branch:          params.Branch,
		RepoUrl:         params.RepoUrl,
		AppPath:         params.AppPath,
		Language:        params.Language,
		LanguageVersion: params.LanguageVersion,
		RunCommand:      params.RunCommand,
	}
	if params.DockerfilePath != "" {
		bp.DockerfilePath = spec.PtrString(params.DockerfilePath)
	}
	return bp
}

func ConvertToBuildListResponse(builds []*models.BuildResponse) []spec.BuildResponse {
	if len(builds) == 0 {
		return []spec.BuildResponse{}
	}
	responses := make([]spec.BuildResponse, len(builds))
	for i, build := range builds {
		responses[i] = ConvertToBuildResponse(build)
	}
	return responses
}

func ConvertToBuildDetailsResponse(buildDetails *models.BuildDetailsResponse) spec.BuildDetailsResponse {
	if buildDetails == nil {
		return spec.BuildDetailsResponse{}
	}

	steps := make([]spec.BuildStep, len(buildDetails.Steps))
	for i, step := range buildDetails.Steps {
		steps[i] = spec.BuildStep{
			Type:       step.Type,
			Status:     step.Status,
			Message:    step.Message,
			StartedAt:  step.StartedAt,
			FinishedAt: step.FinishedAt,
		}
	}

	response := spec.BuildDetailsResponse{
		BuildId:         &buildDetails.UUID,
		AgentName:       buildDetails.AgentName,
		ProjectName:     buildDetails.ProjectName,
		Status:          &buildDetails.Status,
		StartedAt:       buildDetails.StartedAt,
		ImageId:         &buildDetails.ImageId,
		BuildName:       buildDetails.Name,
		Percent:         &buildDetails.Percent,
		Steps:           steps,
		DurationSeconds: &buildDetails.DurationSeconds,
		EndedAt:         buildDetails.EndedAt,
		BuildParameters: convertToBuildParameters(buildDetails.BuildParameters),
		HealthChecks:    convertToHealthChecks(buildDetails.HealthChecks),
		InputInterface:  convertToInputInterface(buildDetails.InputInterface),
	}

	return response
}

// convertToHealthChecks converts the saved health checks to the API response. Nil stays nil,
// meaning none are saved.
func convertToHealthChecks(healthChecks *models.HealthChecks) *spec.HealthChecks {
	if healthChecks == nil {
		return nil
	}
	return &spec.HealthChecks{
		Startup:   convertToHealthCheck(healthChecks.Startup),
		Readiness: convertToHealthCheck(healthChecks.Readiness),
		Liveness:  convertToHealthCheck(healthChecks.Liveness),
	}
}

// convertToImageScan converts the saved image scan setting to the API response. Nil stays nil,
// meaning none is saved.
func convertToImageScan(imageScan *models.ImageScan) *spec.ImageScan {
	if imageScan == nil {
		return nil
	}
	return &spec.ImageScan{
		FailBuild: imageScan.FailBuild,
		Severity:  imageScan.Severity,
	}
}

func convertToHealthCheck(healthCheck *models.HealthCheck) *spec.HealthCheck {
	if healthCheck == nil {
		return nil
	}
	return &spec.HealthCheck{
		Enabled:             healthCheck.Enabled,
		Type:                healthCheck.Type,
		Path:                healthCheck.Path,
		Port:                healthCheck.Port,
		InitialDelaySeconds: healthCheck.InitialDelaySeconds,
		PeriodSeconds:       healthCheck.PeriodSeconds,
		TimeoutSeconds:      healthCheck.TimeoutSeconds,
		FailureThreshold:    healthCheck.FailureThreshold,
	}
}

func convertToInputInterface(input *models.InputInterface) *spec.InputInterface {
	if input == nil {
		return nil
	}

	result := &spec.InputInterface{
		Type: input.Type,
		Port: &input.Port,
	}

	if input.Schema != nil {
		result.Schema = &spec.InputInterfaceSchema{}
		if input.Schema.Path != "" {
			result.Schema.Path = &input.Schema.Path
		}
		if input.Schema.Content != "" {
			result.Schema.Content = &input.Schema.Content
		}
	}
	if input.BasePath != "" {
		result.BasePath = &input.BasePath
	}

	return result
}

func convertToBuild(build *models.Build) *spec.Build {
	if build == nil {
		return nil
	}

	if build.Buildpack != nil {
		return &spec.Build{
			BuildpackBuild: &spec.BuildpackBuild{
				Type: build.Type,
				Buildpack: spec.BuildpackConfig{
					Language:        build.Buildpack.Language,
					LanguageVersion: &build.Buildpack.LanguageVersion,
					RunCommand:      &build.Buildpack.RunCommand,
				},
			},
		}
	} else if build.Docker != nil {
		return &spec.Build{
			DockerBuild: &spec.DockerBuild{
				Type: build.Type,
				Docker: spec.DockerConfig{
					DockerfilePath: build.Docker.DockerfilePath,
				},
			},
		}
	}

	return nil
}

func ConvertToDeploymentDetailsResponse(deploymentDetails []*models.DeploymentResponse) map[string]spec.DeploymentDetailsResponse {
	result := make(map[string]spec.DeploymentDetailsResponse)

	if len(deploymentDetails) == 0 {
		return result
	}

	for _, deployment := range deploymentDetails {
		// Convert model endpoints to spec endpoints
		endpoints := make([]spec.DeploymentEndpoint, len(deployment.Endpoints))
		for i, endpoint := range deployment.Endpoints {
			endpoints[i] = spec.DeploymentEndpoint{
				Name:       endpoint.Name,
				Visibility: endpoint.Visibility,
				Url:        endpoint.URL,
			}
		}

		// Create the deployment details response
		var envDisplayName *string
		if deployment.EnvironmentDisplayName != "" {
			envDisplayName = &deployment.EnvironmentDisplayName
		}

		deploymentResponse := spec.DeploymentDetailsResponse{
			ImageId:                deployment.ImageId,
			Status:                 deployment.Status,
			LastDeployed:           deployment.LastDeployedAt,
			Endpoints:              endpoints,
			EnvironmentDisplayName: envDisplayName,
			KindVersion:            stringToPtr(deployment.KindVersion),
			GatewayStatus:          stringToPtr(deployment.GatewayStatus),
			GatewayStatusReason:    stringToPtr(deployment.GatewayStatusReason),
			HealthChecks:           convertToHealthChecks(deployment.HealthChecks),
		}

		// Add to result map with environment name as key
		result[deployment.Environment] = deploymentResponse
	}

	return result
}

func ConvertToAgentEndpointResponse(endpointDetails map[string]models.EndpointsResponse) map[string]spec.EndpointConfiguration {
	result := make(map[string]spec.EndpointConfiguration)

	if len(endpointDetails) == 0 {
		return result
	}
	for endpointName, details := range endpointDetails {
		result[endpointName] = spec.EndpointConfiguration{
			Url:          details.URL,
			EndpointName: endpointName,
			Visibility:   details.Visibility,
			Schema: spec.EndpointSchema{
				Content: details.Schema.Content,
			},
		}
	}

	return result
}

func ConvertToEnvironmentListResponse(environments []*models.EnvironmentResponse) []spec.Environment {
	if len(environments) == 0 {
		return []spec.Environment{}
	}

	responses := make([]spec.Environment, len(environments))
	for i, env := range environments {
		responses[i] = ConvertToEnvironmentResponse(env)
	}

	return responses
}

func ConvertToEnvironmentResponse(env *models.EnvironmentResponse) spec.Environment {
	if env == nil {
		return spec.Environment{}
	}

	return spec.Environment{
		Uuid:         env.UUID,
		Name:         env.Name,
		DataplaneRef: env.DataplaneRef,
		IsProduction: env.IsProduction,
		CreatedAt:    env.CreatedAt,
		DisplayName:  &env.DisplayName,
		DnsPrefix:    &env.DNSPrefix,
	}
}

func ConvertToDeploymentPipelinesListResponse(pipelines []*models.DeploymentPipelineResponse, total int32, limit int32, offset int32) spec.DeploymentPipelineListResponse {
	responses := make([]spec.DeploymentPipelineResponse, len(pipelines))
	for i, pipeline := range pipelines {
		responses[i] = ConvertToDeploymentPipelineResponse(pipeline)
	}

	return spec.DeploymentPipelineListResponse{
		DeploymentPipelines: responses,
		Total:               total,
		Limit:               limit,
		Offset:              offset,
	}
}

func ConvertToDeploymentPipelineResponse(pipeline *models.DeploymentPipelineResponse) spec.DeploymentPipelineResponse {
	if pipeline == nil {
		return spec.DeploymentPipelineResponse{}
	}

	promotionPaths := make([]spec.PromotionPath, len(pipeline.PromotionPaths))
	for i, path := range pipeline.PromotionPaths {
		targetRefs := make([]spec.TargetEnvironmentRef, len(path.TargetEnvironmentRefs))
		for j, target := range path.TargetEnvironmentRefs {
			targetRefs[j] = spec.TargetEnvironmentRef{
				Name: target.Name,
			}
		}
		promotionPaths[i] = spec.PromotionPath{
			SourceEnvironmentRef:  path.SourceEnvironmentRef,
			TargetEnvironmentRefs: targetRefs,
		}
	}

	return spec.DeploymentPipelineResponse{
		Name:           pipeline.Name,
		DisplayName:    pipeline.DisplayName,
		Description:    pipeline.Description,
		CreatedAt:      pipeline.CreatedAt,
		PromotionPaths: promotionPaths,
	}
}

func ConvertToOrganizationResponse(org *models.OrganizationResponse) spec.OrganizationResponse {
	if org == nil {
		return spec.OrganizationResponse{}
	}

	return spec.OrganizationResponse{
		Name:        org.Name,
		CreatedAt:   org.CreatedAt,
		DisplayName: org.DisplayName,
		Description: org.Description,
		Namespace:   org.Namespace,
		Handle:      stringToPtr(org.Handle),
	}
}

func ConvertToOrganizationListItems(org *models.OrganizationResponse) spec.OrganizationListItem {
	if org == nil {
		return spec.OrganizationListItem{}
	}

	return spec.OrganizationListItem{
		Name:        org.Name,
		DisplayName: org.DisplayName,
		Handle:      stringToPtr(org.Handle),
		CreatedAt:   org.CreatedAt,
	}
}

func ConvertToOrganizationListResponse(orgs []*models.OrganizationResponse) []spec.OrganizationListItem {
	if len(orgs) == 0 {
		return []spec.OrganizationListItem{}
	}

	responses := make([]spec.OrganizationListItem, len(orgs))
	for i, org := range orgs {
		responses[i] = ConvertToOrganizationListItems(org)
	}

	return responses
}

func ConvertToProjectResponse(project *models.ProjectResponse) spec.ProjectResponse {
	if project == nil {
		return spec.ProjectResponse{}
	}
	return spec.ProjectResponse{
		Uuid:               project.UUID,
		Name:               project.Name,
		DisplayName:        project.DisplayName,
		Description:        project.Description,
		CreatedAt:          project.CreatedAt,
		DeploymentPipeline: project.DeploymentPipeline,
	}
}

func ConvertToProjectListItem(project *models.ProjectResponse) spec.ProjectListItem {
	if project == nil {
		return spec.ProjectListItem{}
	}

	return spec.ProjectListItem{
		Uuid:               project.UUID,
		Name:               project.Name,
		DisplayName:        project.DisplayName,
		Description:        &project.Description,
		CreatedAt:          project.CreatedAt,
		DeploymentPipeline: &project.DeploymentPipeline,
	}
}

func ConvertToProjectListResponse(projects []*models.ProjectResponse) []spec.ProjectListItem {
	if len(projects) == 0 {
		return []spec.ProjectListItem{}
	}

	responses := make([]spec.ProjectListItem, len(projects))
	for i, project := range projects {
		responses[i] = ConvertToProjectListItem(project)
	}

	return responses
}

func ConvertToLogsResponse(buildLogs models.LogsResponse) spec.LogsResponse {
	logEntries := make([]spec.LogEntry, len(buildLogs.Logs))
	for i, logEntry := range buildLogs.Logs {
		logEntries[i] = spec.LogEntry{
			Timestamp: logEntry.Timestamp,
			Log:       logEntry.Log,
			LogLevel:  logEntry.LogLevel,
		}
	}
	responses := spec.LogsResponse{
		Logs:       logEntries,
		TotalCount: buildLogs.TotalCount,
		TookMs:     buildLogs.TookMs,
	}

	return responses
}

func ConvertToDataPlaneListResponse(dataPlanes []*models.DataPlaneResponse) []spec.DataPlane {
	if len(dataPlanes) == 0 {
		return []spec.DataPlane{}
	}

	responses := make([]spec.DataPlane, len(dataPlanes))
	for i, dp := range dataPlanes {
		responses[i] = spec.DataPlane{
			Name:        dp.Name,
			DisplayName: dp.DisplayName,
			Description: dp.Description,
			CreatedAt:   dp.CreatedAt,
		}
	}

	return responses
}

// ConvertToCreateMonitorRequest converts a spec.CreateMonitorRequest to models.CreateMonitorRequest
func ConvertToCreateMonitorRequest(req *spec.CreateMonitorRequest, projectName, agentName string) *models.CreateMonitorRequest {
	if req == nil {
		return nil
	}

	// Convert IntervalMinutes from *int32 to *int
	var intervalMinutes *int
	if req.IntervalMinutes != nil {
		val := int(*req.IntervalMinutes)
		intervalMinutes = &val
	}

	// Convert SamplingRate from *float32 to *float64
	var samplingRate *float64
	if req.SamplingRate != nil {
		val := float64(*req.SamplingRate)
		samplingRate = &val
	}

	var description string
	if req.Description != nil {
		description = *req.Description
	}

	var llmProvider *models.MonitorLLMProviderRef
	if req.LlmProvider != nil {
		llmProvider = &models.MonitorLLMProviderRef{
			ProviderName: req.LlmProvider.ProviderName,
		}
	}

	return &models.CreateMonitorRequest{
		Name:            req.Name,
		DisplayName:     req.DisplayName,
		Description:     description,
		ProjectName:     projectName,
		AgentName:       agentName,
		EnvironmentName: req.EnvironmentName,
		Evaluators:      convertSpecEvaluatorsToModels(req.Evaluators),
		LLMProvider:     llmProvider,
		Type:            req.Type,
		IntervalMinutes: intervalMinutes,
		TraceStart:      req.TraceStart,
		TraceEnd:        req.TraceEnd,
		SamplingRate:    samplingRate,
	}
}

// ConvertToUpdateMonitorRequest converts a spec.UpdateMonitorRequest to models.UpdateMonitorRequest
func ConvertToUpdateMonitorRequest(req *spec.UpdateMonitorRequest) *models.UpdateMonitorRequest {
	if req == nil {
		return nil
	}

	// Convert IntervalMinutes from *int32 to *int
	var intervalMinutes *int
	if req.IntervalMinutes != nil {
		val := int(*req.IntervalMinutes)
		intervalMinutes = &val
	}

	// Convert SamplingRate from *float32 to *float64
	var samplingRate *float64
	if req.SamplingRate != nil {
		val := float64(*req.SamplingRate)
		samplingRate = &val
	}

	// Convert Evaluators - handle empty vs nil
	var evaluators *[]models.MonitorEvaluator
	if len(req.Evaluators) > 0 {
		converted := convertSpecEvaluatorsToModels(req.Evaluators)
		evaluators = &converted
	}

	var llmProvider *models.MonitorLLMProviderRef
	clearLLMProvider := false
	if req.LlmProvider.IsSet() {
		if req.LlmProvider.Get() != nil {
			llmProvider = &models.MonitorLLMProviderRef{
				ProviderName: req.LlmProvider.Get().ProviderName,
			}
		} else {
			clearLLMProvider = true
		}
	}

	return &models.UpdateMonitorRequest{
		DisplayName:      req.DisplayName,
		Evaluators:       evaluators,
		LLMProvider:      llmProvider,
		ClearLLMProvider: clearLLMProvider,
		IntervalMinutes:  intervalMinutes,
		TraceStart:       req.TraceStart,
		TraceEnd:         req.TraceEnd,
		SamplingRate:     samplingRate,
	}
}

// ConvertToMonitorResponse converts a models.MonitorResponse to spec.MonitorResponse
func ConvertToMonitorResponse(monitor *models.MonitorResponse) spec.MonitorResponse {
	if monitor == nil {
		return spec.MonitorResponse{}
	}

	// Convert IntervalMinutes from *int to *int32
	var intervalMinutes *int32
	if monitor.IntervalMinutes != nil {
		val := int32(*monitor.IntervalMinutes)
		intervalMinutes = &val
	}

	var llmProvider *spec.MonitorLLMProviderInfo
	if monitor.LLMProvider != nil {
		info := &spec.MonitorLLMProviderInfo{
			ProviderName: monitor.LLMProvider.ProviderName,
			DisplayName:  monitor.LLMProvider.DisplayName,
		}
		if monitor.LLMProvider.TemplateHandle != "" {
			info.TemplateHandle = &monitor.LLMProvider.TemplateHandle
		}
		llmProvider = info
	}

	response := spec.MonitorResponse{
		Id:              monitor.ID,
		Name:            monitor.Name,
		DisplayName:     monitor.DisplayName,
		Description:     &monitor.Description,
		Type:            monitor.Type,
		ProjectName:     monitor.ProjectName,
		AgentName:       monitor.AgentName,
		EnvironmentName: monitor.EnvironmentName,
		Evaluators:      convertModelsEvaluatorsToSpec(monitor.Evaluators),
		LlmProvider:     llmProvider,
		IntervalMinutes: intervalMinutes,
		NextRunTime:     monitor.NextRunTime,
		TraceStart:      monitor.TraceStart,
		TraceEnd:        monitor.TraceEnd,
		SamplingRate:    float32(monitor.SamplingRate),
		Status:          string(monitor.Status),
		CreatedAt:       monitor.CreatedAt,
	}

	// Convert LatestRun if present
	if monitor.LatestRun != nil {
		latestRun := ConvertToMonitorRunResponse(monitor.LatestRun)
		response.LatestRun = &latestRun
	}

	return response
}

// ConvertToMonitorListResponse converts a models.MonitorListResponse to spec.MonitorListResponse
func ConvertToMonitorListResponse(monitorList *models.MonitorListResponse) spec.MonitorListResponse {
	if monitorList == nil || len(monitorList.Monitors) == 0 {
		return spec.MonitorListResponse{
			Monitors: []spec.MonitorResponse{},
			Total:    0,
		}
	}

	responses := make([]spec.MonitorResponse, len(monitorList.Monitors))
	for i, monitor := range monitorList.Monitors {
		responses[i] = ConvertToMonitorResponse(&monitor)
	}

	return spec.MonitorListResponse{
		Monitors: responses,
		Total:    int32(monitorList.Total),
	}
}

// ConvertToMonitorRunResponse converts a models.MonitorRunResponse to spec.MonitorRunResponse
func ConvertToMonitorRunResponse(run *models.MonitorRunResponse) spec.MonitorRunResponse {
	if run == nil {
		return spec.MonitorRunResponse{}
	}

	response := spec.MonitorRunResponse{
		Id:           run.ID,
		Evaluators:   convertModelsEvaluatorsToSpec(run.Evaluators),
		TraceStart:   run.TraceStart,
		TraceEnd:     run.TraceEnd,
		StartedAt:    run.StartedAt,
		CompletedAt:  run.CompletedAt,
		Status:       run.Status,
		ErrorMessage: run.ErrorMessage,
	}

	// Add MonitorName if present
	if run.MonitorName != "" {
		response.MonitorName = &run.MonitorName
	}

	// Preserve empty-but-requested scores as [] instead of omitting the field.
	if run.Scores != nil {
		scores := make([]spec.EvaluatorScoreSummary, len(run.Scores))
		for i, eval := range run.Scores {
			scores[i] = spec.EvaluatorScoreSummary{
				EvaluatorName: eval.EvaluatorName,
				Level:         eval.Level,
				Count:         int32(eval.Count),
				SkippedCount:  int32(eval.SkippedCount),
				Aggregations:  eval.Aggregations,
			}
		}
		response.Scores = scores
	}

	return response
}

// ConvertToMonitorRunListResponse converts a models.MonitorRunsListResponse to spec.MonitorRunListResponse
func ConvertToMonitorRunListResponse(runList *models.MonitorRunsListResponse) spec.MonitorRunListResponse {
	if runList == nil || len(runList.Runs) == 0 {
		return spec.MonitorRunListResponse{
			Runs:  []spec.MonitorRunResponse{},
			Total: 0,
		}
	}

	responses := make([]spec.MonitorRunResponse, len(runList.Runs))
	for i, run := range runList.Runs {
		responses[i] = ConvertToMonitorRunResponse(&run)
	}

	return spec.MonitorRunListResponse{
		Runs:  responses,
		Total: int32(runList.Total),
	}
}

// ConvertToMonitorScoresResponse converts a models.MonitorScoresResponse to spec.MonitorScoresResponse
func ConvertToMonitorScoresResponse(response *models.MonitorScoresResponse) spec.MonitorScoresResponse {
	if response == nil {
		return spec.MonitorScoresResponse{
			MonitorName: "",
			TimeRange:   spec.TimeRange{},
			Evaluators:  []spec.EvaluatorScoreSummary{},
		}
	}

	evaluators := make([]spec.EvaluatorScoreSummary, len(response.Evaluators))
	for i, eval := range response.Evaluators {
		evaluators[i] = spec.EvaluatorScoreSummary{
			EvaluatorName: eval.EvaluatorName,
			Level:         eval.Level,
			Count:         int32(eval.Count),
			SkippedCount:  int32(eval.SkippedCount),
			Aggregations:  eval.Aggregations,
		}
	}

	return spec.MonitorScoresResponse{
		MonitorName: response.MonitorName,
		TimeRange: spec.TimeRange{
			Start: response.TimeRange.Start,
			End:   response.TimeRange.End,
		},
		Evaluators: evaluators,
	}
}

// ConvertToGroupedScoresResponse converts a models.GroupedScoresResponse to spec.GroupedScoresResponse
func ConvertToGroupedScoresResponse(response *models.GroupedScoresResponse) spec.GroupedScoresResponse {
	if response == nil {
		return spec.GroupedScoresResponse{
			MonitorName: "",
			Level:       "",
			TimeRange:   spec.TimeRange{},
			Groups:      []spec.ScoreLabelGroup{},
		}
	}

	groups := make([]spec.ScoreLabelGroup, len(response.Groups))
	for i, group := range response.Groups {
		evaluators := make([]spec.LabelEvaluatorSummary, len(group.Evaluators))
		for j, eval := range group.Evaluators {
			evaluators[j] = spec.LabelEvaluatorSummary{
				EvaluatorName: eval.EvaluatorName,
				Mean:          *spec.NewNullableFloat64(eval.Mean),
				Count:         int32(eval.Count),
				SkippedCount:  int32(eval.SkippedCount),
			}
		}
		groups[i] = spec.ScoreLabelGroup{
			Label:      group.Label,
			Evaluators: evaluators,
		}
	}

	return spec.GroupedScoresResponse{
		MonitorName: response.MonitorName,
		Level:       response.Level,
		TimeRange: spec.TimeRange{
			Start: response.TimeRange.Start,
			End:   response.TimeRange.End,
		},
		Groups: groups,
	}
}

// ConvertToMonitorRunScoresResponse converts a models.MonitorRunScoresResponse to spec.MonitorRunScoresResponse
func ConvertToMonitorRunScoresResponse(response *models.MonitorRunScoresResponse) spec.MonitorRunScoresResponse {
	if response == nil {
		return spec.MonitorRunScoresResponse{
			RunId:       "",
			MonitorName: "",
			Evaluators:  []spec.EvaluatorScoreSummary{},
		}
	}

	evaluators := make([]spec.EvaluatorScoreSummary, len(response.Evaluators))
	for i, eval := range response.Evaluators {
		evaluators[i] = spec.EvaluatorScoreSummary{
			EvaluatorName: eval.EvaluatorName,
			Level:         eval.Level,
			Count:         int32(eval.Count),
			SkippedCount:  int32(eval.SkippedCount),
			Aggregations:  eval.Aggregations,
		}
	}

	return spec.MonitorRunScoresResponse{
		RunId:       response.RunID,
		MonitorName: response.MonitorName,
		Evaluators:  evaluators,
	}
}

// ConvertToBatchTimeSeriesResponse converts a models.BatchTimeSeriesResponse to spec.BatchTimeSeriesResponse
func ConvertToBatchTimeSeriesResponse(response *models.BatchTimeSeriesResponse) spec.BatchTimeSeriesResponse {
	if response == nil {
		return spec.BatchTimeSeriesResponse{
			MonitorName: "",
			Granularity: "",
			Evaluators:  []spec.BatchTimeSeriesEvaluatorSeries{},
		}
	}

	evaluators := make([]spec.BatchTimeSeriesEvaluatorSeries, len(response.Evaluators))
	for i, eval := range response.Evaluators {
		points := make([]spec.TimeSeriesPoint, len(eval.Points))
		for j, point := range eval.Points {
			points[j] = spec.TimeSeriesPoint{
				Timestamp:    point.Timestamp,
				Count:        int32(point.Count),
				SkippedCount: int32(point.SkippedCount),
				Aggregations: point.Aggregations,
			}
		}
		evaluators[i] = spec.BatchTimeSeriesEvaluatorSeries{
			EvaluatorName: eval.EvaluatorName,
			Points:        points,
		}
	}

	return spec.BatchTimeSeriesResponse{
		MonitorName: response.MonitorName,
		Granularity: response.Granularity,
		Evaluators:  evaluators,
	}
}

// ConvertToTraceScoresResponse converts a models.TraceScoresResponse to spec.TraceScoresResponse
func ConvertToTraceScoresResponse(response *models.TraceScoresResponse) spec.TraceScoresResponse {
	if response == nil {
		return spec.TraceScoresResponse{
			TraceId:  "",
			Monitors: []spec.TraceMonitorGroup{},
		}
	}

	monitors := make([]spec.TraceMonitorGroup, len(response.Monitors))
	for i, monitor := range response.Monitors {
		evaluators := convertTraceEvaluatorScores(monitor.Evaluators)

		spans := make([]spec.TraceSpanGroup, len(monitor.Spans))
		for j, span := range monitor.Spans {
			sg := spec.TraceSpanGroup{
				SpanId:     span.SpanID,
				Evaluators: convertTraceEvaluatorScores(span.Evaluators),
			}
			if span.SpanLabel != "" {
				sg.SpanLabel = &span.SpanLabel
			}
			spans[j] = sg
		}

		monitors[i] = spec.TraceMonitorGroup{
			MonitorName: monitor.MonitorName,
			Evaluators:  evaluators,
			Spans:       spans,
		}
	}

	return spec.TraceScoresResponse{
		TraceId:  response.TraceID,
		Monitors: monitors,
	}
}

// ConvertToAgentTraceScoresResponse converts internal AgentTraceScoresResponse to spec type
func ConvertToAgentTraceScoresResponse(response *models.AgentTraceScoresResponse) spec.AgentTraceScoresResponse {
	if response == nil {
		return spec.AgentTraceScoresResponse{
			Traces: []spec.TraceScoreSummary{},
		}
	}

	traces := make([]spec.TraceScoreSummary, len(response.Traces))
	for i, t := range response.Traces {
		s := spec.TraceScoreSummary{
			TraceId:      t.TraceID,
			TotalCount:   int32(t.TotalCount),
			SkippedCount: int32(t.SkippedCount),
		}
		if t.Score != nil {
			f32 := float32(*t.Score)
			s.Score.Set(&f32)
		} else {
			s.Score.Set(nil)
		}
		traces[i] = s
	}

	return spec.AgentTraceScoresResponse{
		Traces:     traces,
		TotalCount: int32(response.TotalCount),
	}
}

func convertTraceEvaluatorScores(evals []models.TraceEvaluatorScore) []spec.TraceEvaluatorScore {
	result := make([]spec.TraceEvaluatorScore, len(evals))
	for i, eval := range evals {
		s := spec.TraceEvaluatorScore{
			EvaluatorName: eval.EvaluatorName,
			Explanation:   eval.Explanation,
			SkipReason:    eval.SkipReason,
		}
		if eval.Score != nil {
			f32 := float32(*eval.Score)
			s.Score.Set(&f32)
		} else {
			s.Score.Set(nil)
		}
		result[i] = s
	}
	return result
}

// RedactSecretConfigValues returns a copy of cfg with the value of every sensitive
// env var and file mount omitted, so a secret submitted on create is never
// serialized back out. Mirrors the read path in GetAgentConfigurations, which
// blanks the same fields.
//
// The copy is not incidental: cfg points into the decoded request body, and for
// kind-based agents ApplySecretConfigDefaults has already written the kind's stored
// secret defaults into the backing slices. Redacting in place would make
// correctness depend on the order in which the service and the handler run.
func RedactSecretConfigValues(cfg *spec.Configurations) *spec.Configurations {
	if cfg == nil {
		return nil
	}
	redacted := *cfg
	redacted.Env = redactSensitiveEnvValues(cfg.Env)
	redacted.Files = redactSensitiveFileValues(cfg.Files)
	return &redacted
}

func redactSensitiveEnvValues(env []spec.EnvironmentVariable) []spec.EnvironmentVariable {
	redacted := slices.Clone(env)
	for i := range redacted {
		if BoolPointerAsBool(redacted[i].IsSensitive, false) {
			redacted[i].Value = nil
		}
	}
	return redacted
}

func redactSensitiveFileValues(files []spec.FileMount) []spec.FileMount {
	redacted := slices.Clone(files)
	for i := range redacted {
		if BoolPointerAsBool(redacted[i].IsSensitive, false) {
			redacted[i].Value = nil
		}
	}
	return redacted
}
