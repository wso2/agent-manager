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

package services

import (
	"context"
	"fmt"
	"regexp"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// LLMProviderTemplateService serves LLM provider templates: the built-in
// ones, which are read-only, and the organization's own.
type LLMProviderTemplateService interface {
	// List is one page of the built-in templates followed by the
	// organization's, and how many there are in all.
	List(ctx context.Context, ouID string, limit, offset int32) ([]*models.LLMProviderTemplateResponse, int32, error)
	Get(ctx context.Context, ouID, handle string) (*models.LLMProviderTemplateResponse, error)
	Create(ctx context.Context, ouID string, in repositories.LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error)
	Update(ctx context.Context, ouID string, in repositories.LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error)
	Delete(ctx context.Context, ouID, handle string) error

	// GetTx, CreateTx and UpdateTx do what Get, Create and Update do, through tx, which they never leave, so a
	// caller can make them part of its own transaction. The organization must already exist. CreateTx keeps
	// in.CreatedBy as given.
	GetTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (*models.LLMProviderTemplateResponse, error)
	// LockTx is GetTx that also locks an organization template's row until tx ends, so it cannot be deleted
	// before tx commits; a built-in template has no row and is not locked.
	LockTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (*models.LLMProviderTemplateResponse, error)
	CreateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error)
	UpdateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error)
}

type llmProviderTemplateService struct {
	repo repositories.LLMProviderTemplateRepository
}

// NewLLMProviderTemplateService returns the template service over repo.
func NewLLMProviderTemplateService(repo repositories.LLMProviderTemplateRepository) LLMProviderTemplateService {
	return &llmProviderTemplateService{repo: repo}
}

// templateHandlePattern is a template's handle: what providers name it by.
var templateHandlePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,255}$`)

func validateTemplateHandle(handle string) error {
	if !templateHandlePattern.MatchString(handle) {
		return httpx.NewInvalidInputError("Invalid template handle",
			"a template handle is 1 to 255 letters, digits, '-' or '_'")
	}
	return nil
}

// maxTemplateOpenAPI is the largest OpenAPI specification a template stores, in bytes.
const maxTemplateOpenAPI = 10 << 20

// writableInput is writable for a template being stored, refusing too large a specification as well.
func writableInput(in repositories.LLMProviderTemplateInput) error {
	if err := writable(in.Handle); err != nil {
		return err
	}
	if m := in.Metadata; m != nil && len(m.OpenAPISpec) > maxTemplateOpenAPI {
		return httpx.NewInvalidInputError("Invalid OpenAPI specification",
			fmt.Sprintf("a template's OpenAPI specification is at most %d bytes", maxTemplateOpenAPI))
	}
	return nil
}

// writable refuses a change to a built-in template.
func writable(handle string) error {
	if err := validateTemplateHandle(handle); err != nil {
		return err
	}
	if _, ok := models.BuiltInLLMProviderTemplate(handle); ok {
		return utils.ErrLLMProviderTemplateReadOnly
	}
	return nil
}

func (s *llmProviderTemplateService) List(ctx context.Context, ouID string, limit, offset int32) ([]*models.LLMProviderTemplateResponse, int32, error) {
	own, err := s.repo.List(ctx, ouID)
	if err != nil {
		return nil, 0, err
	}
	builtIn := models.BuiltInLLMProviderTemplates()
	all := make([]*models.LLMProviderTemplateResponse, 0, len(builtIn)+len(own))
	for i := range builtIn {
		all = append(all, &builtIn[i])
	}
	all = append(all, own...)
	total := int32(len(all))
	start := min(offset, total)
	end := min(start+limit, total)
	return all[start:end], total, nil
}

func (s *llmProviderTemplateService) Get(ctx context.Context, ouID, handle string) (*models.LLMProviderTemplateResponse, error) {
	if err := validateTemplateHandle(handle); err != nil {
		return nil, err
	}
	if t, ok := models.BuiltInLLMProviderTemplate(handle); ok {
		return &t, nil
	}
	return s.repo.Get(ctx, ouID, handle)
}

func (s *llmProviderTemplateService) GetTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (*models.LLMProviderTemplateResponse, error) {
	if err := validateTemplateHandle(handle); err != nil {
		return nil, err
	}
	if t, ok := models.BuiltInLLMProviderTemplate(handle); ok {
		return &t, nil
	}
	t, err := s.repo.GetTx(ctx, tx, orgID, handle)
	if err != nil {
		return nil, fmt.Errorf("reading LLM provider template %q: %w", handle, err)
	}
	return t, nil
}

func (s *llmProviderTemplateService) LockTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (*models.LLMProviderTemplateResponse, error) {
	if err := validateTemplateHandle(handle); err != nil {
		return nil, err
	}
	if t, ok := models.BuiltInLLMProviderTemplate(handle); ok {
		return &t, nil
	}
	locked, err := s.repo.LockTx(ctx, tx, orgID, handle)
	if err != nil {
		return nil, fmt.Errorf("locking LLM provider template %q: %w", handle, err)
	}
	return repositories.LLMProviderTemplateResponse(locked)
}

func (s *llmProviderTemplateService) CreateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error) {
	if err := writableInput(in); err != nil {
		return nil, err
	}
	t, err := s.repo.CreateTx(ctx, tx, orgID, in)
	if err != nil {
		return nil, fmt.Errorf("creating LLM provider template %q: %w", in.Handle, err)
	}
	return t, nil
}

func (s *llmProviderTemplateService) UpdateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error) {
	if err := writableInput(in); err != nil {
		return nil, err
	}
	t, err := s.repo.UpdateTx(ctx, tx, orgID, in)
	if err != nil {
		return nil, fmt.Errorf("updating LLM provider template %q: %w", in.Handle, err)
	}
	return t, nil
}

func (s *llmProviderTemplateService) Create(ctx context.Context, ouID string, in repositories.LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error) {
	if err := writableInput(in); err != nil {
		return nil, err
	}
	if claims := jwtassertion.GetTokenClaims(ctx); claims != nil {
		in.CreatedBy = claims.Sub
	}
	return s.repo.Create(ctx, ouID, in)
}

func (s *llmProviderTemplateService) Update(ctx context.Context, ouID string, in repositories.LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error) {
	if err := writableInput(in); err != nil {
		return nil, err
	}
	return s.repo.Update(ctx, ouID, in)
}

func (s *llmProviderTemplateService) Delete(ctx context.Context, ouID, handle string) error {
	if err := writable(handle); err != nil {
		return err
	}
	return s.repo.Delete(ctx, ouID, handle)
}
