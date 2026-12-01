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

package repositories

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/orgctx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// CreateProjectInput is the data needed to create a project.
type CreateProjectInput struct {
	Name        string
	DisplayName string
	Description string
	CreatedBy   string
}

// CreateAgentInput is the data needed to register an agent.
type CreateAgentInput struct {
	Name             string
	DisplayName      string
	Description      string
	ProvisioningType string
	Labels           map[string]string
	CreatedBy        string
	// Extensions are the request's blocks for module hooks, by module name.
	Extensions map[string]json.RawMessage
}

// PlatformRepository stores organizations, projects, the per-org default
// environment and agents. Callers address an organization by the Thunder OU
// id carried in their token; the organization row is created the first time
// an OU is seen, together with its default environment.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/platform_repository_mock.go . PlatformRepository:PlatformRepositoryMock
type PlatformRepository interface {
	GetOrganization(ctx context.Context, ouID string) (*models.OrganizationResponse, error)
	ListOrganizations(ctx context.Context) ([]*models.OrganizationResponse, error)

	CreateProject(ctx context.Context, ouID string, in CreateProjectInput) (*models.ProjectResponse, error)
	GetProject(ctx context.Context, ouID, projectName string) (*models.ProjectResponse, error)
	PatchProject(ctx context.Context, ouID, projectName string, displayName, description *string) error
	DeleteProject(ctx context.Context, ouID, projectName string) error
	ListProjects(ctx context.Context, ouID string) ([]*models.ProjectResponse, error)

	CreateAgent(ctx context.Context, ouID, projectName string, in CreateAgentInput) (*models.AgentResponse, error)
	GetAgent(ctx context.Context, ouID, projectName, agentName string) (*models.AgentResponse, error)
	// UpdateAgentBasicInfo replaces display name and description; labels, when
	// non-nil, replace the agent's label set. ext holds the request's blocks
	// for module hooks.
	UpdateAgentBasicInfo(ctx context.Context, ouID, projectName, agentName, displayName, description string, labels *map[string]string, ext map[string]json.RawMessage) error
	// CheckDeleteAgent asks the active modules whether the agent may be
	// deleted; call it before tearing anything down.
	CheckDeleteAgent(ctx context.Context, ouID, projectName, agentName string) error
	DeleteAgent(ctx context.Context, ouID, projectName, agentName string) error
	ListAgents(ctx context.Context, ouID, projectName string) ([]*models.AgentResponse, error)
	CountProjectAgents(ctx context.Context, ouID, projectName string) (int, error)
	AgentExists(ctx context.Context, ouID, projectName, agentName string) (bool, error)

	// GetEnvironment returns the org's default environment. The name is
	// accepted for API compatibility and ignored: there is only one.
	GetEnvironment(ctx context.Context, ouID, envName string) (*models.EnvironmentResponse, error)
	ListEnvironments(ctx context.Context, ouID string) ([]*models.EnvironmentResponse, error)
}

type platformRepo struct {
	db *gorm.DB
}

func NewPlatformRepo(db *gorm.DB) PlatformRepository {
	return &platformRepo{db: db}
}

func NewID() uuid.UUID { return uuid.Must(uuid.NewV7()) }

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// orgRef is an organization as the repositories use it: its id and the handle it is known by.
type orgRef struct {
	ID     uuid.UUID
	Handle string
}

// orgByOUID returns the organization for an OU, creating its default environment on first use.
func (r *platformRepo) orgByOUID(ctx context.Context, ouID string) (*orgRef, error) {
	id, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	return &orgRef{ID: id, Handle: orgHandle(ctx, ouID)}, nil
}

func orgResponse(o *orgRef) *models.OrganizationResponse {
	return &models.OrganizationResponse{Name: o.Handle, DisplayName: o.Handle, Handle: o.Handle}
}

func (r *platformRepo) GetOrganization(ctx context.Context, ouID string) (*models.OrganizationResponse, error) {
	org, err := r.orgByOUID(ctx, ouID)
	if err != nil {
		return nil, err
	}
	return orgResponse(org), nil
}

