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
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// mcpServerSecretOwner is the owner_kind of an MCP server's credential.
const mcpServerSecretOwner = modkit.ResourceMCPServer

// MCPServerInput is what a create or update stores of an MCP server. The auth Value is a new credential and a nil
// Value keeps the one the server has; an auth block left out removes it. Tools, Prompts, Resources and ServerInfo
// are stored as given, or not at all when nil.
type MCPServerInput struct {
	Handle string
	// Project is the handle of the project the server lives in; empty for an organization-level server. It is
	// fixed once the server is created.
	Project      string
	DisplayName  string
	Description  string
	Upstream     models.MCPServerUpstream
	SpecVersions []string
	Tools        json.RawMessage
	Prompts      json.RawMessage
	Resources    json.RawMessage
	ServerInfo   json.RawMessage
	CreatedBy    string
	// ExpectedUpdatedAt, when set, is the revision the update was built from: Update refuses with
	// utils.ErrStaleUpdate when the stored server has changed since. Zero applies the update as given.
	ExpectedUpdatedAt time.Time
}

// MCPServerRepository stores an organization's MCP servers. Their credentials
// are secrets the server owns; modules learn of every change through the
// server events, raised in the change's transaction.
//
// MCPServerListFilter narrows List. The zero value lists organization-level servers only.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/mcp_server_repository_mock.go . MCPServerRepository:MCPServerRepositoryMock
type MCPServerListFilter struct {
	// Project, a project's handle, adds that project's servers to the organization-level ones.
	Project string
	// AllProjects adds every project's servers. Project is ignored.
	AllProjects bool
}

type MCPServerRepository interface {
	// List lists the organization's MCP servers, oldest first.
	List(ctx context.Context, ouID string, f MCPServerListFilter) ([]*models.MCPServerResponse, error)
	// Get is utils.ErrMCPServerNotFound when the organization has no server with the handle.
	Get(ctx context.Context, ouID, handle string) (*models.MCPServerResponse, error)
	// Create is utils.ErrMCPServerExists when the handle is taken.
	Create(ctx context.Context, ouID string, in MCPServerInput) (*models.MCPServerResponse, error)
	// Update replaces everything but the handle and the creator.
	Update(ctx context.Context, ouID string, in MCPServerInput) (*models.MCPServerResponse, error)
	// Delete runs the modules' delete hooks, which may refuse it, and deletes the server with its credential.
	Delete(ctx context.Context, ouID, handle string) error

	// The Tx functions run in tx and never open a connection, so a caller can make them part of its own
	// transaction. The organization must already exist. A Tx function that fails may leave part of its writes in
	// tx: the caller rolls tx back, or runs the call in a savepoint of its own, unless the error is a create's
	// handle-taken error, which writes nothing.

	// LockTx locks the server's row until tx ends and returns it.
	LockTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (*models.MCPServer, error)
	// CreateTx is Create, in tx. A lost race on the handle writes nothing, credential included.
	CreateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in MCPServerInput) (*models.MCPServerResponse, error)
	// UpdateTx is Update, in tx; it locks the row first.
	UpdateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in MCPServerInput) (*models.MCPServerResponse, error)
}

type mcpServerRepo struct {
	db      *gorm.DB
	secrets *SecretStore
}

// NewMCPServerRepo returns the MCP server repository on db, keeping credentials in secrets.
func NewMCPServerRepo(db *gorm.DB, secrets *SecretStore) MCPServerRepository {
	return &mcpServerRepo{db: db, secrets: secrets}
}

// rawJSON is a stored JSON column, nil when it holds nothing.
func rawJSON(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return raw
}

// mcpServerResponse reads a stored MCP server.
func mcpServerResponse(s *models.MCPServer) (*models.MCPServerResponse, error) {
	out := &models.MCPServerResponse{
		UUID: s.ID.String(), OrgID: s.OrgID.String(), Handle: s.Handle, DisplayName: s.DisplayName,
		Description: deref(s.Description), Upstream: models.MCPServerUpstream{URL: s.URL},
		Tools: rawJSON(s.Tools), Prompts: rawJSON(s.Prompts), Resources: rawJSON(s.Resources), ServerInfo: rawJSON(s.ServerInfo),
		CreatedBy: deref(s.CreatedBy), CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
	}
	if s.ProjectID != nil {
		out.ProjectID = s.ProjectID.String()
	}
	if s.AuthType != nil {
		out.Upstream.Auth = &models.MCPServerAuth{Type: *s.AuthType, Header: deref(s.AuthHeader), SecretID: s.SecretID}
	}
	if raw := rawJSON(s.SpecVersions); raw != nil {
		if err := json.Unmarshal(raw, &out.SpecVersions); err != nil {
			return nil, fmt.Errorf("MCP server %q has unreadable spec versions: %w", s.Handle, err)
		}
	}
	return out, nil
}

