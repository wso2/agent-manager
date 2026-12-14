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

package services

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/clients/gitprovider"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// RepositoryService defines the interface for repository operations
type RepositoryService interface {
	// ListBranches returns branches for a repository. ouID comes from the caller's
	// token, never the request body — it scopes the secretRef lookup.
	ListBranches(ctx context.Context, req spec.ListBranchesRequest, ouID string, providerType gitprovider.ProviderType, limit, offset int) (*spec.ListBranchesResponse, error)
	// ListCommits returns commits for a repository. ouID comes from the caller's
	// token, never the request body — it scopes the secretRef lookup.
	ListCommits(ctx context.Context, req spec.ListCommitsRequest, ouID string, providerType gitprovider.ProviderType, limit, offset int) (*spec.ListCommitsResponse, error)
	// SetCommitProvider installs an optional deployment-specific commit source.
	// It is called once during startup, before the HTTP server begins serving.
	SetCommitProvider(provider RepositoryCommitProvider)
	// GetLatestCommit returns the SHA of the newest commit on the query's branch
	// that touches its AppPath, or the newest commit on the branch when AppPath is
	// the repository root. It reads the repository the way ListCommits does.
	GetLatestCommit(ctx context.Context, ouID string, query LatestCommitQuery) (string, error)
}

// LatestCommitQuery names the repository, branch and app path of a component
// whose newest commit GetLatestCommit returns.
type LatestCommitQuery struct {
	Owner   string
	Repo    string
	Branch  string
	AppPath string
	// SecretRef names the Git credentials of a private repository; empty for
	// a public one.
	SecretRef string
	// ProjectName and ComponentName let a deployment-specific commit source
	// answer for the component (see RepositoryCommitProvider).
	ProjectName   string
	ComponentName string
}

type repositoryService struct {
	gitCredentialsService GitCredentialsService
	commitProvider        RepositoryCommitProvider
	logger                *slog.Logger
}

// RepositoryCommitProvider lists commits for a deployment-specific component
// source binding. handled=false means no binding exists and the standard
// public/PAT repository path must be used unchanged.
type RepositoryCommitProvider interface {
	ListCommits(ctx context.Context, projectName, componentName string, opts gitprovider.ListCommitsOptions) (result *gitprovider.ListCommitsResponse, handled bool, err error)
}

// NewRepositoryService creates a new repository service
func NewRepositoryService(gitCredentialsService GitCredentialsService, logger *slog.Logger) RepositoryService {
	return &repositoryService{
		gitCredentialsService: gitCredentialsService,
		logger:                logger,
	}
}

func (s *repositoryService) SetCommitProvider(provider RepositoryCommitProvider) {
	s.commitProvider = provider
}

// getGitProviderConfig returns the git provider configuration with token from server config
func getGitProviderConfig() gitprovider.Config {
	cfg := config.GetConfig()
	return gitprovider.Config{
		Token: cfg.GitHub.Token,
	}
}

// getGitProviderConfigWithCredentials returns the git provider configuration with credentials
// Returns error if credentials are invalid or missing
func getGitProviderConfigWithCredentials(creds *GitCredentials) (gitprovider.Config, error) {
	if creds == nil {
		return gitprovider.Config{}, utils.ErrGitSecretInvalidType
	}
	// Only basic-auth with a valid password is supported
	if creds.Type != "basic-auth" || creds.Password == "" {
		return gitprovider.Config{}, utils.ErrGitSecretInvalidType
	}
	return gitprovider.Config{
		Token: creds.Password,
	}, nil
}