// ListOrganizations lists the request's organization: the only one known, as organizations are the tokens'. Like
// GetOrganization it ensures the organization, so a first read creates its default environment, with the
// environment hooks and the environment.created event that come with it.
func (r *platformRepo) ListOrganizations(ctx context.Context) ([]*models.OrganizationResponse, error) {
	resolved, ok := orgctx.GetResolvedOrg(ctx)
	if !ok || resolved.OUID == "" {
		return nil, utils.ErrOrganizationNotFound
	}
	org, err := r.orgByOUID(ctx, resolved.OUID)
	if err != nil {
		return nil, err
	}
	return []*models.OrganizationResponse{orgResponse(org)}, nil
}

func projectResponse(org *orgRef, p *models.Project) *models.ProjectResponse {
	return &models.ProjectResponse{
		UUID:        p.ID.String(),
		Name:        p.Name,
		OrgName:     org.Handle,
		DisplayName: p.DisplayName,
		Description: deref(p.Description),
		CreatedAt:   p.CreatedAt,
	}
}

func (r *platformRepo) project(ctx context.Context, org *orgRef, projectName string) (*models.Project, error) {
	var p models.Project
	err := r.db.WithContext(ctx).Where("org_id = ? AND name = ?", org.ID, projectName).First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrProjectNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *platformRepo) CreateProject(ctx context.Context, ouID string, in CreateProjectInput) (*models.ProjectResponse, error) {
	org, err := r.orgByOUID(ctx, ouID)
	if err != nil {
		return nil, err
	}
	displayName := in.DisplayName
	if displayName == "" {
		displayName = in.Name
	}
	now := dbx.Now()
	p := models.Project{
		ID: NewID(), OrgID: org.ID, Name: in.Name, DisplayName: displayName,
		Description: optional(in.Description), CreatedBy: optional(in.CreatedBy),
		CreatedAt: now, UpdatedAt: now,
	}
	inserted, err := dbx.InsertIfAbsent(r.db.WithContext(ctx), &p)
	if err != nil {
		return nil, err
	}
	if !inserted {
		return nil, utils.ErrProjectAlreadyExists
	}
	return projectResponse(org, &p), nil
}

func (r *platformRepo) GetProject(ctx context.Context, ouID, projectName string) (*models.ProjectResponse, error) {
	org, err := r.orgByOUID(ctx, ouID)
	if err != nil {
		return nil, err
	}
	p, err := r.project(ctx, org, projectName)
	if err != nil {
		return nil, err
	}
	return projectResponse(org, p), nil
}

func (r *platformRepo) PatchProject(ctx context.Context, ouID, projectName string, displayName, description *string) error {
	org, err := r.orgByOUID(ctx, ouID)
	if err != nil {
		return err
	}
	p, err := r.project(ctx, org, projectName)
	if err != nil {
		return err
	}
	updates := map[string]interface{}{"updated_at": dbx.Now()}
	if displayName != nil {
		updates["display_name"] = *displayName
	}
	if description != nil {
		updates["description"] = optional(*description)
	}
	return r.db.WithContext(ctx).Model(&models.Project{}).Where("id = ?", p.ID).Updates(updates).Error
}

func (r *platformRepo) DeleteProject(ctx context.Context, ouID, projectName string) error {
	org, err := r.orgByOUID(ctx, ouID)
	if err != nil {
		return err
	}
	p, err := r.project(ctx, org, projectName)
	if err != nil {
		return err
	}
	op := coreext.Begin(ctx, modkit.ResourceProject)
	req := modkit.HookRequest{
		Action: modkit.ActionDelete, OrgID: org.ID.String(), ID: p.ID.String(),
		Object: map[string]any{"id": p.ID.String(), "orgId": org.ID.String(), "name": p.Name, "displayName": p.DisplayName},
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var agents int64
		if err := tx.Model(&models.Agent{}).Where("org_id = ? AND project_id = ?", org.ID, p.ID).Count(&agents).Error; err != nil {
			return err
		}
		if agents > 0 {
			return fmt.Errorf("%w: project %q still has %d agent(s)", httpx.ErrConflict, projectName, agents)
		}
		// Modules clean up their rows of the project, or refuse the delete
		// while they still hold some, as a foreign key would.
		if err := op.Run(ctx, tx, modkit.Finalize, req, nil); err != nil {
			return err
		}
		// Event settings scoped to the project go with it.
		if err := tx.Where("org_id = ? AND project_id = ?", org.ID, p.ID).Delete(&models.EventSubscription{}).Error; err != nil {
			return err
		}
		if err := removeProjectFromDestinations(tx, org.ID.String(), projectName); err != nil {
			return err
		}
		return tx.Delete(&models.Project{}, "id = ?", p.ID).Error
	})
}

