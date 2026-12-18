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

package gwtest

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"gorm.io/gorm"
)

// Core is a modkit.CoreAPI for unit tests. Each lookup calls its func, which
// panics when unset; EnsureOrg succeeds unless EnsureOrgFunc is set. The LLM
// provider and MCP server reads answer from the providers AddLLMProvider and
// the servers AddMCPServer gave it. The other methods panic.
type Core struct {
	GetAgentFunc         func(ctx context.Context, orgID, projectName, agentName string) (*modkit.Agent, error)
	GetAgentByIDFunc     func(ctx context.Context, orgID, agentID string) (modkit.Agent, error)
	ListAgentsFunc       func(ctx context.Context, orgID, projectID string) ([]modkit.Agent, error)
	GetProjectFunc       func(ctx context.Context, orgID, projectName string) (*modkit.Project, error)
	GetEnvironmentFunc   func(ctx context.Context, orgID, envName string) (*modkit.Environment, error)
	ListEnvironmentsFunc func(ctx context.Context, orgID string) ([]*modkit.Environment, error)
	EnsureOrgFunc        func(ctx context.Context, orgID string) (modkit.Org, error)
	GetOrgFunc           func(ctx context.Context, orgID string) (modkit.Org, error)
	// DefaultOrg answers DefaultOrgID.
	DefaultOrg string
	// TrustedIssuers answers ListTrustedIssuers for every organization.
	TrustedIssuers []modkit.TrustedIssuer
	// ManagedResources answers Managed; UnimplementedManaged when nil.
	ManagedResources modkit.ManagedResources
	// GetLLMProviderTemplateFunc answers GetLLMProviderTemplate; without it every template is not found.
	GetLLMProviderTemplateFunc func(ctx context.Context, orgID, handle string) (modkit.LLMProviderTemplate, error)

	mu                 sync.Mutex
	providers          map[string][]modkit.LLMProvider   // by organization
	servers            map[string][]modkit.MCPServer     // by organization
	models             map[string][]modkit.Model         // by organization
	endpoints          map[string][]modkit.ModelEndpoint // by organization
	credentials        map[modkit.CredentialRef]string
	credentialVersions map[modkit.CredentialRef]int
}

// AddMCPServer gives the core the organization's MCP server s, replacing one
// with its id, and credential as the value of its credential when not empty.
func (c *Core) AddMCPServer(orgID string, s modkit.MCPServer, credential string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.servers == nil {
		c.servers = map[string][]modkit.MCPServer{}
	}
	if c.credentials == nil {
		c.credentials = map[modkit.CredentialRef]string{}
		c.credentialVersions = map[modkit.CredentialRef]int{}
	}
	if credential != "" {
		s.Upstream.Credential = modkit.CredentialRef{OrgID: orgID, Kind: modkit.ResourceMCPServer, ID: s.ID}
		c.credentials[s.Upstream.Credential] = credential
		c.credentialVersions[s.Upstream.Credential]++
	}
	list := c.servers[orgID]
	for i := range list {
		if list[i].ID == s.ID {
			list[i] = s
			return
		}
	}
	c.servers[orgID] = append(list, s)
}

func (c *Core) findMCPServer(orgID string, match func(modkit.MCPServer) bool) (modkit.MCPServer, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.servers[orgID] {
		if match(s) {
			return s, nil
		}
	}
	return modkit.MCPServer{}, modkit.ErrNotFound
}