// MCPServerForModules is an MCP server as modkit describes it: its credential
// by reference only.
func MCPServerForModules(s *models.MCPServerResponse) modkit.MCPServer {
	up := modkit.Upstream{URL: s.Upstream.URL}
	if a := s.Upstream.Auth; a != nil {
		up.AuthType, up.AuthHeader = a.Type, a.Header
		if a.SecretID != nil {
			up.Credential = modkit.CredentialRef{OrgID: s.OrgID, Kind: modkit.ResourceMCPServer, ID: s.UUID}
		}
	}
	return modkit.MCPServer{
		ID: s.UUID, Handle: s.Handle, DisplayName: s.DisplayName, Description: s.Description, Upstream: up,
		ProjectID:    s.ProjectID,
		SpecVersions: s.SpecVersions, Tools: s.Tools, Prompts: s.Prompts, Resources: s.Resources, UpdatedAt: s.UpdatedAt,
	}
}

// mcpServerObject is an MCP server as module hooks and events see it.
func mcpServerObject(s *models.MCPServerResponse) (map[string]any, error) {
	raw, err := json.Marshal(MCPServerForModules(s))
	if err != nil {
		return nil, err
	}
	var out map[string]any
	return out, json.Unmarshal(raw, &out)
}

func (r *mcpServerRepo) row(ctx context.Context, db *gorm.DB, orgID uuid.UUID, handle string) (*models.MCPServer, error) {
	var s models.MCPServer
	err := db.WithContext(ctx).Where("org_id = ? AND handle = ?", orgID, handle).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrMCPServerNotFound
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *mcpServerRepo) List(ctx context.Context, ouID string, f MCPServerListFilter) ([]*models.MCPServerResponse, error) {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	q := r.db.WithContext(ctx).Where("org_id = ?", orgID)
	switch {
	case f.AllProjects:
	case f.Project != "":
		projectID, err := projectIDByName(ctx, r.db, orgID, f.Project)
		if err != nil {
			return nil, err
		}
		q = q.Where("project_id IS NULL OR project_id = ?", projectID)
	default:
		q = q.Where("project_id IS NULL")
	}
	var rows []models.MCPServer
	if err := q.Order("created_at, id").Find(&rows).Error; err != nil {
		return nil, err
	}
	names, err := projectNames(ctx, r.db, orgID, rows...)
	if err != nil {
		return nil, err
	}
	out := make([]*models.MCPServerResponse, 0, len(rows))
	for i := range rows {
		s, err := mcpServerResponse(&rows[i])
		if err != nil {
			return nil, err
		}
		s.ProjectName = names[s.ProjectID]
		out = append(out, s)
	}
	return out, nil
}

// projectIDByName is the id of the organization's project with the handle; utils.ErrProjectNotFound when there is
// none.
func projectIDByName(ctx context.Context, db *gorm.DB, orgID uuid.UUID, name string) (uuid.UUID, error) {
	var p struct{ ID uuid.UUID }
	err := db.WithContext(ctx).Table("projects").Select("id").Where("org_id = ? AND name = ?", orgID, name).Take(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return uuid.Nil, utils.ErrProjectNotFound
	}
	if err != nil {
		return uuid.Nil, err
	}
	return p.ID, nil
}

