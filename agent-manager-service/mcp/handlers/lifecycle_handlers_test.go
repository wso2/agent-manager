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

package handlers

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
)

// cleanerRecorder records the event subscriptions a delete asked to drop.
type cleanerRecorder struct {
	projects, agents []string
}

func (c *cleanerRecorder) RemoveForProject(_ context.Context, ouID, projectName string) {
	c.projects = append(c.projects, ouID+"/"+projectName)
}

func (c *cleanerRecorder) RemoveForAgent(_ context.Context, ouID, projectName, agentName string) {
	c.agents = append(c.agents, ouID+"/"+projectName+"/"+agentName)
}

type projectLifecycleStub struct {
	services.InfraResourceManager
	gotPayload apiv1.UpdateProjectRequest
	deleteErr  error
}

func (s *projectLifecycleStub) GetProject(_ context.Context, ouID, name string) (*models.ProjectResponse, error) {
	return &models.ProjectResponse{Name: name, OrgName: ouID}, nil
}

func (s *projectLifecycleStub) UpdateProject(_ context.Context, _ string, name string, payload apiv1.UpdateProjectRequest) (*models.ProjectResponse, error) {
	s.gotPayload = payload
	return &models.ProjectResponse{Name: name, DisplayName: payload.DisplayName}, nil
}

func (s *projectLifecycleStub) DeleteProject(context.Context, string, string) error {
	return s.deleteErr
}

func TestProjectHandlerLifecycle(t *testing.T) {
	svc := &projectLifecycleStub{}
	events := &cleanerRecorder{}
	h := NewProjectHandler(svc, events)
	ctx := context.Background()

	p, err := h.GetProject(ctx, "org", "p1")
	require.NoError(t, err)
	assert.Equal(t, "org", p.OrgName)

	p, err = h.UpdateProject(ctx, "org", "p1", apiv1.UpdateProjectRequest{DisplayName: "P1"})
	require.NoError(t, err)
	assert.Equal(t, "P1", p.DisplayName)
	assert.Equal(t, "P1", svc.gotPayload.DisplayName)

	require.NoError(t, h.DeleteProject(ctx, "org", "p1"))
	assert.Equal(t, []string{"org/p1"}, events.projects, "a deleted project's event subscriptions are dropped")

	// A refused delete keeps the subscriptions.
	svc.deleteErr = errors.New("has agents")
	require.ErrorIs(t, h.DeleteProject(ctx, "org", "p2"), svc.deleteErr)
	assert.Len(t, events.projects, 1)

	// No cleaner is fine.
	svc.deleteErr = nil
	require.NoError(t, NewProjectHandler(svc, nil).DeleteProject(ctx, "org", "p3"))
}

type agentLifecycleStub struct {
	services.AgentManagerService
	gotIdentity services.AgentIdentityUpdate
	deleteErr   error
}

func (s *agentLifecycleStub) UpdateAgentBasicInfo(_ context.Context, _, proj, agent string, req *apiv1.UpdateAgentBasicInfoRequest, identity services.AgentIdentityUpdate) (*models.AgentResponse, error) {
	s.gotIdentity = identity
	return &models.AgentResponse{Name: agent, ProjectName: proj, DisplayName: req.DisplayName}, nil
}

func (s *agentLifecycleStub) DeleteAgent(context.Context, string, string, string) error {
	return s.deleteErr
}

func TestAgentHandlerLifecycle(t *testing.T) {
	svc := &agentLifecycleStub{}
	events := &cleanerRecorder{}
	h := NewAgentHandler(svc, events)
	ctx := context.Background()

	a, err := h.UpdateAgentBasicInfo(ctx, "org", "p", "a1", &apiv1.UpdateAgentBasicInfoRequest{DisplayName: "A1"})
	require.NoError(t, err)
	assert.Equal(t, "A1", a.DisplayName)
	assert.Equal(t, services.AgentIdentityUpdate{}, svc.gotIdentity, "the agent's identity is kept")

	require.NoError(t, h.DeleteAgent(ctx, "org", "p", "a1"))
	assert.Equal(t, []string{"org/p/a1"}, events.agents)

	svc.deleteErr = errors.New("refused")
	require.ErrorIs(t, h.DeleteAgent(ctx, "org", "p", "a2"), svc.deleteErr)
	assert.Len(t, events.agents, 1)

	svc.deleteErr = nil
	require.NoError(t, NewAgentHandler(svc, nil).DeleteAgent(ctx, "org", "p", "a3"))
}