// AddLLMProvider gives the core the organization's provider p, replacing one
// with its id, and credential as the value of its main endpoint's credential
// when not empty.
func (c *Core) AddLLMProvider(orgID string, p modkit.LLMProvider, credential string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.providers == nil {
		c.providers = map[string][]modkit.LLMProvider{}
	}
	if c.credentials == nil {
		c.credentials = map[modkit.CredentialRef]string{}
		c.credentialVersions = map[modkit.CredentialRef]int{}
	}
	if credential != "" && p.Main != nil {
		p.Main.Credential = modkit.CredentialRef{OrgID: orgID, Kind: modkit.ResourceLLMProvider, ID: p.ID, Endpoint: "main"}
		c.credentials[p.Main.Credential] = credential
		c.credentialVersions[p.Main.Credential]++
	}
	list := c.providers[orgID]
	for i := range list {
		if list[i].ID == p.ID {
			list[i] = p
			return
		}
	}
	c.providers[orgID] = append(list, p)
}

func (c *Core) findLLMProvider(orgID string, match func(modkit.LLMProvider) bool) (modkit.LLMProvider, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range c.providers[orgID] {
		if match(p) {
			return p, nil
		}
	}
	return modkit.LLMProvider{}, modkit.ErrNotFound
}

// AddModel gives the core the organization's Model m, replacing one with its id.
func (c *Core) AddModel(orgID string, m modkit.Model) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.models == nil {
		c.models = map[string][]modkit.Model{}
	}
	c.models[orgID] = upsert(c.models[orgID], m, func(x modkit.Model) bool { return x.ID == m.ID })
}

// RemoveModel takes the organization's Model with the id away.
func (c *Core) RemoveModel(orgID, id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.models[orgID] = slices.DeleteFunc(c.models[orgID], func(x modkit.Model) bool { return x.ID == id })
}

// AddModelEndpoint gives the core the organization's model endpoint e, replacing one with its id. The built-in
// endpoint is always there.
func (c *Core) AddModelEndpoint(orgID string, e modkit.ModelEndpoint) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.endpoints == nil {
		c.endpoints = map[string][]modkit.ModelEndpoint{}
	}
	c.endpoints[orgID] = upsert(c.endpoints[orgID], e, func(x modkit.ModelEndpoint) bool { return x.ID == e.ID })
}

func upsert[T any](list []T, v T, same func(T) bool) []T {
	for i := range list {
		if same(list[i]) {
			list[i] = v
			return list
		}
	}
	return append(list, v)
}

// BuiltInModelEndpoint is the endpoint every organization has: openai, at /openai/v1.
var BuiltInModelEndpoint = modkit.ModelEndpoint{
	Handle: "openai", DisplayName: "OpenAI", Version: "v1.0", Context: "/openai/v1", InboundFormat: "openai", BuiltIn: true,
}

func find[T any](c *Core, list func() []T, match func(T) bool) (T, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, v := range list() {
		if match(v) {
			return v, nil
		}
	}
	var zero T
	return zero, modkit.ErrNotFound
}

// GetModel answers from the Models AddModel gave the core.
func (c *Core) GetModel(_ context.Context, orgID, handle string) (modkit.Model, error) {
	return find(c, func() []modkit.Model { return c.models[orgID] }, func(m modkit.Model) bool { return m.Handle == handle })
}

// GetModelByID answers from the Models AddModel gave the core.
func (c *Core) GetModelByID(_ context.Context, orgID, id string) (modkit.Model, error) {
	return find(c, func() []modkit.Model { return c.models[orgID] }, func(m modkit.Model) bool { return m.ID == id })
}

// ListModels lists the Models AddModel gave the core.
func (c *Core) ListModels(_ context.Context, orgID string) ([]modkit.Model, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.models[orgID]), nil
}

// ListModelsTargeting lists the Models AddModel gave the core with a target on the provider.
func (c *Core) ListModelsTargeting(_ context.Context, orgID, providerID string) ([]modkit.Model, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := []modkit.Model{}
	for _, m := range c.models[orgID] {
		if slices.ContainsFunc(m.Targets, func(t modkit.ModelTarget) bool { return t.ProviderID == providerID }) {
			out = append(out, m)
		}
	}
	return out, nil
}

func (c *Core) allEndpoints(orgID string) []modkit.ModelEndpoint {
	return append([]modkit.ModelEndpoint{BuiltInModelEndpoint}, c.endpoints[orgID]...)
}