func (r *platformRepo) ListProjects(ctx context.Context, ouID string) ([]*models.ProjectResponse, error) {
	org, err := r.orgByOUID(ctx, ouID)
	if err != nil {
		return nil, err
	}
	var projects []models.Project
	if err := r.db.WithContext(ctx).Where("org_id = ?", org.ID).Order("created_at, id").Find(&projects).Error; err != nil {
		return nil, err
	}
	out := make([]*models.ProjectResponse, 0, len(projects))
	for i := range projects {
		out = append(out, projectResponse(org, &projects[i]))
	}
	return out, nil
}

func agentResponse(projectName string, a *models.Agent) *models.AgentResponse {
	var labels map[string]string
	if len(a.Labels) > 0 {
		labels = make(map[string]string, len(a.Labels))
		for _, l := range a.Labels {
			labels[l.LabelKey] = deref(l.LabelValue)
		}
	}
	return &models.AgentResponse{
		UUID:         a.ID.String(),
		Name:         a.Name,
		DisplayName:  a.DisplayName,
		Description:  deref(a.Description),
		ProjectName:  projectName,
		CreatedAt:    a.CreatedAt,
		Provisioning: models.Provisioning{Type: a.ProvisioningType},
		Type:         models.AgentType{Type: string(utils.AgentTypeForProvisioning(a.ProvisioningType))},
		Labels:       labels,
	}
}

func (r *platformRepo) agent(ctx context.Context, ouID, projectName, agentName string) (*orgRef, *models.Project, *models.Agent, error) {
	org, err := r.orgByOUID(ctx, ouID)
	if err != nil {
		return nil, nil, nil, err
	}
	p, err := r.project(ctx, org, projectName)
	if err != nil {
		return nil, nil, nil, err
	}
	var a models.Agent
	err = r.db.WithContext(ctx).Preload("Labels").
		Where("org_id = ? AND project_id = ? AND name = ?", org.ID, p.ID, agentName).First(&a).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, nil, utils.ErrAgentNotFound
	}
	if err != nil {
		return nil, nil, nil, err
	}
	return org, p, &a, nil
}

func (r *platformRepo) CreateAgent(ctx context.Context, ouID, projectName string, in CreateAgentInput) (*models.AgentResponse, error) {
	org, err := r.orgByOUID(ctx, ouID)
	if err != nil {
		return nil, err
	}
	p, err := r.project(ctx, org, projectName)
	if err != nil {
		return nil, err
	}
	displayName := in.DisplayName
	if displayName == "" {
		displayName = in.Name
	}
	now := dbx.Now()
	a := models.Agent{
		ID: NewID(), OrgID: org.ID, ProjectID: p.ID, Name: in.Name, DisplayName: displayName,
		Description: optional(in.Description), ProvisioningType: in.ProvisioningType,
		CreatedBy: optional(in.CreatedBy),
		CreatedAt: now, UpdatedAt: now,
	}
	keys := make([]string, 0, len(in.Labels))
	for k := range in.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		a.Labels = append(a.Labels, models.AgentLabel{AgentID: a.ID, OrgID: org.ID, LabelKey: k, LabelValue: optional(in.Labels[k])})
	}
	op := coreext.Begin(ctx, modkit.ResourceAgent)
	if err := op.Check(in.Extensions); err != nil {
		return nil, err
	}
	req := modkit.HookRequest{Resource: modkit.ResourceAgent, Action: modkit.ActionCreate, OrgID: org.ID.String()}
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		submitted := agentObject(p.Name, &a)
		delete(submitted, "id")
		if err := op.Run(ctx, tx, modkit.Validate, withObject(req, "", submitted), in.Extensions); err != nil {
			return err
		}
		inserted, err := dbx.InsertIfAbsent(tx, &a, "Labels")
		if err != nil {
			return err
		}
		if !inserted {
			return utils.ErrAgentAlreadyExists
		}
		if len(a.Labels) > 0 {
			if err := tx.Create(&a.Labels).Error; err != nil {
				return err
			}
		}
		stored := agentObject(p.Name, &a)
		if err := op.Run(ctx, tx, modkit.Apply, withObject(req, a.ID.String(), stored), in.Extensions); err != nil {
			return err
		}
		return emit(ctx, op, tx, modkit.EventAgentCreated, org.ID.String(), a.Name, stored)
	})
	if err != nil {
		return nil, err
	}
	return agentResponse(p.Name, &a), nil
}

