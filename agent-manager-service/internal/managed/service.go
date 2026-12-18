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

package managed

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// maxSourceLabel is the longest source label managed_resources stores.
const maxSourceLabel = 255

// createAttempts is how many times Apply looks again after its create lost to a row created meanwhile.
const createAttempts = 3

// Service applies the managed-resource rules: which module manages a row, what a module may write, and what is
// refused. Apply and Detach run in the transaction they are given; the host's unit of work puts each call in a
// savepoint, so an error leaves nothing of the call behind.
type Service struct {
	db       *gorm.DB
	adapters map[string]adapter
}

// NewService returns the Service for the core kinds, writing through the core's own services.
func NewService(
	db *gorm.DB,
	templates services.LLMProviderTemplateService, providers services.LLMProviderService, servers services.MCPServerService,
	templateRepo repositories.LLMProviderTemplateRepository, providerRepo repositories.LLMProviderRepository,
	serverRepo repositories.MCPServerRepository, modelSvc services.ModelService, endpointRepo repositories.ModelEndpointRepository,
	modelRepo repositories.ModelRepository,
) *Service {
	return &Service{db: db, adapters: map[string]adapter{
		models.ManagedKindLLMProviderTemplate: templateAdapter{svc: templates, repo: templateRepo},
		models.ManagedKindLLMProvider:         providerAdapter{svc: providers, repo: providerRepo, templates: templates},
		models.ManagedKindMCPServer:           serverAdapter{svc: servers, repo: serverRepo},
		models.ManagedKindModelEndpoint:       modelEndpointAdapter{svc: modelSvc, repo: endpointRepo},
		models.ManagedKindModel:               modelAdapter{svc: modelSvc, repo: modelRepo},
	}}
}

// Kinds is the kinds the Service serves, sorted.
func (s *Service) Kinds() []string {
	kinds := make([]string, 0, len(s.adapters))
	for k := range s.adapters {
		kinds = append(kinds, k)
	}
	slices.Sort(kinds)
	return kinds
}

func (s *Service) adapter(kind string) (adapter, error) {
	a, ok := s.adapters[kind]
	if !ok {
		return nil, fmt.Errorf("managed: no core resource of kind %q", kind)
	}
	return a, nil
}

// Apply writes the row spec names for module, as revision, and records module as its manager. It never
// overwrites a row module does not manage: that is a *modkit.ClashError.
func (s *Service) Apply(
	ctx context.Context, tx *gorm.DB, orgID uuid.UUID, module, kind string, spec any, revision int64, label string,
) (modkit.ApplyResult, error) {
	a, err := s.adapter(kind)
	if err != nil {
		return modkit.ApplyResult{}, err
	}
	handle, err := a.handle(spec)
	if err != nil {
		return modkit.ApplyResult{}, err
	}
	if a.builtin(handle) {
		return modkit.ApplyResult{}, &modkit.ClashError{Owner: "builtin"}
	}
	if utf8.RuneCountInString(label) > maxSourceLabel {
		return modkit.ApplyResult{}, httpx.NewInvalidInputError("Invalid source label",
			fmt.Sprintf("a managed resource's source label is at most %d characters", maxSourceLabel))
	}
	// A row's parent is locked before the row, as every other write of the two does.
	if err := a.lockParent(ctx, tx, orgID, spec); err != nil {
		return modkit.ApplyResult{}, err
	}
	// The events this write raises name the module, the create's included.
	ctx = repositories.WithManager(ctx, module, label)
	for range createAttempts {
		id, desc, err := a.lock(ctx, tx, orgID, handle)
		switch {
		case errors.Is(err, errNoRow):
			id, err = a.create(ctx, tx, orgID, spec, "module:"+module)
			if a.exists(err) {
				continue // created by someone else meanwhile: look again
			}
			if err != nil {
				return modkit.ApplyResult{}, err
			}
			rec := &models.ManagedResource{
				Kind: kind, ResourceID: id, OrgID: orgID, Manager: module, SourceLabel: label,
				Revision: revision, UpdatedAt: dbx.Now(),
			}
			if _, err := insertTx(ctx, tx, rec); err != nil {
				return modkit.ApplyResult{}, err
			}
			return modkit.ApplyResult{ID: id.String(), Outcome: modkit.OutcomeCreated}, nil
		case err != nil:
			return modkit.ApplyResult{}, err
		}
		// The row is locked: its owner is read now, and cannot change before this transaction ends.
		rec, err := getTx(ctx, tx, kind, id)
		if err != nil {
			return modkit.ApplyResult{}, err
		}
		if err := owned(rec, id, module); err != nil {
			return modkit.ApplyResult{}, err
		}
		if revision <= rec.Revision {
			return modkit.ApplyResult{ID: id.String(), Outcome: modkit.OutcomeStale}, nil
		}
		if err := a.update(ctx, tx, orgID, spec, desc); err != nil {
			return modkit.ApplyResult{}, err
		}
		if err := updateTx(ctx, tx, kind, id, revision, label); err != nil {
			return modkit.ApplyResult{}, err
		}
		return modkit.ApplyResult{ID: id.String(), Outcome: modkit.OutcomeUpdated}, nil
	}
	return modkit.ApplyResult{}, fmt.Errorf("managed: %s %q was created and deleted repeatedly while applying it", kind, handle)
}