// GetModelEndpoint answers from the built-in endpoint and those AddModelEndpoint gave the core.
func (c *Core) GetModelEndpoint(_ context.Context, orgID, handle string) (modkit.ModelEndpoint, error) {
	return find(c, func() []modkit.ModelEndpoint { return c.allEndpoints(orgID) },
		func(e modkit.ModelEndpoint) bool { return e.Handle == handle })
}

// GetModelEndpointByID answers from the endpoints AddModelEndpoint gave the core.
func (c *Core) GetModelEndpointByID(_ context.Context, orgID, id string) (modkit.ModelEndpoint, error) {
	return find(c, func() []modkit.ModelEndpoint { return c.endpoints[orgID] },
		func(e modkit.ModelEndpoint) bool { return e.ID == id })
}

// ListModelEndpoints lists the built-in endpoint and those AddModelEndpoint gave the core.
func (c *Core) ListModelEndpoints(_ context.Context, orgID string) ([]modkit.ModelEndpoint, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.allEndpoints(orgID), nil
}

var _ modkit.CoreAPI = (*Core)(nil)

// ListTrustedIssuers returns TrustedIssuers.
func (c *Core) ListTrustedIssuers(context.Context, string) ([]modkit.TrustedIssuer, error) {
	return c.TrustedIssuers, nil
}

// DefaultOrgID returns DefaultOrg.
func (c *Core) DefaultOrgID(context.Context) string { return c.DefaultOrg }

// Managed returns ManagedResources, or UnimplementedManaged when it is not set.
func (c *Core) Managed() modkit.ManagedResources {
	if c.ManagedResources == nil {
		return modkit.UnimplementedManaged{}
	}
	return c.ManagedResources
}

func value[T any](p *T, err error) (T, error) {
	var zero T
	if err != nil || p == nil {
		return zero, err
	}
	return *p, nil
}

// GetAgentByName returns GetAgentFunc's agent, in projectName unless the func
// names another project.
func (c *Core) GetAgentByName(ctx context.Context, orgID, projectName, name string) (modkit.Agent, error) {
	a, err := value(c.GetAgentFunc(ctx, orgID, projectName, name))
	if err == nil && a.ProjectName == "" {
		a.ProjectName = projectName
	}
	return a, err
}

func (c *Core) GetProjectByName(ctx context.Context, orgID, name string) (modkit.Project, error) {
	return value(c.GetProjectFunc(ctx, orgID, name))
}

func (c *Core) GetEnvironmentByName(ctx context.Context, orgID, name string) (modkit.Environment, error) {
	return value(c.GetEnvironmentFunc(ctx, orgID, name))
}

func (c *Core) ListEnvironments(ctx context.Context, orgID string) ([]modkit.Environment, error) {
	envs, err := c.ListEnvironmentsFunc(ctx, orgID)
	if err != nil {
		return nil, err
	}
	out := make([]modkit.Environment, 0, len(envs))
	for _, e := range envs {
		out = append(out, *e)
	}
	return out, nil
}

func (c *Core) EnsureOrg(ctx context.Context, orgID string) (modkit.Org, error) {
	if c.EnsureOrgFunc == nil {
		return modkit.Org{ID: orgID}, nil
	}
	return c.EnsureOrgFunc(ctx, orgID)
}

func (c *Core) GetOrg(ctx context.Context, orgID string) (modkit.Org, error) {
	if c.GetOrgFunc == nil {
		panic("gwtest.Core: GetOrg")
	}
	return c.GetOrgFunc(ctx, orgID)
}

func (c *Core) ListProjects(context.Context, string) ([]modkit.Project, error) {
	panic("gwtest.Core: ListProjects")
}

func (c *Core) GetProject(context.Context, string, string) (modkit.Project, error) {
	panic("gwtest.Core: GetProject")
}