// projectNames names the projects the servers live in, by project id.
func projectNames(ctx context.Context, db *gorm.DB, orgID uuid.UUID, servers ...models.MCPServer) (map[string]string, error) {
	ids := map[uuid.UUID]struct{}{}
	for _, s := range servers {
		if s.ProjectID != nil {
			ids[*s.ProjectID] = struct{}{}
		}
	}
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	list := make([]uuid.UUID, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	// Chunked: an all-projects listing may name more projects than one statement may bind.
	for _, chunk := range dbx.Chunks(list) {
		var rows []struct {
			ID   uuid.UUID
			Name string
		}
		if err := db.WithContext(ctx).Table("projects").Select("id, name").Where("org_id = ? AND id IN ?", orgID, chunk).
			Scan(&rows).Error; err != nil {
			return nil, fmt.Errorf("failed to read the projects of MCP servers: %w", err)
		}
		for _, p := range rows {
			out[p.ID.String()] = p.Name
		}
	}
	return out, nil
}

// withProjectName names the project the server lives in.
func withProjectName(ctx context.Context, db *gorm.DB, s *models.MCPServer, out *models.MCPServerResponse) error {
	names, err := projectNames(ctx, db, s.OrgID, *s)
	if err != nil {
		return err
	}
	out.ProjectName = names[out.ProjectID]
	return nil
}

func (r *mcpServerRepo) Get(ctx context.Context, ouID, handle string) (*models.MCPServerResponse, error) {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	s, err := r.row(ctx, r.db, orgID, handle)
	if err != nil {
		return nil, err
	}
	out, err := mcpServerResponse(s)
	if err != nil {
		return nil, err
	}
	return out, withProjectName(ctx, r.db, s, out)
}

// fill sets the stored fields of s from in, sealing a new credential, owned by s, and releasing the one it drops.
func (r *mcpServerRepo) fill(tx *gorm.DB, s *models.MCPServer, in MCPServerInput) error {
	if err := r.sealCredential(tx, s, in); err != nil {
		return err
	}
	return fillFields(s, in)
}

// sealCredential stores the credential in names, owned by the server, sets its auth columns, and releases the one
// it replaces.
func (r *mcpServerRepo) sealCredential(tx *gorm.DB, s *models.MCPServer, in MCPServerInput) error {
	current := s.SecretID
	keep := (*uuid.UUID)(nil)
	s.AuthType, s.AuthHeader = nil, nil
	if a := in.Upstream.Auth; a != nil {
		s.AuthType, s.AuthHeader = &a.Type, optional(a.Header)
		if a.Type != authTypeNone {
			switch v := a.Value; {
			case v == nil:
				keep = current
			case *v != "":
				if r.secrets == nil {
					return ErrNoSecretStore
				}
				secretID, err := r.secrets.putCredential(tx, credentialSlot{org: s.OrgID.String(), kind: mcpServerSecretOwner, handle: s.Handle}, s.ID, current, *v)
				if err != nil {
					return fmt.Errorf("failed to store the MCP server credential: %w", err)
				}
				keep = secretID
			}
		}
	}
	if current != nil && (keep == nil || *keep != *current) {
		if err := ReleaseSecret(tx, current); err != nil {
			return err
		}
	}
	s.SecretID = keep
	return nil
}

// fillFields sets everything of the server but its credential.
func fillFields(s *models.MCPServer, in MCPServerInput) error {
	s.DisplayName, s.Description, s.URL = in.DisplayName, optional(in.Description), in.Upstream.URL
	s.Tools, s.Prompts, s.Resources, s.ServerInfo = rawJSON(in.Tools), rawJSON(in.Prompts), rawJSON(in.Resources), rawJSON(in.ServerInfo)
	s.SpecVersions = nil
	if len(in.SpecVersions) > 0 {
		raw, err := json.Marshal(in.SpecVersions)
		if err != nil {
			return err
		}
		s.SpecVersions = raw
	}
	return nil
}

func (r *mcpServerRepo) Create(ctx context.Context, ouID string, in MCPServerInput) (*models.MCPServerResponse, error) {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	var out *models.MCPServerResponse
	err = WithCredentialStaging(ctx, r.db, func(ctx context.Context, tx *gorm.DB) error {
		var err error
		out, err = r.CreateTx(ctx, tx, orgID, in)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *mcpServerRepo) CreateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in MCPServerInput) (*models.MCPServerResponse, error) {
	tx = tx.WithContext(ctx)
	now := dbx.Now()
	s := models.MCPServer{
		ID: NewID(), OrgID: orgID, Handle: in.Handle, CreatedBy: optional(in.CreatedBy), CreatedAt: now, UpdatedAt: now,
	}
	if in.Project != "" {
		projectID, err := projectIDByName(ctx, tx, orgID, in.Project)
		if err != nil {
			return nil, err
		}
		s.ProjectID = &projectID
	}
	if err := fillFields(&s, in); err != nil {
		return nil, err
	}
	// The row goes in first and the credential after it, so a create that loses to an existing handle stores no
	// secret: the caller may carry on and commit its transaction.
	inserted, err := dbx.InsertIfAbsent(tx, &s)
	if err != nil {
		return nil, err
	}
	if !inserted {
		return nil, utils.ErrMCPServerExists
	}
	if err := r.sealCredential(tx, &s, in); err != nil {
		return nil, err
	}
	if err := tx.Model(&models.MCPServer{}).Where("id = ?", s.ID).
		Select("auth_type", "auth_header", "secret_id").UpdateColumns(&s).Error; err != nil {
		return nil, err
	}
	out, err := mcpServerResponse(&s)
	if err != nil {
		return nil, err
	}
	out.ProjectName = in.Project
	if err := r.emit(ctx, tx, modkit.EventMCPServerCreated, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *mcpServerRepo) Update(ctx context.Context, ouID string, in MCPServerInput) (*models.MCPServerResponse, error) {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	var out *models.MCPServerResponse
	err = WithCredentialStaging(ctx, r.db, func(ctx context.Context, tx *gorm.DB) error {
		var err error
		out, err = r.UpdateTx(ctx, tx, orgID, in)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *mcpServerRepo) LockTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (*models.MCPServer, error) {
	err := dbx.LockRow(tx.WithContext(ctx), models.MCPServer{}.TableName(), "updated_at", "org_id = ? AND handle = ?", orgID, handle)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrMCPServerNotFound
	}
	if err != nil {
		return nil, err
	}
	return r.row(ctx, tx, orgID, handle)
}

func (r *mcpServerRepo) UpdateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in MCPServerInput) (*models.MCPServerResponse, error) {
	tx = tx.WithContext(ctx)
	// Locked first, so concurrent updates replace the credential one after the other.
	s, err := r.LockTx(ctx, tx, orgID, in.Handle)
	if err != nil {
		return nil, err
	}
	if !in.ExpectedUpdatedAt.IsZero() && !s.UpdatedAt.Equal(in.ExpectedUpdatedAt) {
		return nil, utils.ErrStaleUpdate
	}
	if err := guardManagedUpdate(ctx, tx, models.ManagedKindMCPServer, s.ID, func() []string {
		return serverChanges(s, in)
	}); err != nil {
		return nil, err
	}
	// The project is fixed once the server is made: its proxy, named after it, lives there too.
	names, err := projectNames(ctx, tx, orgID, *s)
	if err != nil {
		return nil, err
	}
	project := ""
	if s.ProjectID != nil {
		project = names[s.ProjectID.String()]
	}
	if in.Project != project {
		return nil, utils.ErrMCPServerProjectFixed
	}
	if err := r.fill(tx, s, in); err != nil {
		return nil, err
	}
	s.UpdatedAt = dbx.Now()
	if err := tx.Model(&models.MCPServer{}).Where("id = ?", s.ID).
		Select("display_name", "description", "url", "auth_type", "auth_header", "secret_id", "spec_versions",
			"tools", "prompts", "resources", "server_info", "updated_at").
		Updates(s).Error; err != nil {
		return nil, err
	}
	out, err := mcpServerResponse(s)
	if err != nil {
		return nil, err
	}
	out.ProjectName = project
	if err := r.emit(ctx, tx, modkit.EventMCPServerUpdated, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *mcpServerRepo) Delete(ctx context.Context, ouID, handle string) error {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return err
	}
	s, err := r.row(ctx, r.db, orgID, handle)
	if err != nil {
		return err
	}
	stored, err := mcpServerResponse(s)
	if err != nil {
		return err
	}
	object, err := mcpServerObject(stored)
	if err != nil {
		return err
	}
	op := coreext.Begin(ctx, modkit.ResourceMCPServer)
	req := modkit.HookRequest{Action: modkit.ActionDelete, OrgID: stored.OrgID, ID: stored.UUID, Object: object}
	// Modules may refuse the delete while they still use the server.
	if err := op.Run(ctx, nil, modkit.Validate, req); err != nil {
		return err
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Locked before the modules' hooks run, as every write of the row locks it first, so the hooks' writes
		// of module rows never wait while holding what another write of this server is waiting for.
		locked, err := r.LockTx(ctx, tx, orgID, handle)
		if err != nil {
			return err
		}
		// A server deleted and recreated under the handle since the read above is another server.
		if locked.ID != s.ID {
			return utils.ErrMCPServerNotFound
		}
		if err := guardManagedDelete(ctx, tx, models.ManagedKindMCPServer, s.ID); err != nil {
			return err
		}
		// What the delete removes is the row as locked: an update since the read above may have changed it.
		s = locked
		if stored, err = mcpServerResponse(s); err != nil {
			return err
		}
		if object, err = mcpServerObject(stored); err != nil {
			return err
		}
		req.Object = object
		// A module that cannot remove its rows of the server rolls the delete back.
		if err := op.Run(ctx, tx, modkit.Finalize, req); err != nil {
			return err
		}
		res := tx.Delete(&models.MCPServer{}, "id = ?", s.ID)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return utils.ErrMCPServerNotFound
		}
		if err := ReleaseSecret(tx, s.SecretID); err != nil {
			return err
		}
		return emit(ctx, op, tx, modkit.EventMCPServerDeleted, stored.OrgID, stored.Handle, object)
	})
}

// emit raises an MCP server event in tx.
func (r *mcpServerRepo) emit(ctx context.Context, tx *gorm.DB, eventType string, s *models.MCPServerResponse) error {
	object, err := mcpServerObject(s)
	if err != nil {
		return err
	}
	if err := addManaged(ctx, tx, models.ManagedKindMCPServer, s.UUID, object); err != nil {
		return err
	}
	return emit(ctx, coreext.Begin(ctx, modkit.ResourceMCPServer), tx, eventType, s.OrgID, s.Handle, object)
}

// mcpServerCredential reads the credential of an MCP server: utils.ErrMCPServerNotFound when the organization has
// no such server, modkit.ErrNotFound when the server has no credential.
func mcpServerCredential(ctx context.Context, db *gorm.DB, secrets *SecretStore, orgID, id uuid.UUID) (*models.MCPServer, string, error) {
	var s models.MCPServer
	err := db.WithContext(ctx).Where("org_id = ? AND id = ?", orgID, id).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, "", utils.ErrMCPServerNotFound
	}
	if err != nil {
		return nil, "", err
	}
	if s.SecretID == nil {
		return &s, "", modkit.ErrNotFound
	}
	if secrets == nil {
		return &s, "", ErrNoSecretStore
	}
	value, err := secrets.Get(db.WithContext(ctx), s.SecretID)
	return &s, value, err
}

