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
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

// MCPServerService serves an organization's MCP servers.
type MCPServerService interface {
	// List is one page of the organization's MCP servers, oldest first, and how many there are in all.
	List(ctx context.Context, ouID string, f repositories.MCPServerListFilter, limit, offset int32) ([]*models.MCPServerResponse, int32, error)
	Get(ctx context.Context, ouID, handle string) (*models.MCPServerResponse, error)
	Create(ctx context.Context, ouID string, in repositories.MCPServerInput) (*models.MCPServerResponse, error)
	Update(ctx context.Context, ouID string, in repositories.MCPServerInput) (*models.MCPServerResponse, error)
	Delete(ctx context.Context, ouID, handle string) error
	// FetchServerInfo asks the MCP server at url what it offers, authenticating with auth when it has a header
	// and a value. A URL that is not publicly reachable is ssrf.ErrInvalidURL.
	FetchServerInfo(ctx context.Context, ouID, url string, auth *models.MCPServerAuth) (*models.MCPServerInfo, error)

	// CreateTx and UpdateTx check a server as Create and Update do and write it in tx, which they never leave, so
	// a caller can make them part of its own transaction. The organization must already exist. CreateTx keeps
	// in.CreatedBy as given.
	CreateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.MCPServerInput) (*models.MCPServerResponse, error)
	UpdateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.MCPServerInput) (*models.MCPServerResponse, error)
}

type mcpServerService struct {
	repo  repositories.MCPServerRepository
	probe *MCPServerProbe
}

// NewMCPServerService returns the MCP server service over repo; probe asks servers what they offer.
func NewMCPServerService(repo repositories.MCPServerRepository, probe *MCPServerProbe) MCPServerService {
	return &mcpServerService{repo: repo, probe: probe}
}

// maxMCPServerDescription is the longest description an MCP server stores.
const maxMCPServerDescription = 1024

func validateMCPServerHandle(handle string) error {
	if !templateHandlePattern.MatchString(handle) {
		return httpx.NewInvalidInputError("Invalid MCP server handle",
			"an MCP server handle is 1 to 255 letters, digits, '-' or '_'")
	}
	return nil
}

// validateMCPServer checks what a create or update stores.
func validateMCPServer(in *repositories.MCPServerInput) error {
	if err := validateMCPServerHandle(in.Handle); err != nil {
		return err
	}
	if len(in.Description) > maxMCPServerDescription {
		return httpx.NewInvalidInputError("Invalid MCP server description",
			fmt.Sprintf("a description is at most %d characters", maxMCPServerDescription))
	}
	in.Upstream.URL = strings.TrimSpace(in.Upstream.URL)
	if in.Upstream.URL == "" {
		return httpx.NewInvalidInputError("Missing upstream", "spec.upstream.url is required")
	}
	if _, err := ssrf.ValidateURLShape(in.Upstream.URL); err != nil {
		return httpx.NewInvalidInputError("Invalid upstream", "spec.upstream.url: "+err.Error())
	}
	if a := in.Upstream.Auth; a != nil {
		if a.Type != upstreamAuthAPIKey && a.Type != upstreamAuthNone {
			return httpx.NewInvalidInputError("Invalid upstream auth",
				fmt.Sprintf("spec.upstream.auth.type must be %q or %q", upstreamAuthAPIKey, upstreamAuthNone))
		}
		if a.Type == upstreamAuthAPIKey && strings.TrimSpace(a.Header) == "" {
			return httpx.NewInvalidInputError("Invalid upstream auth", "spec.upstream.auth.header is required for an api-key")
		}
		// Removing the credential is dropping the auth block; an empty value would do it unseen.
		if a.Type == upstreamAuthAPIKey && a.Value != nil && strings.TrimSpace(*a.Value) == "" {
			return httpx.NewInvalidInputError("Invalid upstream auth",
				"spec.upstream.auth.value is empty; leave it out to keep the credential, or drop the auth block to remove it")
		}
	}
	for _, v := range in.SpecVersions {
		if !isMCPVersionDate(v) {
			return httpx.NewInvalidInputError("Invalid MCP spec version",
				fmt.Sprintf("spec.mcpSpecVersions: %q is not a date (YYYY-MM-DD)", v))
		}
	}
	return nil
}

func (s *mcpServerService) List(ctx context.Context, ouID string, f repositories.MCPServerListFilter, limit, offset int32) ([]*models.MCPServerResponse, int32, error) {
	all, err := s.repo.List(ctx, ouID, f)
	if err != nil {
		return nil, 0, err
	}
	total := int32(len(all))
	start := min(offset, total)
	end := min(start+limit, total)
	return all[start:end], total, nil
}

func (s *mcpServerService) Get(ctx context.Context, ouID, handle string) (*models.MCPServerResponse, error) {
	if err := validateMCPServerHandle(handle); err != nil {
		return nil, err
	}
	return s.repo.Get(ctx, ouID, handle)
}

func (s *mcpServerService) Create(ctx context.Context, ouID string, in repositories.MCPServerInput) (*models.MCPServerResponse, error) {
	if err := validateMCPServer(&in); err != nil {
		return nil, err
	}
	if claims := jwtassertion.GetTokenClaims(ctx); claims != nil {
		in.CreatedBy = claims.Sub
	}
	return s.repo.Create(ctx, ouID, in)
}

func (s *mcpServerService) CreateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.MCPServerInput) (*models.MCPServerResponse, error) {
	if err := validateMCPServer(&in); err != nil {
		return nil, err
	}
	m, err := s.repo.CreateTx(ctx, tx, orgID, in)
	if err != nil {
		return nil, fmt.Errorf("creating MCP server %q: %w", in.Handle, err)
	}
	return m, nil
}

func (s *mcpServerService) UpdateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.MCPServerInput) (*models.MCPServerResponse, error) {
	if err := validateMCPServer(&in); err != nil {
		return nil, err
	}
	m, err := s.repo.UpdateTx(ctx, tx, orgID, in)
	if err != nil {
		return nil, fmt.Errorf("updating MCP server %q: %w", in.Handle, err)
	}
	return m, nil
}

func (s *mcpServerService) Update(ctx context.Context, ouID string, in repositories.MCPServerInput) (*models.MCPServerResponse, error) {
	if err := validateMCPServer(&in); err != nil {
		return nil, err
	}
	return s.repo.Update(ctx, ouID, in)
}

func (s *mcpServerService) Delete(ctx context.Context, ouID, handle string) error {
	if err := validateMCPServerHandle(handle); err != nil {
		return err
	}
	return s.repo.Delete(ctx, ouID, handle)
}

func (s *mcpServerService) FetchServerInfo(ctx context.Context, ouID, url string, auth *models.MCPServerAuth) (*models.MCPServerInfo, error) {
	url = strings.TrimSpace(url)
	if url == "" {
		return nil, fmt.Errorf("%w: url is required", httpx.ErrInvalidInput)
	}
	caller := ""
	if claims := jwtassertion.GetTokenClaims(ctx); claims != nil {
		caller = claims.Sub
	}
	var header, value string
	if auth != nil && auth.Type != upstreamAuthNone && auth.Value != nil {
		header, value = strings.TrimSpace(auth.Header), *auth.Value
	}
	// Probes are limited per user within an organization.
	return s.probe.Fetch(ctx, ouID+"/"+caller, url, header, value)
}