func (c *Core) ListAgents(ctx context.Context, orgID, projectID string) ([]modkit.Agent, error) {
	if c.ListAgentsFunc == nil {
		panic("gwtest.Core: ListAgents")
	}
	return c.ListAgentsFunc(ctx, orgID, projectID)
}

func (c *Core) GetAgent(ctx context.Context, orgID, agentID string) (modkit.Agent, error) {
	if c.GetAgentByIDFunc == nil {
		panic("gwtest.Core: GetAgent")
	}
	return c.GetAgentByIDFunc(ctx, orgID, agentID)
}

func (c *Core) GetLLMProviderTemplate(ctx context.Context, orgID, handle string) (modkit.LLMProviderTemplate, error) {
	if c.GetLLMProviderTemplateFunc == nil {
		return modkit.LLMProviderTemplate{}, modkit.ErrNotFound
	}
	return c.GetLLMProviderTemplateFunc(ctx, orgID, handle)
}

func (c *Core) ListLLMProviderTemplates(context.Context, string) ([]modkit.LLMProviderTemplate, error) {
	panic("gwtest.Core: ListLLMProviderTemplates")
}

func (c *Core) GetLLMProvider(_ context.Context, orgID, handle string) (modkit.LLMProvider, error) {
	return c.findLLMProvider(orgID, func(p modkit.LLMProvider) bool { return p.Handle == handle })
}

func (c *Core) GetLLMProviderByID(_ context.Context, orgID, id string) (modkit.LLMProvider, error) {
	return c.findLLMProvider(orgID, func(p modkit.LLMProvider) bool { return p.ID == id })
}

func (c *Core) ListLLMProviders(_ context.Context, orgID string) ([]modkit.LLMProvider, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]modkit.LLMProvider{}, c.providers[orgID]...), nil
}

func (c *Core) GetMCPServer(_ context.Context, orgID, handle string) (modkit.MCPServer, error) {
	return c.findMCPServer(orgID, func(s modkit.MCPServer) bool { return s.Handle == handle })
}

func (c *Core) GetMCPServerByID(_ context.Context, orgID, id string) (modkit.MCPServer, error) {
	return c.findMCPServer(orgID, func(s modkit.MCPServer) bool { return s.ID == id })
}

func (c *Core) ListMCPServers(_ context.Context, orgID string) ([]modkit.MCPServer, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]modkit.MCPServer{}, c.servers[orgID]...), nil
}

// CredentialVersion is a tag that changes whenever the credential is set; see modkit.CredentialVersioner.
func (c *Core) CredentialVersion(_ context.Context, ref modkit.CredentialRef) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.credentials[ref]; !ok {
		return "", modkit.ErrNotFound
	}
	return fmt.Sprintf("%s/%s/%s.%d", ref.Kind, ref.ID, ref.Endpoint, c.credentialVersions[ref]), nil
}

// SetCredential replaces, or with "" removes, the credential ref names, as a rotation or a delete in the core would.
func (c *Core) SetCredential(ref modkit.CredentialRef, value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if value == "" {
		delete(c.credentials, ref)
		return
	}
	c.credentials[ref] = value
	c.credentialVersions[ref]++
}

func (c *Core) ReadCredential(_ context.Context, ref modkit.CredentialRef) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.credentials[ref]
	if !ok {
		return "", modkit.ErrNotFound
	}
	return v, nil
}

// The gateway reads no subscription plans from the core: they reach it through subplanv1 from the subscriptions
// module. The test core has none.

func (c *Core) GetSubscriptionPlan(context.Context, string, string) (modkit.SubscriptionPlan, error) {
	return modkit.SubscriptionPlan{}, modkit.ErrNotFound
}

func (c *Core) GetSubscriptionPlanByID(context.Context, string, string) (modkit.SubscriptionPlan, error) {
	return modkit.SubscriptionPlan{}, modkit.ErrNotFound
}