func (r *platformRepo) GetAgent(ctx context.Context, ouID, projectName, agentName string) (*models.AgentResponse, error) {
	_, p, a, err := r.agent(ctx, ouID, projectName, agentName)
	if err != nil {
		return nil, err
	}
	return agentResponse(p.Name, a), nil
}

func (r *platformRepo) UpdateAgentBasicInfo(ctx context.Context, ouID, projectName, agentName, displayName, description string, labels *map[string]string, extensions map[string]json.RawMessage) error {
	_, p, a, err := r.agent(ctx, ouID, projectName, agentName)
	if err != nil {
		return err
	}
	op := coreext.Begin(ctx, modkit.ResourceAgent)
	if err := op.Check(extensions); err != nil {
		return err
	}
	req := modkit.HookRequest{Resource: modkit.ResourceAgent, Action: modkit.ActionUpdate, OrgID: a.OrgID.String()}
	updated := *a
	updated.DisplayName, updated.Description = displayName, optional(description)
	if labels != nil {
		updated.Labels = nil
		for k, v := range *labels {
			updated.Labels = append(updated.Labels, models.AgentLabel{LabelKey: k, LabelValue: optional(v)})
		}
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		object := agentObject(p.Name, &updated)
		if err := op.Run(ctx, tx, modkit.Validate, withObject(req, a.ID.String(), object), extensions); err != nil {
			return err
		}
		if err := writeAgentBasicInfo(tx, a, displayName, description, labels); err != nil {
			return err
		}
		return op.Run(ctx, tx, modkit.Apply, withObject(req, a.ID.String(), object), extensions)
	})
}

func writeAgentBasicInfo(tx *gorm.DB, a *models.Agent, displayName, description string, labels *map[string]string) error {
	if err := tx.Model(&models.Agent{}).Where("id = ?", a.ID).Updates(map[string]interface{}{
		"display_name": displayName,
		"description":  optional(description),
		"updated_at":   dbx.Now(),
	}).Error; err != nil {
		return err
	}
	if labels == nil {
		return nil
	}
	if err := tx.Delete(&models.AgentLabel{}, "agent_id = ?", a.ID).Error; err != nil {
		return err
	}
	rows := make([]models.AgentLabel, 0, len(*labels))
	for k, v := range *labels {
		rows = append(rows, models.AgentLabel{AgentID: a.ID, OrgID: a.OrgID, LabelKey: k, LabelValue: optional(v)})
	}
	if len(rows) == 0 {
		return nil
	}
	return tx.Create(&rows).Error
}

// CheckDeleteAgent asks the active modules whether an agent may be deleted.
// The core calls it before it tears anything down, so a refusal leaves the
// agent whole.
func (r *platformRepo) CheckDeleteAgent(ctx context.Context, ouID, projectName, agentName string) error {
	_, p, a, err := r.agent(ctx, ouID, projectName, agentName)
	if err != nil {
		return err
	}
	req := modkit.HookRequest{Action: modkit.ActionDelete, OrgID: a.OrgID.String(), ID: a.ID.String(), Object: agentObject(p.Name, a)}
	return coreext.Begin(ctx, modkit.ResourceAgent).Run(ctx, nil, modkit.Validate, req, nil)
}

// DeleteAgent deletes an agent. Modules clean up in their finalize hooks,
// which cannot refuse, so rolling back a half-created agent always works.
func (r *platformRepo) DeleteAgent(ctx context.Context, ouID, projectName, agentName string) error {
	_, p, a, err := r.agent(ctx, ouID, projectName, agentName)
	if err != nil {
		return err
	}
	op := coreext.Begin(ctx, modkit.ResourceAgent)
	stored := agentObject(p.Name, a)
	req := modkit.HookRequest{Action: modkit.ActionDelete, OrgID: a.OrgID.String(), ID: a.ID.String(), Object: stored}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_ = op.Run(ctx, tx, modkit.Finalize, req, nil)
		if err := tx.Delete(&models.Agent{}, "id = ?", a.ID).Error; err != nil {
			return err
		}
		return emit(ctx, op, tx, modkit.EventAgentDeleted, a.OrgID.String(), a.Name, stored)
	})
}

