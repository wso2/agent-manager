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
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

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
	// Identity, when set, is the identity the agent carries from a trusted
	// identity provider, validated and canonical.
	Identity *models.AgentIdentity
}

// AgentDeleteTarget identifies the exact agent and version approved for deletion.
type AgentDeleteTarget struct {
	ID        uuid.UUID
	UpdatedAt time.Time
}

// UpdateAgentInput is the agent after an update.
type UpdateAgentInput struct {
	DisplayName string
	Description string
	// Labels, when non-nil, replace the agent's label set.
	Labels *map[string]string
	// SetIdentity, when true, makes Identity the agent's identity (nil
	// removes it). When false the stored identity is left untouched.
	SetIdentity bool
	Identity    *models.AgentIdentity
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
	// UpdateAgentBasicInfo replaces display name, description and identity;
	// labels, when non-nil, replace the agent's label set. It reports whether
	// the identity changed, and raises agent.updated in the same transaction.
	UpdateAgentBasicInfo(ctx context.Context, ouID, projectName, agentName string, in UpdateAgentInput) (identityChanged bool, err error)
	// CheckDeleteAgent asks the active modules whether the agent may be
	// deleted and returns the exact agent and version they saw. Pass that target
	// through marking and final deletion so name reuse cannot delete another agent.
	CheckDeleteAgent(ctx context.Context, ouID, projectName, agentName string) (AgentDeleteTarget, error)
	MarkAgentDeleting(ctx context.Context, ouID, projectName string, target AgentDeleteTarget) error
	DeleteMarkedAgent(ctx context.Context, ouID, projectName string, target AgentDeleteTarget) error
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
		if err := op.Run(ctx, tx, modkit.Finalize, req); err != nil {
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

func agentResponse(projectName string, a *models.Agent, identity *models.AgentIdentity) *models.AgentResponse {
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
		Identity:     identity,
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

func (r *platformRepo) agentByID(ctx context.Context, ouID string, agentID uuid.UUID) (*orgRef, *models.Project, *models.Agent, error) {
	org, err := r.orgByOUID(ctx, ouID)
	if err != nil {
		return nil, nil, nil, err
	}
	var a models.Agent
	err = r.db.WithContext(ctx).Preload("Labels").Where("org_id = ? AND id = ?", org.ID, agentID).First(&a).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, nil, utils.ErrAgentNotFound
	}
	if err != nil {
		return nil, nil, nil, fmt.Errorf("looking up agent by ID: %w", err)
	}
	var p models.Project
	if err := r.db.WithContext(ctx).Where("org_id = ? AND id = ?", org.ID, a.ProjectID).First(&p).Error; err != nil {
		return nil, nil, nil, fmt.Errorf("looking up agent project by ID: %w", err)
	}
	return org, &p, &a, nil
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
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if in.Identity != nil {
			// Lock first (schema rule 10); writeAgentIdentity takes it again, which is a no-op.
			if err := lockIdentityIssuer(tx, org.ID, in.Identity.Issuer); err != nil {
				return err
			}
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
		if in.Identity != nil {
			if _, err := writeAgentIdentity(tx, org.ID, a.ID, in.Identity); err != nil {
				return err
			}
		}
		return emit(ctx, op, tx, modkit.EventAgentCreated, org.ID.String(), a.Name, agentObject(p.Name, &a, in.Identity))
	})
	if err != nil {
		return nil, err
	}
	return agentResponse(p.Name, &a, in.Identity), nil
}

func (r *platformRepo) GetAgent(ctx context.Context, ouID, projectName, agentName string) (*models.AgentResponse, error) {
	if _, err := EnsureOrg(ctx, r.db, ouID); err != nil {
		return nil, err
	}
	var response *models.AgentResponse
	err := r.withAgentReadSnapshot(ctx, func(tx *gorm.DB) error {
		reader := *r
		reader.db = tx
		_, p, a, err := reader.agent(ctx, ouID, projectName, agentName)
		if err != nil {
			return err
		}
		identity, err := agentIdentity(ctx, tx, a.OrgID, a.ID)
		if err != nil {
			return err
		}
		response = agentResponse(p.Name, a, identity)
		return nil
	})
	return response, err
}

// withAgentReadSnapshot keeps agent, label and identity reads on one database
// snapshot. SQLite's configured transactions take a writer turn, so a plain
// BEGIN on a dedicated connection is needed for read-only work.
func (r *platformRepo) withAgentReadSnapshot(ctx context.Context, read func(*gorm.DB) error) error {
	if r.db.Name() != "sqlite" {
		return r.db.WithContext(ctx).Transaction(read, r.identityReadOptions())
	}
	pool, err := r.db.DB()
	if err != nil {
		return fmt.Errorf("opening agent read snapshot: %w", err)
	}
	conn, err := pool.Conn(ctx)
	if err != nil {
		return fmt.Errorf("opening agent read connection: %w", err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(ctx, "BEGIN DEFERRED"); err != nil {
		return fmt.Errorf("beginning agent read snapshot: %w", err)
	}
	defer func() { _, _ = conn.ExecContext(context.Background(), "ROLLBACK") }()
	reader := r.db.Session(&gorm.Session{NewDB: true, Context: ctx})
	reader.Statement.ConnPool = conn
	return read(reader)
}

func (r *platformRepo) identityReadOptions() *sql.TxOptions {
	if r.db.Name() == "postgres" {
		return &sql.TxOptions{Isolation: sql.LevelRepeatableRead}
	}
	return nil // SQLite holds one read snapshot for the whole transaction.
}

func (r *platformRepo) UpdateAgentBasicInfo(ctx context.Context, ouID, projectName, agentName string, in UpdateAgentInput) (bool, error) {
	_, p, a, err := r.agent(ctx, ouID, projectName, agentName)
	if err != nil {
		return false, err
	}
	op := coreext.Begin(ctx, modkit.ResourceAgent)
	identityChanged := false
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if in.SetIdentity && in.Identity != nil {
			// Keep the issuer lock before the agent lock, as in agent creation.
			if err := lockIdentityIssuer(tx, a.OrgID, in.Identity.Issuer); err != nil {
				return err
			}
		}
		if err := dbx.LockRow(tx, models.Agent{}.TableName(), "id", "org_id = ? AND id = ?", a.OrgID, a.ID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return utils.ErrAgentNotFound
			}
			return fmt.Errorf("locking agent for update: %w", err)
		}
		var state models.Agent
		if err := tx.Select("deleting_at", "updated_at").Where("org_id = ? AND id = ?", a.OrgID, a.ID).First(&state).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return utils.ErrAgentNotFound
			}
			return fmt.Errorf("reading agent deletion state: %w", err)
		}
		if state.DeletingAt != nil {
			return utils.ErrResourceBeingDeleted
		}
		updatedAt := dbx.Now()
		if !updatedAt.After(state.UpdatedAt) {
			updatedAt = state.UpdatedAt.Add(time.Microsecond)
		}
		if err := writeAgentBasicInfo(tx, a, in.DisplayName, in.Description, in.Labels, updatedAt); err != nil {
			return err
		}
		identity := in.Identity
		if in.SetIdentity {
			changed, err := writeAgentIdentity(tx, a.OrgID, a.ID, in.Identity)
			if err != nil {
				return err
			}
			identityChanged = changed
		} else {
			// Kept: read inside the transaction, for the event only.
			stored, err := agentIdentity(ctx, tx, a.OrgID, a.ID)
			if err != nil {
				return fmt.Errorf("reading retained agent identity: %w", err)
			}
			identity = stored
		}
		a.DisplayName, a.Description = in.DisplayName, optional(in.Description)
		if in.Labels != nil {
			a.Labels = a.Labels[:0]
			for k, v := range *in.Labels {
				a.Labels = append(a.Labels, models.AgentLabel{AgentID: a.ID, OrgID: a.OrgID, LabelKey: k, LabelValue: optional(v)})
			}
		} else {
			a.Labels = nil
			if err := tx.Where("org_id = ? AND agent_id = ?", a.OrgID, a.ID).Find(&a.Labels).Error; err != nil {
				return fmt.Errorf("reading retained agent labels: %w", err)
			}
		}
		object := agentObject(p.Name, a, identity)
		object["identityChanged"] = identityChanged
		return emit(ctx, op, tx, modkit.EventAgentUpdated, a.OrgID.String(), a.Name, object)
	})
	if err != nil {
		return false, err
	}
	return identityChanged, nil
}