// owned is nil when module manages the row, and the clash otherwise.
func owned(rec *models.ManagedResource, id uuid.UUID, module string) error {
	switch {
	case rec == nil:
		return &modkit.ClashError{ID: id.String(), Owner: "user"}
	case rec.Manager != module:
		return &modkit.ClashError{ID: id.String(), Owner: "module:" + rec.Manager}
	}
	return nil
}

// Detach ends module's management of the row with the handle; the row stays, as a user's row.
func (s *Service) Detach(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, module, kind, handle string) error {
	a, err := s.adapter(kind)
	if err != nil {
		return err
	}
	id, _, err := a.lock(ctx, tx, orgID, handle)
	if errors.Is(err, errNoRow) {
		return modkit.ErrNotFound
	}
	if err != nil {
		return err
	}
	rec, err := getTx(ctx, tx, kind, id)
	if err != nil {
		return err
	}
	if err := owned(rec, id, module); err != nil {
		return err
	}
	return deleteTx(ctx, tx, kind, id)
}

// List is module's rows of kind in the organization.
func (s *Service) List(ctx context.Context, orgID uuid.UUID, module, kind string) ([]modkit.ManagedRow, error) {
	a, err := s.adapter(kind)
	if err != nil {
		return nil, err
	}
	recs, err := list(ctx, s.db, orgID, kind, module)
	if err != nil || len(recs) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(recs))
	for _, r := range recs {
		ids = append(ids, r.ResourceID)
	}
	handles := map[uuid.UUID]string{}
	for _, chunk := range dbx.Chunks(ids) {
		var rows []struct {
			ID     uuid.UUID
			Handle string
		}
		if err := s.db.WithContext(ctx).Table(a.table()).Select("id, handle").Where("id IN ?", chunk).Scan(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			handles[r.ID] = r.Handle
		}
	}
	out := make([]modkit.ManagedRow, 0, len(recs))
	for _, r := range recs {
		handle, ok := handles[r.ResourceID]
		if !ok {
			continue // deleted since the records were read
		}
		out = append(out, modkit.ManagedRow{Handle: handle, ID: r.ResourceID.String(), Revision: r.Revision})
	}
	return out, nil
}

// Lookup is the managed record of a core row, or nil when no module manages it.
func (s *Service) Lookup(ctx context.Context, db *gorm.DB, kind string, id uuid.UUID) (*models.ManagedResource, error) {
	return getTx(ctx, db, kind, id)
}

// detachAudit is the audit resource and not-found error of each kind, for an administrator's detach.
var detachAudit = map[string]struct {
	resource string
	notFound error
}{
	models.ManagedKindLLMProviderTemplate: {audit.ResourceLLMProviderTemplate, utils.ErrLLMProviderTemplateNotFound},
	models.ManagedKindLLMProvider:         {audit.ResourceLLMProvider, utils.ErrLLMProviderNotFound},
	models.ManagedKindMCPServer:           {audit.ResourceMCPServer, utils.ErrMCPServerNotFound},
	models.ManagedKindModelEndpoint:       {audit.ResourceModelEndpoint, utils.ErrModelEndpointNotFound},
	models.ManagedKindModel:               {audit.ResourceModel, utils.ErrModelNotFound},
}

// AdminDetach ends whichever module's management of the row with the handle, for an administrator: the row stays,
// as a user's row. It is utils.ErrNotManaged when no module manages the row. The detach is recorded before it is
// made, and refused if it cannot be recorded.
func (s *Service) AdminDetach(ctx context.Context, ouID, kind, handle string) error {
	a, err := s.adapter(kind)
	if err != nil {
		return err
	}
	// The built-in endpoint stands for what each gateway provisions, so no user may take it over.
	if kind == models.ManagedKindModelEndpoint && handle == models.BuiltInModelEndpointHandle {
		return utils.ErrModelEndpointBuiltIn
	}
	orgID, err := repositories.EnsureOrg(ctx, s.db, ouID)
	if err != nil {
		return err
	}
	var attempt *audit.Attempt
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		id, _, err := a.lock(ctx, tx, orgID, handle)
		if errors.Is(err, errNoRow) {
			return detachAudit[kind].notFound
		}
		if err != nil {
			return err
		}
		rec, err := getTx(ctx, tx, kind, id)
		if err != nil {
			return err
		}
		if rec == nil {
			return utils.ErrNotManaged
		}
		attempt, err = audit.Begin(ctx, audit.ActionManagedResourceDetach, audit.Org(ouID),
			audit.ResourceNamed(detachAudit[kind].resource, id.String(), handle),
			audit.Detail("module", rec.Manager), audit.Detail("kind", kind))
		if err != nil {
			return err
		}
		return deleteTx(ctx, tx, kind, id)
	})
	if attempt != nil {
		attempt.Complete(ctx, err)
	}
	return err
}
