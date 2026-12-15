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
	"fmt"
	"math"

	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

// otherKeys stands in for the name of an API key the caller is not shown. Gateways take no key name
// with a space or a capital, so it names no key.
const otherKeys = "Other keys"

// shownKeys are the API key names a caller is shown: only names in the key lists their permissions
// let them open, whatever their role.
type shownKeys struct {
	// provider are the names in the LLM provider key lists.
	provider map[string]bool
	// proxy are the names in the LLM proxy key lists: every proxy's for a caller who manages proxy
	// keys, else the proxies of agents they can read.
	proxy map[string]bool
	// named are the names that identify a listed key on their own: a name in a list the caller can
	// open that no provider key they cannot list also has.
	named map[string]bool
}

// shownKeysFor returns what the caller of ctx is shown. A context that carries no permissions is shown
// no name.
func shownKeysFor(ctx context.Context, repo repositories.APIKeyRepository, ouID string) (shownKeys, error) {
	can := func(perm rbac.Permission) bool {
		_, missing := jwtassertion.FirstMissingScope(ctx, perm)
		return !missing
	}
	names := func(keys []models.StoredAPIKey, err error) (map[string]bool, error) {
		if err != nil {
			return nil, fmt.Errorf("failed to list API keys: %w", err)
		}
		out := make(map[string]bool, len(keys))
		for _, k := range keys {
			out[k.Name] = true
		}
		return out, nil
	}
	ofKinds := func(kinds ...string) (map[string]bool, error) {
		return names(repo.ListPermanentByArtifactKinds(ouID, kinds))
	}
	shown := shownKeys{provider: map[string]bool{}, proxy: map[string]bool{}, named: map[string]bool{}}
	var err error
	if can(rbac.LLMProviderAPIKeyManage) {
		if shown.provider, err = ofKinds(models.KindLLMProvider); err != nil {
			return shownKeys{}, err
		}
	}
	switch {
	case can(rbac.LLMProxyAPIKeyManage):
		if shown.proxy, err = ofKinds(models.KindLLMProxy); err != nil {
			return shownKeys{}, err
		}
	case can(rbac.AgentRead):
		// An agent's model configuration lists the keys of its proxy.
		if shown.proxy, err = names(repo.ListPermanentByAgentProxies(ouID)); err != nil {
			return shownKeys{}, err
		}
	}
	agent := map[string]bool{}
	if can(rbac.AgentAPIKeyManage) {
		if agent, err = ofKinds(models.AgentArtifactKinds...); err != nil {
			return shownKeys{}, err
		}
	}
	for _, list := range []map[string]bool{shown.provider, shown.proxy, agent} {
		for name := range list {
			shown.named[name] = true
		}
	}
	if len(shown.named) > 0 && !can(rbac.LLMProviderAPIKeyManage) {
		provider, err := ofKinds(models.KindLLMProvider)
		if err != nil {
			return shownKeys{}, err
		}
		for name := range provider {
			delete(shown.named, name)
		}
	}
	return shown, nil
}

// ofRequest is the name to show for the key of a counted request. A request with a project came
// through an LLM proxy, so its key is a proxy's; one without called a provider.
func (k shownKeys) ofRequest(project, name string) string {
	if (project != "" && k.proxy[name]) || (project == "" && k.provider[name]) {
		return name
	}
	return otherKeys
}

// ofName is the name to show where only the name is known.
func (k shownKeys) ofName(name string) string {
	if k.named[name] {
		return name
	}
	return otherKeys
}

// namesAPIKey reports whether a filter or exemption of the budget names an API key.
func namesAPIKey(c models.BudgetConfig) bool {
	for _, f := range c.Filters {
		if f.Type == models.BudgetTypeAPIKey && f.ID != nil {
			return true
		}
	}
	for _, x := range c.Exemptions {
		if x.Type == models.BudgetTypeAPIKey && x.ID != nil {
			return true
		}
	}
	return false
}

// hideKeys returns c with the API key names the caller is not shown replaced, once in the filters and
// once in the exemptions. c itself is not changed.
func hideKeys(c models.BudgetConfig, shown shownKeys) models.BudgetConfig {
	other := otherKeys
	hidden := func(typ string, id *string) bool {
		return typ == models.BudgetTypeAPIKey && id != nil && shown.ofName(*id) != *id
	}
	filters, listed := make([]models.BudgetFilter, 0, len(c.Filters)), false
	for _, f := range c.Filters {
		if hidden(f.Type, f.ID) {
			if listed {
				continue
			}
			f.ID, listed = &other, true
		}
		filters = append(filters, f)
	}
	exemptions, listed := make([]models.BudgetExemption, 0, len(c.Exemptions)), false
	for _, x := range c.Exemptions {
		if hidden(x.Type, x.ID) {
			if listed {
				continue
			}
			x.ID, listed = &other, true
		}
		exemptions = append(exemptions, x)
	}
	c.Filters, c.Exemptions = filters, exemptions
	return c
}

// addCounts adds two request counts; a sum that does not fit is the largest count.
func addCounts(a, b int64) int64 {
	if b > math.MaxInt64-a {
		return math.MaxInt64
	}
	return a + b
}