// agentObject is an agent as module hooks and events see it.
func agentObject(projectName string, a *models.Agent) map[string]any {
	labels := map[string]string{}
	for _, l := range a.Labels {
		labels[l.LabelKey] = deref(l.LabelValue)
	}
	return map[string]any{
		"id": a.ID.String(), "orgId": a.OrgID.String(), "projectId": a.ProjectID.String(), "projectName": projectName,
		"name": a.Name, "displayName": a.DisplayName, "description": deref(a.Description),
		"provisioning": a.ProvisioningType, "labels": labels,
	}
}

func withObject(req modkit.HookRequest, id string, object map[string]any) modkit.HookRequest {
	req.ID, req.Object = id, object
	return req
}

// emit records a core event for module subscribers inside tx.
func emit(ctx context.Context, op coreext.Operation, tx *gorm.DB, eventType, orgID, subject string, object map[string]any) error {
	data, err := json.Marshal(object)
	if err != nil {
		return err
	}
	return op.Emit(ctx, tx, modkit.Event{Type: eventType, OrgID: orgID, Subject: subject, Data: data})
}

func (r *platformRepo) ListAgents(ctx context.Context, ouID, projectName string) ([]*models.AgentResponse, error) {
	org, err := r.orgByOUID(ctx, ouID)
	if err != nil {
		return nil, err
	}
	p, err := r.project(ctx, org, projectName)
	if err != nil {
		return nil, err
	}
	var agents []models.Agent
	if err := r.db.WithContext(ctx).Preload("Labels").
		Where("org_id = ? AND project_id = ?", org.ID, p.ID).Order("created_at DESC, id").Find(&agents).Error; err != nil {
		return nil, err
	}
	out := make([]*models.AgentResponse, 0, len(agents))
	for i := range agents {
		out = append(out, agentResponse(p.Name, &agents[i]))
	}
	return out, nil
}

func (r *platformRepo) CountProjectAgents(ctx context.Context, ouID, projectName string) (int, error) {
	org, err := r.orgByOUID(ctx, ouID)
	if err != nil {
		return 0, err
	}
	p, err := r.project(ctx, org, projectName)
	if err != nil {
		return 0, err
	}
	var count int64
	err = r.db.WithContext(ctx).Model(&models.Agent{}).Where("org_id = ? AND project_id = ?", org.ID, p.ID).Count(&count).Error
	return int(count), err
}

func (r *platformRepo) AgentExists(ctx context.Context, ouID, projectName, agentName string) (bool, error) {
	_, _, _, err := r.agent(ctx, ouID, projectName, agentName)
	if errors.Is(err, utils.ErrAgentNotFound) {
		return false, nil
	}
	return err == nil, err
}

func environmentResponse(e *models.Environment) *models.EnvironmentResponse {
	return &models.EnvironmentResponse{
		UUID:         e.ID.String(),
		Name:         e.Name,
		DisplayName:  e.DisplayName,
		IsProduction: e.IsProduction,
		CreatedAt:    e.CreatedAt,
	}
}

func (r *platformRepo) GetEnvironment(ctx context.Context, ouID, _ string) (*models.EnvironmentResponse, error) {
	org, err := r.orgByOUID(ctx, ouID)
	if err != nil {
		return nil, err
	}
	var env models.Environment
	err = r.db.WithContext(ctx).Where("org_id = ? AND name = ?", org.ID, models.DefaultEnvironmentName).First(&env).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrEnvironmentNotFound
	}
	if err != nil {
		return nil, err
	}
	return environmentResponse(&env), nil
}

func (r *platformRepo) ListEnvironments(ctx context.Context, ouID string) ([]*models.EnvironmentResponse, error) {
	env, err := r.GetEnvironment(ctx, ouID, models.DefaultEnvironmentName)
	if err != nil {
		return nil, err
	}
	return []*models.EnvironmentResponse{env}, nil
}

// IsDefaultEnvironment reports whether name addresses the only environment.
// An empty name is treated as the default.
func IsDefaultEnvironment(name string) bool {
	return name == "" || strings.EqualFold(name, models.DefaultEnvironmentName)
}
