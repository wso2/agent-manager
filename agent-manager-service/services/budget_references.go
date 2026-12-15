// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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
	"errors"
	"fmt"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// budgetReferences checks that what a budget names exists in the organization: LLM providers,
// API keys, projects, agents and environments in filters and exemptions, and the event destinations its
// warnings use. One value is looked up once per request, so an import of many rows asks for each
// project, agent and provider a single time and reads the API keys and destinations once.
type budgetReferences struct {
	s         *budgetService
	providers map[string]bool
	projects  map[string]bool
	agents    map[string]bool
	envs      map[string]bool
	// apiKeys and channels are read the first time they are needed.
	apiKeys  map[string]bool
	channels map[string]*models.EventDestination
}

func (s *budgetService) newReferences() *budgetReferences {
	return &budgetReferences{
		s: s, providers: map[string]bool{}, projects: map[string]bool{}, agents: map[string]bool{},
		envs: map[string]bool{},
	}
}

// checkAll checks every reference of a new budget: the filters, then the editable ones. A
// reference that does not exist is a *BudgetError; any other failure is err.
func (r *budgetReferences) checkAll(ctx context.Context, ouID string, cfg *models.BudgetConfig) (*BudgetError, error) {
	for i, f := range cfg.Filters {
		if f.ID == nil {
			continue
		}
		field := fmt.Sprintf("spec.filters[%d].id", i)
		if refErr, err := r.check(ctx, ouID, f.Type, *f.ID, deref(f.Project), field); refErr != nil || err != nil {
			return refErr, err
		}
	}
	return r.checkEditable(ctx, ouID, cfg)
}

// checkEditable checks the references an update can change: the exempt providers, API keys,
// projects and agents, and the warning channels.
func (r *budgetReferences) checkEditable(ctx context.Context, ouID string, cfg *models.BudgetConfig) (*BudgetError, error) {
	for i, e := range cfg.Exemptions {
		if e.ID == nil {
			continue
		}
		field := fmt.Sprintf("spec.exemptions[%d].id", i)
		if refErr, err := r.check(ctx, ouID, e.Type, *e.ID, deref(e.Project), field); refErr != nil || err != nil {
			return refErr, err
		}
	}
	return r.checkChannels(ctx, ouID, warningProjects(cfg), cfg.Warnings)
}

// warningProjects are the projects a warning channel must be usable for. A limit shared by several
// projects warns about all of them at once, so none of them decides which channels it may use.
func warningProjects(cfg *models.BudgetConfig) []string {
	projects := models.BudgetProjects(cfg)
	split := cfg.Limit.SplitBy
	if len(projects) > 1 && (split == nil || (split.Type != models.BudgetTypeProject && split.Type != models.BudgetTypeAgent)) {
		return nil
	}
	return projects
}

func (r *budgetReferences) check(ctx context.Context, ouID, typ, id, project, field string) (*BudgetError, error) {
	switch typ {
	case models.BudgetTypeLLMProvider:
		return r.checkProvider(ouID, id, field)
	case models.BudgetTypeProject:
		return r.checkProject(ctx, ouID, id, field)
	case models.BudgetTypeAgent:
		return r.checkAgent(ctx, ouID, project, id, field)
	case models.BudgetTypeAPIKey:
		return r.checkAPIKey(ouID, id, field)
	case models.BudgetTypeEnvironment:
		return r.checkEnvironment(ctx, ouID, id, field)
	}
	return nil, nil //nolint:nilnil // an attribute names nothing to look up
}

func referenceNotFound(field, message string) *BudgetError {
	return newBudgetError(utils.ErrCodeReferenceNotFound, field, message)
}

func (r *budgetReferences) checkProvider(ouID, handle, field string) (*BudgetError, error) {
	exists, seen := r.providers[handle]
	if !seen {
		var err error
		if exists, err = r.s.providerRepo.Exists(handle, ouID); err != nil {
			return nil, fmt.Errorf("failed to check LLM provider %q: %w", handle, err)
		}
		r.providers[handle] = exists
	}
	if !exists {
		return referenceNotFound(field, "Referenced LLM provider not found"), nil
	}
	return nil, nil //nolint:nilnil // the reference exists
}

func (r *budgetReferences) checkProject(ctx context.Context, ouID, name, field string) (*BudgetError, error) {
	exists, seen := r.projects[name]
	if !seen {
		_, err := r.s.ocClient.GetProject(ctx, ouID, name)
		switch {
		case err == nil:
			exists = true
		case errors.Is(err, utils.ErrProjectNotFound), errors.Is(err, utils.ErrNotFound):
		default:
			return nil, fmt.Errorf("failed to get project %q: %w", name, err)
		}
		r.projects[name] = exists
	}
	if !exists {
		return referenceNotFound(field, "Referenced project not found"), nil
	}
	return nil, nil //nolint:nilnil // the reference exists
}