// ListBranches returns branches for a repository
func (s *repositoryService) ListBranches(ctx context.Context, req spec.ListBranchesRequest, ouID string, providerType gitprovider.ProviderType, limit, offset int) (*spec.ListBranchesResponse, error) {
	// Determine git provider configuration
	providerConfig := getGitProviderConfig()

	// If secretRef is provided, fetch git credentials from workflow plane OpenBao.
	// A secretRef without an org is a missing-tenant-identity condition, not a
	// reason to fall back to the platform's default (public-repo) credentials.
	if req.HasSecretRef() {
		if ouID == "" {
			return nil, fmt.Errorf("organization identity is required to resolve secretRef %q", req.GetSecretRef())
		}
		creds, err := s.gitCredentialsService.GetGitCredentials(ctx, ouID, req.GetSecretRef())
		if err != nil {
			s.logger.Error("failed to get git credentials", "error", err, "secretRef", req.GetSecretRef(), "ouID", ouID)
			return nil, err
		}
		providerConfig, err = getGitProviderConfigWithCredentials(creds)
		if err != nil {
			s.logger.Error("invalid git credentials", "error", err, "secretRef", req.GetSecretRef())
			return nil, err
		}
		s.logger.Debug("using git credentials for private repository", "secretRef", req.GetSecretRef())
	}

	// Create provider with configuration
	provider, err := gitprovider.NewProvider(providerType, providerConfig)
	if err != nil {
		return nil, err
	}

	// List branches
	includeDefault := false
	if req.IncludeDefault != nil {
		includeDefault = *req.IncludeDefault
	}
	result, err := provider.ListBranches(ctx, req.Owner, req.Repository, gitprovider.ListBranchesOptions{
		IncludeDefault: includeDefault,
	})
	if err != nil {
		return nil, err
	}

	// Convert to response model
	branches := make([]spec.Branch, len(result.Branches))
	for i, b := range result.Branches {
		branches[i] = spec.Branch{
			Name:      b.Name,
			CommitSha: b.CommitSHA,
			IsDefault: b.IsDefault,
		}
	}

	response := &spec.ListBranchesResponse{
		Branches: branches,
		Limit:    int32(limit),
		Offset:   int32(offset),
	}
	if result.HasMore {
		nextOffset := int32(offset + limit)
		response.NextOffset = &nextOffset
	}
	return response, nil
}

// ListCommits returns commits for a repository
func (s *repositoryService) ListCommits(ctx context.Context, req spec.ListCommitsRequest, ouID string, providerType gitprovider.ProviderType, limit, offset int) (*spec.ListCommitsResponse, error) {
	opts := gitprovider.ListCommitsOptions{
		SHA:    req.GetBranch(),
		Path:   req.GetPath(),
		Author: req.GetAuthor(),
		Since:  req.Since,
		Until:  req.Until,
	}

	if s.commitProvider != nil && req.HasProjectName() && req.HasComponentName() {
		result, handled, err := listCommitsWindow(limit, offset, func(page int) (*gitprovider.ListCommitsResponse, bool, error) {
			componentOpts := opts
			componentOpts.PerPage = limit
			componentOpts.Page = page
			return s.commitProvider.ListCommits(ctx, req.GetProjectName(), req.GetComponentName(), componentOpts)
		})
		if err != nil {
			return nil, fmt.Errorf("list commits from component repository binding: %w", err)
		}
		if handled {
			return mapListCommitsResponse(result, limit, offset), nil
		}
	}

	// Determine git provider configuration
	providerConfig := getGitProviderConfig()

	// If secretRef is provided, fetch git credentials from workflow plane OpenBao.
	// A secretRef without an org is a missing-tenant-identity condition, not a
	// reason to fall back to the platform's default (public-repo) credentials.
	if req.HasSecretRef() {
		if ouID == "" {
			return nil, fmt.Errorf("organization identity is required to resolve secretRef %q", req.GetSecretRef())
		}
		creds, err := s.gitCredentialsService.GetGitCredentials(ctx, ouID, req.GetSecretRef())
		if err != nil {
			s.logger.Error("failed to get git credentials", "error", err, "secretRef", req.GetSecretRef(), "ouID", ouID)
			return nil, err
		}
		providerConfig, err = getGitProviderConfigWithCredentials(creds)
		if err != nil {
			s.logger.Error("invalid git credentials", "error", err, "secretRef", req.GetSecretRef())
			return nil, err
		}
		s.logger.Debug("using git credentials for private repository", "secretRef", req.GetSecretRef())
	}

	// Create provider with configuration
	provider, err := gitprovider.NewProvider(providerType, providerConfig)
	if err != nil {
		return nil, err
	}
	// List commits
	result, err := provider.ListCommits(ctx, req.Owner, req.Repo, opts)
	if err != nil {
		return nil, err
	}

	return mapListCommitsResponse(result, limit, offset), nil
}