func writeAgentBasicInfo(tx *gorm.DB, a *models.Agent, displayName, description string, labels *map[string]string, updatedAt time.Time) error {
	result := tx.Model(&models.Agent{}).Where("org_id = ? AND id = ?", a.OrgID, a.ID).Updates(map[string]interface{}{
		"display_name": displayName,
		"description":  optional(description),
		"updated_at":   updatedAt,
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return utils.ErrAgentNotFound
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
func (r *platformRepo) CheckDeleteAgent(ctx context.Context, ouID, projectName, agentName string) (AgentDeleteTarget, error) {
	if _, err := EnsureOrg(ctx, r.db, ouID); err != nil {
		return AgentDeleteTarget{}, err
	}
	var req modkit.HookRequest
	var target AgentDeleteTarget
	err := r.withAgentReadSnapshot(ctx, func(tx *gorm.DB) error {
		reader := *r
		reader.db = tx
		_, p, a, err := reader.agent(ctx, ouID, projectName, agentName)
		if err != nil {
			return err
		}
		identity, err := agentIdentity(ctx, tx, a.OrgID, a.ID)
		if err != nil {
			return err
		}
		req = modkit.HookRequest{Action: modkit.ActionDelete, OrgID: a.OrgID.String(), ID: a.ID.String(), Object: agentObject(p.Name, a, identity)}
		target = AgentDeleteTarget{ID: a.ID, UpdatedAt: a.UpdatedAt}
		return nil
	})
	if err != nil {
		return AgentDeleteTarget{}, err
	}
	if err := coreext.Begin(ctx, modkit.ResourceAgent).Run(ctx, nil, modkit.Validate, req); err != nil {
		return AgentDeleteTarget{}, err
	}
	return target, nil
}

// MarkAgentDeleting closes the identity update window before external cleanup starts.
// A repeat delete may resume after an interrupted cleanup.
func (r *platformRepo) MarkAgentDeleting(ctx context.Context, ouID, projectName string, target AgentDeleteTarget) error {
	if target.ID == uuid.Nil {
		return utils.ErrAgentNotFound
	}
	_, p, a, err := r.agentByID(ctx, ouID, target.ID)
	if err != nil {
		return err
	}
	if p.Name != projectName {
		return utils.ErrAgentNotFound
	}
	result := r.db.WithContext(ctx).Model(&models.Agent{}).
		Where("org_id = ? AND id = ? AND updated_at = ?", a.OrgID, target.ID, target.UpdatedAt).Update("deleting_at", dbx.Now())
	if result.Error != nil {
		return fmt.Errorf("marking agent for deletion: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		var count int64
		if err := r.db.WithContext(ctx).Model(&models.Agent{}).Where("org_id = ? AND id = ?", a.OrgID, a.ID).Count(&count).Error; err != nil {
			return fmt.Errorf("checking agent after delete validation: %w", err)
		}
		if count == 0 {
			return utils.ErrAgentNotFound
		}
		return fmt.Errorf("%w: agent changed during delete validation; retry the delete", httpx.ErrConflict)
	}
	return nil
}

// DeleteAgent deletes an agent. Modules clean up in their finalize hooks,
// which cannot refuse, so rolling back a half-created agent always works.
func (r *platformRepo) DeleteAgent(ctx context.Context, ouID, projectName, agentName string) error {
	_, p, a, err := r.agent(ctx, ouID, projectName, agentName)
	if err != nil {
		return err
	}
	return r.deleteAgent(ctx, p, a, false)
}

// DeleteMarkedAgent finishes deletion of the originally validated agent, even
// when another agent has since taken its name.
func (r *platformRepo) DeleteMarkedAgent(ctx context.Context, ouID, projectName string, target AgentDeleteTarget) error {
	if target.ID == uuid.Nil {
		return utils.ErrAgentNotFound
	}
	_, p, a, err := r.agentByID(ctx, ouID, target.ID)
	if err != nil {
		return err
	}
	if p.Name != projectName {
		return utils.ErrAgentNotFound
	}
	return r.deleteAgent(ctx, p, a, true)
}

func (r *platformRepo) deleteAgent(ctx context.Context, p *models.Project, a *models.Agent, requireMarked bool) error {
	op := coreext.Begin(ctx, modkit.ResourceAgent)
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := dbx.LockRow(tx, models.Agent{}.TableName(), "id", "org_id = ? AND id = ?", a.OrgID, a.ID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return utils.ErrAgentNotFound
			}
			return fmt.Errorf("locking agent for deletion: %w", err)
		}
		if err := tx.Preload("Labels").Where("org_id = ? AND id = ?", a.OrgID, a.ID).First(a).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return utils.ErrAgentNotFound
			}
			return fmt.Errorf("reloading agent for deletion: %w", err)
		}
		if requireMarked && a.DeletingAt == nil {
			return fmt.Errorf("%w: agent is not marked for deletion", httpx.ErrConflict)
		}
		identity, err := agentIdentity(ctx, tx, a.OrgID, a.ID)
		if err != nil {
			return err
		}
		stored := agentObject(p.Name, a, identity)
		req := modkit.HookRequest{Action: modkit.ActionDelete, OrgID: a.OrgID.String(), ID: a.ID.String(), Object: stored}
		_ = op.Run(ctx, tx, modkit.Finalize, req)
		// The foreign key cascades too; deleting it here keeps the delete explicit on every database.
		if err := tx.Delete(&models.AgentIdentityRow{}, "org_id = ? AND agent_id = ?", a.OrgID, a.ID).Error; err != nil {
			return fmt.Errorf("removing agent identity: %w", err)
		}
		if err := tx.Delete(&models.Agent{}, "id = ?", a.ID).Error; err != nil {
			return err
		}
		return emit(ctx, op, tx, modkit.EventAgentDeleted, a.OrgID.String(), a.Name, stored)
	})
}