func (r *budgetReferences) checkEnvironment(ctx context.Context, ouID, name, field string) (*BudgetError, error) {
	exists, seen := r.envs[name]
	if !seen {
		_, err := r.s.ocClient.GetEnvironment(ctx, ouID, name)
		switch {
		case err == nil:
			exists = true
		case errors.Is(err, utils.ErrEnvironmentNotFound), errors.Is(err, utils.ErrNotFound):
		default:
			return nil, fmt.Errorf("failed to get environment %q: %w", name, err)
		}
		r.envs[name] = exists
	}
	if !exists {
		return referenceNotFound(field, "Referenced environment not found"), nil
	}
	return nil, nil //nolint:nilnil // the reference exists
}

func (r *budgetReferences) checkAgent(ctx context.Context, ouID, project, name, field string) (*BudgetError, error) {
	key := project + "/" + name
	exists, seen := r.agents[key]
	if !seen {
		_, err := r.s.ocClient.GetComponent(ctx, ouID, project, name)
		switch {
		case err == nil:
			exists = true
		case errors.Is(err, utils.ErrAgentNotFound), errors.Is(err, utils.ErrProjectNotFound), errors.Is(err, utils.ErrNotFound):
		default:
			return nil, fmt.Errorf("failed to get agent %q in project %q: %w", name, project, err)
		}
		r.agents[key] = exists
	}
	if !exists {
		return referenceNotFound(field, "Referenced agent not found"), nil
	}
	return nil, nil //nolint:nilnil // the reference exists
}

// budgetAPIKeyKinds are the artifact kinds whose API keys a budget can name: those of LLM
// providers and proxies, and of the artifacts a platform-hosted agent calls through.
func budgetAPIKeyKinds() []string {
	return append([]string{models.KindLLMProvider, models.KindLLMProxy}, models.AgentArtifactKinds...)
}

// checkAPIKey checks a key of that name exists on one of the organization's artifacts. API keys
// are named per artifact, so the name alone identifies any of them.
func (r *budgetReferences) checkAPIKey(ouID, name, field string) (*BudgetError, error) {
	if r.apiKeys == nil {
		keys, err := r.s.apiKeyRepo.ListPermanentByArtifactKinds(ouID, budgetAPIKeyKinds())
		if err != nil {
			return nil, fmt.Errorf("failed to list API keys: %w", err)
		}
		r.apiKeys = make(map[string]bool, len(keys))
		for i := range keys {
			r.apiKeys[keys[i].Name] = true
		}
	}
	if !r.apiKeys[name] {
		return referenceNotFound(field, "Referenced API key not found"), nil
	}
	return nil, nil //nolint:nilnil // the reference exists
}

// checkChannels checks each warning channel, given by name, is an event destination of the
// organization and is usable for the budget: availability all or org, or projects when the budget's
// project is one of those it lists. A budget counting several projects (models.BudgetProjects) may
// use a channel only when every one of them may; one naming none is organization-level and may use
// only the channels available to all or to the organization.
func (r *budgetReferences) checkChannels(ctx context.Context, ouID string, projects []string, warnings *models.BudgetWarnings) (*BudgetError, error) {
	if warnings == nil || len(warnings.Channels) == 0 {
		return nil, nil //nolint:nilnil // no channels to check
	}
	if r.channels == nil {
		list, err := r.s.eventRepo.ListDestinations(ctx, ouID)
		if err != nil {
			return nil, fmt.Errorf("failed to list event destinations: %w", err)
		}
		r.channels = make(map[string]*models.EventDestination, len(list))
		for i := range list {
			r.channels[list[i].Name] = &list[i]
		}
	}
	if len(projects) == 0 {
		projects = []string{""}
	}
	// The first of the budget's channels, in its order, that cannot be used.
	for i, name := range warnings.Channels {
		field := fmt.Sprintf("spec.warnings.channels[%d]", i)
		d, ok := r.channels[name]
		if !ok {
			return newBudgetError(utils.ErrCodeChannelNotAvailable, field, "Notification channel not found"), nil
		}
		for _, project := range projects {
			if !models.BudgetChannelUsable(d, project) {
				return newBudgetError(utils.ErrCodeChannelNotAvailable, field, "Notification channel is not available"), nil
			}
		}
	}
	return nil, nil //nolint:nilnil // every channel can be used
}
