//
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

package gwsvc

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// otherKeys stands in for the name of an API key the caller is not shown. Gateways take no
// key name with a space or a capital, so it names no key.
const otherKeys = "Other keys"

// shownKeys are the API key names a caller is shown: only names in the key lists their
// permissions let them open, whatever their role.
type shownKeys struct {
	// provider are the names in the LLM provider key lists.
	provider map[string]bool
	// proxy are the names in the LLM proxy key lists: every proxy's for a caller who manages
	// proxy keys, else the proxies of agents they can read.
	proxy map[string]bool
	// named are the names that identify a listed key on their own: a name in a list the caller
	// can open that no provider key they cannot list also has.
	named map[string]bool
}

// shownKeysFor returns what the caller of ctx is shown. Without a permission check, that
// is no name.
func shownKeysFor(
	ctx context.Context, perms *Permissions, repo gwrepo.APIKeyRepository, core modkit.CoreAPI, ouID string,
) (shownKeys, error) {
	can := func(perm string) bool {
		return perms != nil && perms.Can(ctx, strings.TrimPrefix(perm, gwperm.Namespace+":"))
	}
	names := func(keys []gwmodels.StoredAPIKey, err error) (map[string]bool, error) {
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
	if can(gwperm.LLMProviderGatewayAPIKeyManage) {
		if shown.provider, err = ofKinds(gwmodels.KindLLMProvider); err != nil {
			return shownKeys{}, err
		}
	}
	switch {
	case can(gwperm.LLMProxyAPIKeyManage):
		if shown.proxy, err = ofKinds(gwmodels.KindLLMProxy); err != nil {
			return shownKeys{}, err
		}
	case can(gwperm.AgentRead):
		// An agent's model configuration lists the keys of its proxy in the default environment.
		env, err := LookupEnvironment(ctx, core, ouID, gwmodels.DefaultEnvironmentName)
		switch {
		case errors.Is(err, gwerr.ErrEnvironmentNotFound): // no default environment, no such list
		case err != nil:
			return shownKeys{}, fmt.Errorf("failed to get the default environment: %w", err)
		default:
			if shown.proxy, err = names(repo.ListPermanentByAgentProxies(ctx, ouID, env.ID)); err != nil {
				return shownKeys{}, err
			}
		}
	}
	agent := map[string]bool{}
	if can(gwperm.AgentAPIKeyManage) {
		if agent, err = ofKinds(gwmodels.AgentArtifactKinds...); err != nil {
			return shownKeys{}, err
		}
	}
	for _, list := range []map[string]bool{shown.provider, shown.proxy, agent} {
		for name := range list {
			shown.named[name] = true
		}
	}
	if len(shown.named) > 0 && !can(gwperm.LLMProviderGatewayAPIKeyManage) {
		provider, err := ofKinds(gwmodels.KindLLMProvider)
		if err != nil {
			return shownKeys{}, err
		}
		for name := range provider {
			delete(shown.named, name)
		}
	}
	return shown, nil
}

// ofRequest is the name to show for the key of a counted request. A request with a project
// came through an LLM proxy, so its key is a proxy's; one without called a provider.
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

// hides reports whether a key's name is read as "Other keys": one the caller is not shown, and
// the reserved name itself, so a stored key that bears it cannot pass for the aggregate.
func (k shownKeys) hides(name string) bool { return name == otherKeys || k.ofName(name) != name }

// hideKeys returns c with the API key names the caller is not shown replaced, once in the
// filters and once in the exemptions. c itself is not changed.
func hideKeys(c gwmodels.BudgetConfig, shown shownKeys) gwmodels.BudgetConfig {
	other := otherKeys
	hidden := func(typ string, id *string) bool {
		return typ == budgetTypeAPIKey && id != nil && shown.hides(*id)
	}
	filters, listed := make([]gwmodels.BudgetFilter, 0, len(c.Filters)), false
	for _, f := range c.Filters {
		if hidden(f.Type, f.ID) {
			if listed {
				continue
			}
			f.ID, listed = &other, true
		}
		filters = append(filters, f)
	}
	exemptions, listed := make([]gwmodels.BudgetExemption, 0, len(c.Exemptions)), false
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

// restoreKeys is hideKeys the other way, for a budget sent back from a read: the "Other keys"
// entry in the filters, and in the exemptions, stands for the stored references the caller was
// not shown, so they replace it and an update that leaves the entry alone leaves them alone.
// An entry with nothing stored behind it, or a second one, stays and is refused as a key that
// does not exist. Without the entry, the references are taken out as any other would be.
func restoreKeys(
	filters []apiv1.BudgetFilter, exemptions []apiv1.BudgetExemption, stored gwmodels.BudgetConfig, shown shownKeys,
) ([]apiv1.BudgetFilter, []apiv1.BudgetExemption) {
	hidden := func(typ string, id *string) bool {
		return typ == budgetTypeAPIKey && id != nil && shown.hides(*id)
	}
	aggregate := func(typ string, id *string) bool {
		return typ == budgetTypeAPIKey && id != nil && *id == otherKeys
	}
	var storedFilters []apiv1.BudgetFilter
	for _, f := range stored.Filters {
		if hidden(f.Type, f.ID) {
			storedFilters = append(storedFilters, apiv1.BudgetFilter{Type: f.Type, Id: f.ID})
		}
	}
	var storedExemptions []apiv1.BudgetExemption
	for _, x := range stored.Exemptions {
		if hidden(x.Type, x.ID) {
			storedExemptions = append(storedExemptions, apiv1.BudgetExemption{Type: x.Type, Id: x.ID})
		}
	}
	outFilters, done := make([]apiv1.BudgetFilter, 0, len(filters)+len(storedFilters)), false
	for _, f := range filters {
		if !done && len(storedFilters) > 0 && aggregate(f.Type, f.Id) {
			outFilters, done = append(outFilters, storedFilters...), true
			continue
		}
		outFilters = append(outFilters, f)
	}
	outExemptions, done := make([]apiv1.BudgetExemption, 0, len(exemptions)+len(storedExemptions)), false
	for _, x := range exemptions {
		if !done && len(storedExemptions) > 0 && aggregate(x.Type, x.Id) {
			outExemptions, done = append(outExemptions, storedExemptions...), true
			continue
		}
		outExemptions = append(outExemptions, x)
	}
	return outFilters, outExemptions
}

// hasOtherKeys reports whether a budget sent for an update has the "Other keys" entry.
func hasOtherKeys(filters []apiv1.BudgetFilter, exemptions []apiv1.BudgetExemption) bool {
	for _, f := range filters {
		if f.Type == budgetTypeAPIKey && f.Id != nil && *f.Id == otherKeys {
			return true
		}
	}
	for _, x := range exemptions {
		if x.Type == budgetTypeAPIKey && x.Id != nil && *x.Id == otherKeys {
			return true
		}
	}
	return false
}