// agentObject is an agent as module hooks and events see it, with its
// identity from a trusted identity provider when it has one.
func agentObject(projectName string, a *models.Agent, identity *models.AgentIdentity) map[string]any {
	labels := map[string]string{}
	for _, l := range a.Labels {
		labels[l.LabelKey] = deref(l.LabelValue)
	}
	object := map[string]any{
		"id": a.ID.String(), "orgId": a.OrgID.String(), "projectId": a.ProjectID.String(), "projectName": projectName,
		"name": a.Name, "displayName": a.DisplayName, "description": deref(a.Description),
		"provisioning": a.ProvisioningType, "labels": labels,
	}
	if identity != nil {
		object["identity"] = toModkitIdentity(identity)
	}
	return object
}

// emit records a core event for module subscribers inside tx. The payload can
// carry an agent's identity claims, so the statement is logged without its
// parameters.
func emit(ctx context.Context, op coreext.Operation, tx *gorm.DB, eventType, orgID, subject string, object map[string]any) error {
	data, err := json.Marshal(object)
	if err != nil {
		return err
	}
	return op.Emit(ctx, withoutSQLParams(tx), modkit.Event{Type: eventType, OrgID: orgID, Subject: subject, Data: data})
}

func (r *platformRepo) ListAgents(ctx context.Context, ouID, projectName string) ([]*models.AgentResponse, error) {
	if _, err := EnsureOrg(ctx, r.db, ouID); err != nil {
		return nil, err
	}
	var out []*models.AgentResponse
	err := r.withAgentReadSnapshot(ctx, func(tx *gorm.DB) error {
		reader := *r
		reader.db = tx
		org, err := reader.orgByOUID(ctx, ouID)
		if err != nil {
			return err
		}
		p, err := reader.project(ctx, org, projectName)
		if err != nil {
			return err
		}
		var agents []models.Agent
		if err := tx.Preload("Labels").Where("org_id = ? AND project_id = ?", org.ID, p.ID).
			Order("created_at DESC, id").Find(&agents).Error; err != nil {
			return err
		}
		ids := make([]uuid.UUID, 0, len(agents))
		for i := range agents {
			ids = append(ids, agents[i].ID)
		}
		identities, err := agentIdentities(ctx, tx, org.ID, ids)
		if err != nil {
			return err
		}
		out = make([]*models.AgentResponse, 0, len(agents))
		for i := range agents {
			out = append(out, agentResponse(p.Name, &agents[i], identities[agents[i].ID]))
		}
		return nil
	})
	return out, err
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