// listCommitsWindow returns exactly the commits in [offset, offset+limit) from a source
// that only serves fixed-size pages of limit commits. An offset that is not a multiple of
// limit starts part-way into a page, so the window then spans two pages: the tail of the
// page holding offset and the head of the next one. The next page is fetched only when
// the first is full and reports more; HasMore reflects whether anything lies past the
// window. handled=false from the first fetch is passed straight through.
func listCommitsWindow(
	limit, offset int, fetch func(page int) (*gitprovider.ListCommitsResponse, bool, error),
) (*gitprovider.ListCommitsResponse, bool, error) {
	if limit <= 0 {
		return nil, false, fmt.Errorf("limit must be greater than 0, got %d", limit)
	}
	page := offset/limit + 1
	skip := offset % limit

	first, handled, err := fetch(page)
	if err != nil || !handled {
		return first, handled, err
	}
	if first == nil {
		first = &gitprovider.ListCommitsResponse{}
	}
	commits := first.Commits[min(skip, len(first.Commits)):]
	hasMore := first.HasMore

	if skip > 0 && hasMore {
		next, nextHandled, err := fetch(page + 1)
		if err != nil {
			return nil, false, err
		}
		if nextHandled && next != nil {
			commits = append(commits[:len(commits):len(commits)], next.Commits...)
			hasMore = next.HasMore
		}
	}
	if len(commits) > limit {
		commits = commits[:limit]
		hasMore = true
	}
	return &gitprovider.ListCommitsResponse{Commits: commits, HasMore: hasMore}, true, nil
}

func mapListCommitsResponse(result *gitprovider.ListCommitsResponse, limit, offset int) *spec.ListCommitsResponse {
	if result == nil {
		result = &gitprovider.ListCommitsResponse{}
	}
	// Convert to response model
	commits := make([]spec.Commit, len(result.Commits))
	for i, c := range result.Commits {
		shortSHA := c.SHA
		if len(shortSHA) > 7 {
			shortSHA = shortSHA[:7]
		}

		author := spec.CommitAuthor{
			Name:  c.Author.Name,
			Email: c.Author.Email,
		}
		if c.Author.AvatarURL != "" {
			author.AvatarUrl = &c.Author.AvatarURL
		}

		commits[i] = spec.Commit{
			Sha:       c.SHA,
			ShortSha:  shortSHA,
			Message:   c.Message,
			Author:    author,
			Timestamp: c.Timestamp,
			IsLatest:  c.IsLatest,
		}
	}

	response := &spec.ListCommitsResponse{
		Commits: commits,
		Limit:   int32(limit),
		Offset:  int32(offset),
	}
	if result.HasMore {
		nextOffset := int32(offset + limit)
		response.NextOffset = &nextOffset
	}
	return response
}

// GetLatestCommit returns the SHA of the newest commit on the query's branch
// that touches its AppPath. Filtering by the app path keeps a build of one app in
// a repository with several from being pinned to a commit that only changed
// another app. The lookup goes through ListCommits, so it reads the repository
// with the same source and credentials the commit listing does.
func (s *repositoryService) GetLatestCommit(ctx context.Context, ouID string, query LatestCommitQuery) (string, error) {
	req := spec.NewListCommitsRequest(query.Owner, query.Repo)
	if query.Branch != "" {
		req.SetBranch(query.Branch)
	}
	if path := commitPathFilter(query.AppPath); path != "" {
		req.SetPath(path)
	}
	if query.SecretRef != "" {
		req.SetSecretRef(query.SecretRef)
	}
	if query.ProjectName != "" && query.ComponentName != "" {
		req.SetProjectName(query.ProjectName)
		req.SetComponentName(query.ComponentName)
	}

	result, err := s.ListCommits(ctx, *req, ouID, gitprovider.ProviderGitHub, 1, 0)
	if err != nil {
		return "", err
	}
	if len(result.Commits) == 0 {
		return "", gitprovider.ErrNotFound
	}
	return result.Commits[0].Sha, nil
}

// commitPathFilter turns an agent's appPath ("/", "./agents/a", "/agents/a/")
// into the repository-relative path a commit listing filters by ("agents/a").
// The repository root gives no filter, since every commit touches it.
func commitPathFilter(appPath string) string {
	p := strings.TrimSpace(appPath)
	p = strings.TrimPrefix(p, "./")
	p = strings.Trim(p, "/")
	if p == "." {
		return ""
	}
	return p
}