// mcpServerSecretID is the id of the secret holding the server's upstream credential, nil when it has none. A
// server the organization does not have is modkit.ErrNotFound.
func mcpServerSecretID(ctx context.Context, db *gorm.DB, orgID, id uuid.UUID) (*uuid.UUID, error) {
	var s models.MCPServer
	err := db.WithContext(ctx).Select("id", "secret_id").Where("org_id = ? AND id = ?", orgID, id).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, modkit.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.SecretID, nil
}

// serverChanges names the locked fields in changes against the stored server.
func serverChanges(s *models.MCPServer, in MCPServerInput) []string {
	var fields []string
	if in.DisplayName != s.DisplayName {
		fields = append(fields, "displayName")
	}
	auth := in.Upstream.Auth
	if in.Upstream.URL != s.URL || (auth == nil) != (s.AuthType == nil) ||
		(auth != nil && (auth.Type != deref(s.AuthType) || auth.Header != deref(s.AuthHeader) || auth.Value != nil)) {
		fields = append(fields, "upstream")
	}
	var versions []byte
	if len(in.SpecVersions) > 0 {
		versions, _ = json.Marshal(in.SpecVersions)
	}
	if !jsonEqual(versions, s.SpecVersions) {
		fields = append(fields, "mcpSpecVersions")
	}
	for _, f := range []struct {
		name     string
		in, held []byte
	}{
		{"tools", in.Tools, s.Tools},
		{"prompts", in.Prompts, s.Prompts},
		{"resources", in.Resources, s.Resources},
		{"serverInfo", in.ServerInfo, s.ServerInfo},
	} {
		if !jsonEqual(f.in, f.held) {
			fields = append(fields, f.name)
		}
	}
	return fields
}