func (c *Core) ListSubscriptionPlans(context.Context, string) ([]modkit.SubscriptionPlan, error) {
	return nil, nil
}

func (c *Core) ApplySubscriptionPlanSourceChange(context.Context, modkit.SubscriptionPlanSourceChange) error {
	panic("gwtest.Core: ApplySubscriptionPlanSourceChange")
}

func (c *Core) DeprecateSubscriptionPlanFromSource(context.Context, string, string, string, time.Time) error {
	panic("gwtest.Core: DeprecateSubscriptionPlanFromSource")
}

func (c *Core) DeleteSubscriptionPlanFromSource(context.Context, string, string, string, time.Time) error {
	panic("gwtest.Core: DeleteSubscriptionPlanFromSource")
}

func (c *Core) LockSubscriptionPlan(context.Context, *gorm.DB, string, string) (modkit.SubscriptionPlan, error) {
	panic("gwtest.Core: LockSubscriptionPlan")
}

func (c *Core) LockSubscriptionPlanByID(context.Context, *gorm.DB, string, string) (modkit.SubscriptionPlan, error) {
	panic("gwtest.Core: LockSubscriptionPlanByID")
}

func (c *Core) LockAgent(context.Context, *gorm.DB, string, string) (modkit.Agent, error) {
	panic("gwtest.Core: LockAgent")
}

// Merge returns next with the lookups it leaves unset taken from cur, when cur
// is a *Core, so a test can replace some of a service's lookups and keep the
// rest.
func Merge(cur modkit.CoreAPI, next *Core) *Core {
	c, ok := cur.(*Core)
	if !ok || c == nil {
		return next
	}
	m := Core{
		GetAgentFunc: next.GetAgentFunc, GetProjectFunc: next.GetProjectFunc, GetEnvironmentFunc: next.GetEnvironmentFunc,
		ListEnvironmentsFunc: next.ListEnvironmentsFunc, EnsureOrgFunc: next.EnsureOrgFunc, GetOrgFunc: next.GetOrgFunc,
		GetLLMProviderTemplateFunc: next.GetLLMProviderTemplateFunc, providers: next.providers, servers: next.servers,
		credentials:      next.credentials,
		GetAgentByIDFunc: next.GetAgentByIDFunc, ListAgentsFunc: next.ListAgentsFunc, TrustedIssuers: next.TrustedIssuers,
	}
	if m.providers == nil && m.servers == nil {
		m.providers, m.servers, m.credentials, m.credentialVersions = c.providers, c.servers, c.credentials, c.credentialVersions
	}
	if m.GetAgentFunc == nil {
		m.GetAgentFunc = c.GetAgentFunc
	}
	if m.GetAgentByIDFunc == nil {
		m.GetAgentByIDFunc = c.GetAgentByIDFunc
	}
	if m.ListAgentsFunc == nil {
		m.ListAgentsFunc = c.ListAgentsFunc
	}
	// A non-nil empty slice is an explicit replacement.
	if m.TrustedIssuers == nil {
		m.TrustedIssuers = c.TrustedIssuers
	}
	if m.GetProjectFunc == nil {
		m.GetProjectFunc = c.GetProjectFunc
	}
	if m.GetLLMProviderTemplateFunc == nil {
		m.GetLLMProviderTemplateFunc = c.GetLLMProviderTemplateFunc
	}
	if m.GetEnvironmentFunc == nil {
		m.GetEnvironmentFunc = c.GetEnvironmentFunc
	}
	if m.ListEnvironmentsFunc == nil {
		m.ListEnvironmentsFunc = c.ListEnvironmentsFunc
	}
	if m.EnsureOrgFunc == nil {
		m.EnsureOrgFunc = c.EnsureOrgFunc
	}
	if m.GetOrgFunc == nil {
		m.GetOrgFunc = c.GetOrgFunc
	}
	return &m
}