type mcpServerWriteStub struct {
	services.MCPServerService
	created, updated repositories.MCPServerInput
	deleted          string
	probeURL         string
	probeAuth        *models.MCPServerAuth
	probed           bool
}

func (s *mcpServerWriteStub) Create(_ context.Context, _ string, in repositories.MCPServerInput) (*models.MCPServerResponse, error) {
	s.created = in
	return &models.MCPServerResponse{Handle: in.Handle}, nil
}

func (s *mcpServerWriteStub) Update(_ context.Context, _ string, in repositories.MCPServerInput) (*models.MCPServerResponse, error) {
	s.updated = in
	return &models.MCPServerResponse{Handle: in.Handle}, nil
}

func (s *mcpServerWriteStub) Delete(_ context.Context, _, handle string) error {
	s.deleted = handle
	return nil
}

func (s *mcpServerWriteStub) FetchServerInfo(_ context.Context, _, url string, auth *models.MCPServerAuth) (*models.MCPServerInfo, error) {
	s.probed, s.probeURL, s.probeAuth = true, url, auth
	return &models.MCPServerInfo{}, nil
}

func TestMCPServerHandlerWrites(t *testing.T) {
	svc := &mcpServerWriteStub{}
	h := NewMCPServerHandler(svc)
	ctx := context.Background()

	_, err := h.CreateMCPServer(ctx, "org", repositories.MCPServerInput{Handle: "s1"})
	require.NoError(t, err)
	assert.Equal(t, "s1", svc.created.Handle)

	_, err = h.UpdateMCPServer(ctx, "org", repositories.MCPServerInput{Handle: "s2"})
	require.NoError(t, err)
	assert.Equal(t, "s2", svc.updated.Handle)

	require.NoError(t, h.DeleteMCPServer(ctx, "org", "s3"))
	assert.Equal(t, "s3", svc.deleted)

	_, err = h.FetchMCPServerInfo(ctx, "org", "https://mcp.example.com")
	require.NoError(t, err)
	assert.True(t, svc.probed)
	assert.Equal(t, "https://mcp.example.com", svc.probeURL)
	assert.Nil(t, svc.probeAuth, "the MCP tools never probe with a credential")
}

type planSvcStub struct {
	services.SubscriptionPlanService
	ensureErr, getErr, usageErr error
	gotOpts                     models.SubscriptionPlanListOptions
}

func (s *planSvcStub) EnsureOrg(context.Context, string) error { return s.ensureErr }

func (s *planSvcStub) List(_ context.Context, _ string, opts models.SubscriptionPlanListOptions) ([]*models.SubscriptionPlan, int, error) {
	s.gotOpts = opts
	return []*models.SubscriptionPlan{{Handle: "gold"}}, 1, nil
}

func (s *planSvcStub) Get(_ context.Context, _, handle string) (*models.SubscriptionPlan, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	return &models.SubscriptionPlan{Handle: handle}, nil
}

func (s *planSvcStub) Usage(context.Context, *models.SubscriptionPlan) (models.SubscriptionPlanUsage, error) {
	return models.SubscriptionPlanUsage{MCPProxies: 1, Subscriptions: 3}, s.usageErr
}

func TestSubscriptionPlanHandler(t *testing.T) {
	svc := &planSvcStub{}
	h := NewSubscriptionPlanHandler(svc)
	ctx := context.Background()

	plans, total, err := h.ListSubscriptionPlans(ctx, "org", models.SubscriptionPlanListOptions{Limit: 5})
	require.NoError(t, err)
	assert.Equal(t, 1, total)
	assert.Len(t, plans, 1)
	assert.Equal(t, 5, svc.gotOpts.Limit)

	p, usage, err := h.GetSubscriptionPlan(ctx, "org", "gold")
	require.NoError(t, err)
	assert.Equal(t, "gold", p.Handle)
	assert.Equal(t, 3, usage.Subscriptions)

	svc.usageErr = errors.New("usage")
	_, _, err = h.GetSubscriptionPlan(ctx, "org", "gold")
	require.ErrorIs(t, err, svc.usageErr)

	svc.getErr = errors.New("not found")
	_, _, err = h.GetSubscriptionPlan(ctx, "org", "gone")
	require.ErrorIs(t, err, svc.getErr)

	// The organization is made sure of first, as the REST routes do.
	svc.ensureErr = errors.New("no org")
	_, _, err = h.ListSubscriptionPlans(ctx, "org", models.SubscriptionPlanListOptions{})
	require.ErrorIs(t, err, svc.ensureErr)
	_, _, err = h.GetSubscriptionPlan(ctx, "org", "gold")
	require.ErrorIs(t, err, svc.ensureErr)
}

type llmProviderWriteStub struct {
	services.LLMProviderService
	created, updated repositories.LLMProviderInput
	deleted          string
}

func (s *llmProviderWriteStub) Create(_ context.Context, _ string, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
	s.created = in
	return &models.LLMProviderResponse{Handle: in.Handle}, nil
}

func (s *llmProviderWriteStub) Update(_ context.Context, _ string, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
	s.updated = in
	return &models.LLMProviderResponse{Handle: in.Handle}, nil
}

func (s *llmProviderWriteStub) Delete(_ context.Context, _, handle string) error {
	s.deleted = handle
	return nil
}

func TestLLMProviderHandlerWrites(t *testing.T) {
	svc := &llmProviderWriteStub{}
	h := NewLLMProviderHandler(svc)
	ctx := context.Background()

	_, err := h.CreateLLMProvider(ctx, "org", repositories.LLMProviderInput{Handle: "p1"})
	require.NoError(t, err)
	assert.Equal(t, "p1", svc.created.Handle)

	_, err = h.UpdateLLMProvider(ctx, "org", repositories.LLMProviderInput{Handle: "p2"})
	require.NoError(t, err)
	assert.Equal(t, "p2", svc.updated.Handle)

	require.NoError(t, h.DeleteLLMProvider(ctx, "org", "p3"))
	assert.Equal(t, "p3", svc.deleted)
}

type llmProviderTemplateStub struct {
	services.LLMProviderTemplateService
	gotLimit, gotOffset int32
}

func (s *llmProviderTemplateStub) List(_ context.Context, _ string, limit, offset int32) ([]*models.LLMProviderTemplateResponse, int32, error) {
	s.gotLimit, s.gotOffset = limit, offset
	return []*models.LLMProviderTemplateResponse{{Handle: "openai"}}, 1, nil
}

func (s *llmProviderTemplateStub) Get(_ context.Context, _, handle string) (*models.LLMProviderTemplateResponse, error) {
	if handle != "openai" {
		return nil, errors.New("not found")
	}
	return &models.LLMProviderTemplateResponse{Handle: handle}, nil
}

func TestLLMProviderTemplateHandler(t *testing.T) {
	svc := &llmProviderTemplateStub{}
	h := NewLLMProviderTemplateHandler(svc)
	ctx := context.Background()

	list, total, err := h.ListLLMProviderTemplates(ctx, "org", 5, 2)
	require.NoError(t, err)
	assert.Equal(t, int32(1), total)
	assert.Len(t, list, 1)
	assert.Equal(t, int32(5), svc.gotLimit)
	assert.Equal(t, int32(2), svc.gotOffset)

	got, err := h.GetLLMProviderTemplate(ctx, "org", "openai")
	require.NoError(t, err)
	assert.Equal(t, "openai", got.Handle)
	_, err = h.GetLLMProviderTemplate(ctx, "org", "nope")
	assert.Error(t, err)
}
