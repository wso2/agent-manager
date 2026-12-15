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

package thundersvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// The desired state the platform sync adds to an installed platform Thunder.
// Every value is copied from the bootstrap of the wso2-amp-thunder-extension
// chart (templates/amp-thunder-bootstrap.yaml and its values.yaml defaults),
// which only a fresh install runs. Keep the two in step.
const (
	// syncDefaultOUID is Thunder's built-in default organization unit, the
	// ouId every bootstrap application document sets.
	syncDefaultOUID = "01900000-0000-7000-8000-000000000001"
	// PlatformSyncOUID is the organization unit the sync changes are made in:
	// the one the Agent Manager bootstrap created (syncDefaultOUID).
	PlatformSyncOUID = syncDefaultOUID
	// syncAnchorResourceHandle is the top-level resource every AMP resource
	// sits under (60-amp-resource-server.yaml).
	syncAnchorResourceHandle = "amp"

	syncAdminRoleID   = "amp-role-admin" // 61-amp-role-admin.yaml
	syncAdminRoleName = "Agent Manager Admin"

	// 74-amp-shadow-scan-client.yaml
	syncScanClientAppID       = "amp-shadow-scan-client"
	DefaultShadowScanClientID = "amp-shadow-scan-client"
	syncScanClientName        = "AMP Shadow Scan Client"
	syncScanClientDescription = "Client the source code scan token of Shadow Agent Discovery is issued to"
	syncScanClientTokenTTL    = 3600
	syncScanClientScope       = "amp:shadow-agent:publish"

	// 75-amp-role-shadow-scan-client.yaml
	syncScanRoleID          = "amp-role-shadow-scan-client"
	syncScanRoleName        = ShadowScanRoleName
	syncScanRoleDescription = "Publishes source code scan results of Shadow Agent Discovery"
)

type syncAction struct{ Name, Handle, Description string }

type syncResource struct {
	Name, Handle, Description string
	Actions                   []syncAction
}

// syncResources are the resources under "amp" on amp-resource-server.
var syncResources = []syncResource{
	{
		Name: "Shadow Agent Discovery", Handle: "shadow-agent",
		Description: "Provider connections, scans and findings of agents that bypass Agent Manager",
		Actions: []syncAction{
			{"Read", "read", "View provider connections (without secrets), scans and shadow agent findings"},
			{"Manage", "manage", "Connect providers, run scans, review and onboard findings, and confirm credential retirement"},
			{"Publish", "publish", "Publish source code scan results (carried by the scan command's short-lived token)"},
		},
	},
	{
		Name: "Agent Registry", Handle: "agent-registry",
		Description: "The org-level registry of every agent, with each agent's governance across projects",
		Actions: []syncAction{
			{"Read", "read", "View the agent registry: one org-wide view of every agent and its governance"},
		},
	},
	{
		// As the bootstrap declares it (amp-thunder-bootstrap.yaml): separate
		// from observability:log-read, so reading the audit trail is granted
		// on its own.
		Name: "Audit", Handle: "audit",
		Description: "Organization audit trail",
		Actions: []syncAction{
			{"Read", "read", "Read the organization audit trail"},
		},
	},
	{
		Name: "Events", Handle: "events",
		Description: "Event destinations, organization event subscriptions and the delivery log",
		Actions: []syncAction{
			{"Read", "read", "View event destinations, organization subscriptions and the delivery log"},
			{"Manage", "manage", "Add, change, test and delete event destinations and organization subscriptions"},
		},
	},
}

// syncScopes are the permissions of syncResources. wantedScopes picks the
// ones a run adds to the Admin role and to the OAuth scopes of every
// application in syncApps.
var syncScopes = []string{
	"amp:shadow-agent:read",
	"amp:shadow-agent:manage",
	"amp:shadow-agent:publish",
	"amp:agent-registry:read",
	"amp:events:read",
	"amp:events:manage",
	"amp:audit:read",
}

// shadowAgentsResourceHandles are the syncResources of Shadow Agent Discovery
// and the Agent Registry. The sync adds them, their scopes and the scan client
// only when PlatformSyncOptions.ShadowAgentsEnabled is set.
var shadowAgentsResourceHandles = []string{"shadow-agent", "agent-registry"}

// IsShadowAgentsScope reports whether a permission belongs to Shadow Agent
// Discovery or the Agent Registry (a resource in shadowAgentsResourceHandles).
// It takes the scope ("amp:<resource>:<action>") and also the
// "<resource>:<action>" name Thunder gives an action without a permission
// string.
func IsShadowAgentsScope(scope string) bool {
	for _, h := range shadowAgentsResourceHandles {
		if strings.HasPrefix(scope, syncAnchorResourceHandle+":"+h+":") || strings.HasPrefix(scope, h+":") {
			return true
		}
	}
	return false
}

// wantedResources are the syncResources this run adds: all of them, or all
// but those of Shadow Agent Discovery and the Agent Registry while they are off.
func wantedResources(opts PlatformSyncOptions) []syncResource {
	if opts.ShadowAgentsEnabled {
		return syncResources
	}
	var out []syncResource
	for _, r := range syncResources {
		if !slices.Contains(shadowAgentsResourceHandles, r.Handle) {
			out = append(out, r)
		}
	}
	return out
}

// wantedScopes are the syncScopes this run adds, filtered like wantedResources.
func wantedScopes(opts PlatformSyncOptions) []string {
	if opts.ShadowAgentsEnabled {
		return syncScopes
	}
	var out []string
	for _, sc := range syncScopes {
		if !IsShadowAgentsScope(sc) {
			out = append(out, sc)
		}
	}
	return out
}

// syncApp is a bootstrap application that requests the AMP scopes. It is
// found by its bootstrap id (the bootstrap import keeps document ids), or by
// its default client ID.
type syncApp struct{ ID, ClientID string }

// syncApps are the applications the bootstrap registers with ampScopes
// (am-mcp-client with ampScopes less the observability scopes, which still
// include syncScopes).
var syncApps = []syncApp{
	{"amp-api-client", "amp-api-client"},
	{"amp-console-client", "amp-console-client"},
	{"workload-publisher-client", "openchoreo-workload-publisher-client"},
	{"observer-resource-reader-client", "openchoreo-observer-resource-reader-client"},
	{"amp-publisher-client", "amp-publisher-client"},
	{"amp-system-client", "amp-system-client"},
	{"amctl-client", "amctl"},
	{"am-mcp-client", "am-mcp"},
}

// PlatformSyncOptions are the deployment settings of the platform sync.
type PlatformSyncOptions struct {
	// ShadowAgentsEnabled is SHADOW_AGENTS_ENABLED. False skips the Shadow
	// Agent Discovery and Agent Registry resources, their scopes on the Admin
	// role and the applications, and the scan client and its role. Nothing
	// that already exists is removed.
	ShadowAgentsEnabled bool
	// ScanClientID is the scan client's OAuth client ID
	// (AMP_SHADOW_RUNNER_CLIENT_ID). Empty uses DefaultShadowScanClientID.
	ScanClientID string
	// ScanClientSecret is the scan client's secret. Empty skips creating the
	// scan client and its role.
	ScanClientSecret string
	// TokenWait is how long to wait for Thunder to issue the system token
	// before giving up. Zero uses defaultSyncTokenWait.
	TokenWait time.Duration
}

// ErrThunderSyncNotRetryable marks a failure that running the sync again
// cannot fix: Thunder refused the request (400, 401 or 403), for example a
// wrong system client secret.
var ErrThunderSyncNotRetryable = errors.New("not retryable")

// errNonStandardThunder is a Thunder without the Agent Manager resource server
// or its amp resource: not one the Agent Manager bootstrap set up.
var errNonStandardThunder = errors.New("non-standard Thunder")

// thunderStatusPattern reads the HTTP status from the errors of the token
// request ("thunder token endpoint returned 401: ...") and of the admin API
// ("HTTP 403: ...").
var thunderStatusPattern = regexp.MustCompile(`(?:thunder token endpoint returned|HTTP) (\d{3}):`)

// notRetryable reports whether err is a refusal from Thunder that a retry
// cannot change.
func notRetryable(err error) bool {
	m := thunderStatusPattern.FindStringSubmatch(err.Error())
	if m == nil {
		return false
	}
	status, _ := strconv.Atoi(m[1])
	return status == http.StatusBadRequest || status == http.StatusUnauthorized || status == http.StatusForbidden
}

// PlatformSyncer adds to an installed platform Thunder what a fresh install's
// bootstrap sets up for this release and an upgraded install lacks.
type PlatformSyncer struct {
	c *thunderClient
}

// NewPlatformSyncer signs in to the platform Thunder admin API as the system
// client, the way the service's own platform Thunder client does.
func NewPlatformSyncer(baseURL, clientID, clientSecret, resolveToHost, systemResource string) *PlatformSyncer {
	c := newThunderClientWithDialOverride(baseURL, clientID, clientSecret, resolveToHost, systemResource, false)
	return &PlatformSyncer{c: c.(*thunderClient)}
}

// Sync adds only what is missing: it never changes or removes anything that
// exists, so a second run makes no write call. It returns one line for each
// thing it added.
//
// A Thunder that the Agent Manager bootstrap did not set up (no resource
// server urn:wso2:amp, or no amp resource on it) is left unchanged: Sync logs
// a warning and returns no error, so the install or upgrade goes on. An error
// that a retry cannot fix wraps ErrThunderSyncNotRetryable.
func (s *PlatformSyncer) Sync(ctx context.Context, opts PlatformSyncOptions) ([]string, error) {
	added, err := s.sync(ctx, opts)
	if errors.Is(err, errNonStandardThunder) {
		slog.Warn("Thunder sync: this Thunder was not set up by the Agent Manager bootstrap, "+
			"so the sync changes nothing. Add the new scopes, permissions and scan client by hand",
			"reason", err)
		return added, nil
	}
	if err != nil && notRetryable(err) {
		return added, fmt.Errorf("%w: %w", ErrThunderSyncNotRetryable, err)
	}
	return added, err
}

func (s *PlatformSyncer) sync(ctx context.Context, opts PlatformSyncOptions) ([]string, error) {
	token, err := s.waitForToken(ctx, opts.TokenWait)
	if err != nil {
		return nil, fmt.Errorf("get a Thunder admin token: %w", err)
	}
	var added []string

	rsID, err := s.c.findResourceServerID(ctx, token, rbac.ResourceServerIdentifier)
	if err != nil {
		return nil, err
	}
	if rsID == "" {
		return nil, fmt.Errorf("%w: resource server %q not found", errNonStandardThunder, rbac.ResourceServerIdentifier)
	}
	scopes := wantedScopes(opts)
	a, err := s.syncResources(ctx, token, rsID, wantedResources(opts))
	added = append(added, a...)
	if err != nil {
		return added, err
	}

	roles, err := s.listRoles(ctx, token)
	if err != nil {
		return added, err
	}
	a, err = s.syncAdminRole(ctx, token, rsID, roles, scopes)
	added = append(added, a...)
	if err != nil {
		return added, err
	}

	apps, err := s.listApplications(ctx, token)
	if err != nil {
		return added, err
	}
	for _, app := range syncApps {
		a, err = s.syncAppScopes(ctx, token, app, apps, scopes)
		added = append(added, a...)
		if err != nil {
			return added, err
		}
	}

	if !opts.ShadowAgentsEnabled {
		return added, nil
	}
	a, err = s.syncScanClient(ctx, token, rsID, apps, roles, opts)
	added = append(added, a...)
	return added, err
}

// defaultSyncTokenWait and syncTokenRetryInterval bound the wait for Thunder
// to answer: on a fresh install the sync can start before Thunder is ready.
var (
	defaultSyncTokenWait   = 30 * time.Second
	syncTokenRetryInterval = 5 * time.Second
)

// waitForToken retries until Thunder issues the system token or wait has
// passed. A refusal (400, 401, 403) is returned at once: waiting cannot fix
// a wrong client or secret.
func (s *PlatformSyncer) waitForToken(ctx context.Context, wait time.Duration) (string, error) {
	if wait <= 0 {
		wait = defaultSyncTokenWait
	}
	giveUp := time.Now().Add(wait)
	var err error
	for attempt := 1; ; attempt++ {
		var token string
		if token, err = s.c.getSystemToken(ctx); err == nil {
			return token, nil
		}
		if notRetryable(err) || !time.Now().Add(syncTokenRetryInterval).Before(giveUp) {
			return "", err
		}
		slog.Info("Thunder sync: waiting for Thunder", "attempt", attempt, "error", err)
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("%w (last error: %w)", ctx.Err(), err)
		case <-time.After(syncTokenRetryInterval):
		}
	}
}

func (s *PlatformSyncer) syncResources(ctx context.Context, token, rsID string, resources []syncResource) ([]string, error) {
	top, err := s.c.listResources(ctx, token, rsID, "")
	if err != nil {
		return nil, fmt.Errorf("list resources of %q: %w", rbac.ResourceServerIdentifier, err)
	}
	anchorID := ""
	for _, r := range top {
		if r.Handle == syncAnchorResourceHandle {
			anchorID = r.ID
		}
	}
	if anchorID == "" {
		return nil, fmt.Errorf("%w: resource %q not found on resource server %q",
			errNonStandardThunder, syncAnchorResourceHandle, rbac.ResourceServerIdentifier)
	}
	children, err := s.c.listResources(ctx, token, rsID, anchorID)
	if err != nil {
		return nil, fmt.Errorf("list resources under %q: %w", syncAnchorResourceHandle, err)
	}

	var added []string
	for _, want := range resources {
		resID := ""
		for _, r := range children {
			if r.Handle == want.Handle {
				resID = r.ID
			}
		}
		if resID == "" {
			body, err := s.c.doRequest(ctx, http.MethodPost, s.c.baseURL+"/resource-servers/"+rsID+"/resources", token,
				map[string]any{"name": want.Name, "handle": want.Handle, "description": want.Description, "parent": anchorID})
			if err != nil {
				return added, fmt.Errorf("create resource %q: %w", want.Handle, err)
			}
			var created ThunderResource
			if err := json.Unmarshal(body, &created); err != nil || created.ID == "" {
				return added, fmt.Errorf("create resource %q: response has no id", want.Handle)
			}
			resID = created.ID
			added = append(added, "resource "+syncAnchorResourceHandle+":"+want.Handle)
		}
		existing, err := s.c.listProxyActions(ctx, token, rsID, resID)
		if err != nil {
			return added, fmt.Errorf("list actions of resource %q: %w", want.Handle, err)
		}
		for _, act := range want.Actions {
			if _, ok := existing[act.Handle]; ok {
				continue
			}
			if _, err := s.c.doRequest(ctx, http.MethodPost, s.c.baseURL+"/resource-servers/"+rsID+"/resources/"+resID+"/actions", token,
				map[string]string{"name": act.Name, "handle": act.Handle, "description": act.Description}); err != nil {
				return added, fmt.Errorf("create action %q of resource %q: %w", act.Handle, want.Handle, err)
			}
			added = append(added, "action "+syncAnchorResourceHandle+":"+want.Handle+":"+act.Handle)
		}
	}
	return added, nil
}

// syncAdminRole adds scopes to the Admin role's permissions on the AMP
// resource server. Thunder's PUT /roles/{id} replaces name, description, ouId
// and permissions and leaves assignments alone, so the role's own values and
// every other permission are sent back unchanged.
func (s *PlatformSyncer) syncAdminRole(ctx context.Context, token, rsID string, roles []ThunderRole, scopes []string) ([]string, error) {
	id := findRoleID(roles, syncAdminRoleID, syncAdminRoleName)
	if id == "" {
		slog.Warn("Thunder sync: role not found, so its permissions were not added", "role", syncAdminRoleID)
		return nil, nil
	}
	role, err := s.c.GetRole(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get role %q: %w", syncAdminRoleID, err)
	}
	perms := role.Permissions
	idx := slices.IndexFunc(perms, func(p RolePermissionRequest) bool { return p.ResourceServerID == rsID })
	if idx < 0 {
		perms = append(perms, RolePermissionRequest{ResourceServerID: rsID})
		idx = len(perms) - 1
	}
	missing := missingStrings(perms[idx].Permissions, scopes)
	if len(missing) == 0 {
		return nil, nil
	}
	perms[idx].Permissions = append(perms[idx].Permissions, missing...)
	if err := s.c.putRolePermissions(ctx, role, perms); err != nil {
		return nil, fmt.Errorf("add permissions to role %q: %w", syncAdminRoleID, err)
	}
	return []string{fmt.Sprintf("permissions %v to role %s", missing, syncAdminRoleID)}, nil
}

// syncAppScopes adds the missing scopes to an application's OAuth scopes.
// Thunder's PUT /applications/{id} replaces the application with the request
// body, so the body is the application as GET returns it, with only the scope
// list changed. GET never returns the client secret, and a PUT without one
// keeps the stored secret.
func (s *PlatformSyncer) syncAppScopes(ctx context.Context, token string, want syncApp, apps []thunderNamedResource, wantScopes []string) ([]string, error) {
	id := findAppID(apps, want.ID, want.ClientID)
	if id == "" {
		slog.Warn("Thunder sync: application not found, so its scopes were not added", "application", want.ID)
		return nil, nil
	}
	url := s.c.baseURL + "/applications/" + id
	body, err := s.c.doRequest(ctx, http.MethodGet, url, token, nil)
	if err != nil {
		return nil, fmt.Errorf("get application %q: %w", want.ID, err)
	}
	var app map[string]any
	if err := json.Unmarshal(body, &app); err != nil {
		return nil, fmt.Errorf("decode application %q: %w", want.ID, err)
	}
	oauth := oauthConfigOf(app)
	if oauth == nil {
		slog.Warn("Thunder sync: application has no OAuth configuration, so its scopes were not added", "application", want.ID)
		return nil, nil
	}
	var scopes []string
	if raw, ok := oauth["scopes"].([]any); ok {
		for _, v := range raw {
			if sc, ok := v.(string); ok {
				scopes = append(scopes, sc)
			}
		}
	}
	missing := missingStrings(scopes, wantScopes)
	if len(missing) == 0 {
		return nil, nil
	}
	newScopes := make([]any, 0, len(scopes)+len(missing))
	if raw, ok := oauth["scopes"].([]any); ok {
		newScopes = append(newScopes, raw...)
	}
	for _, m := range missing {
		newScopes = append(newScopes, m)
	}
	oauth["scopes"] = newScopes
	delete(app, "id") // Thunder takes the id from the URL
	if _, err := s.c.doRequest(ctx, http.MethodPut, url, token, app); err != nil {
		return nil, fmt.Errorf("add scopes to application %q: %w", want.ID, err)
	}
	return []string{fmt.Sprintf("scopes %v to application %s", missing, want.ID)}, nil
}

// syncScanClient creates the scan client and its role when they are missing.
// It never changes an existing scan client or role.
func (s *PlatformSyncer) syncScanClient(ctx context.Context, token, rsID string, apps []thunderNamedResource, roles []ThunderRole, opts PlatformSyncOptions) ([]string, error) {
	clientID := opts.ScanClientID
	if clientID == "" {
		clientID = DefaultShadowScanClientID
	}
	var added []string
	appID := findAppID(apps, syncScanClientAppID, clientID)
	if appID == "" && opts.ScanClientSecret == "" {
		// Creating the client needs its secret; its role needs only the client.
		slog.Warn("Thunder sync: the scan client and its role were not created, because the key " +
			"AMP_SHADOW_SCAN_CLIENT_SECRET is not in the amp-platform-oauth Secret. Add it with a random value " +
			"in both the Thunder and the Agent Manager namespaces, then run helm upgrade of the " +
			"wso2-agent-manager chart again to create them")
		return nil, nil
	}
	if appID == "" {
		body, err := s.c.doRequest(ctx, http.MethodPost, s.c.baseURL+"/applications", token, scanClientBody(clientID, opts.ScanClientSecret))
		if err != nil {
			return nil, fmt.Errorf("create application %q: %w", syncScanClientAppID, err)
		}
		var created struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(body, &created); err != nil || created.ID == "" {
			return nil, fmt.Errorf("create application %q: response has no id", syncScanClientAppID)
		}
		appID = created.ID
		added = append(added, "application "+syncScanClientAppID+" (client ID "+clientID+")")
	}

	if findRoleID(roles, syncScanRoleID, syncScanRoleName) != "" {
		return added, nil
	}
	if _, err := s.c.doRequest(ctx, http.MethodPost, s.c.baseURL+"/roles", token, map[string]any{
		"name":        syncScanRoleName,
		"description": syncScanRoleDescription,
		"ouId":        syncDefaultOUID,
		"permissions": []RolePermissionRequest{{ResourceServerID: rsID, Permissions: []string{syncScanClientScope}}},
		"assignments": []AssignmentEntry{{ID: appID, Type: "app"}},
	}); err != nil {
		return added, fmt.Errorf("create role %q: %w", syncScanRoleID, err)
	}
	return append(added, "role "+syncScanRoleID+" assigned to application "+syncScanClientAppID), nil
}

// scanClientBody is 74-amp-shadow-scan-client.yaml with the chart defaults.
func scanClientBody(clientID, secret string) map[string]any {
	return map[string]any{
		"name":        syncScanClientName,
		"description": syncScanClientDescription,
		"ouId":        syncDefaultOUID,
		"type":        "m2m",
		"inboundAuthConfig": []map[string]any{{
			"type": "oauth2",
			"config": map[string]any{
				"clientId":                clientID,
				"clientSecret":            secret,
				"grantTypes":              []string{"client_credentials"},
				"tokenEndpointAuthMethod": "client_secret_basic",
				"pkceRequired":            false,
				"publicClient":            false,
				"scopes":                  []string{syncScanClientScope},
				"token": map[string]any{
					"accessToken": map[string]any{
						"clientConfig": map[string]any{
							"validityPeriod": syncScanClientTokenTTL,
							"attributes":     []string{"ouId", "ouHandle"},
						},
					},
				},
			},
		}},
	}
}

// oauthConfigOf returns the config object of the application's oauth2
// inbound auth entry, or nil.
func oauthConfigOf(app map[string]any) map[string]any {
	entries, _ := app["inboundAuthConfig"].([]any)
	for _, e := range entries {
		entry, ok := e.(map[string]any)
		if !ok || entry["type"] != "oauth2" {
			continue
		}
		if cfg, ok := entry["config"].(map[string]any); ok {
			return cfg
		}
	}
	return nil
}

func missingStrings(have, want []string) []string {
	var missing []string
	for _, w := range want {
		if !slices.Contains(have, w) {
			missing = append(missing, w)
		}
	}
	return missing
}

func findAppID(apps []thunderNamedResource, id, clientID string) string {
	for _, a := range apps {
		if a.ID == id {
			return a.ID
		}
	}
	for _, a := range apps {
		if clientID != "" && a.ClientID == clientID {
			return a.ID
		}
	}
	return ""
}

func findRoleID(roles []ThunderRole, id, name string) string {
	for _, r := range roles {
		if r.ID == id {
			return r.ID
		}
	}
	for _, r := range roles {
		if r.Name == name {
			return r.ID
		}
	}
	return ""
}

// listApplications returns every application. Thunder may ignore offset and
// limit and return the whole list on each call (see findResourceByName), so a
// page that starts where the first one did ends the listing.
func (s *PlatformSyncer) listApplications(ctx context.Context, token string) ([]thunderNamedResource, error) {
	const pageSize, maxPages = 100, 100
	var all []thunderNamedResource
	for page := 0; page < maxPages; page++ {
		items, err := s.c.listResourcePage(ctx, token, "applications", page*pageSize, pageSize)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 || (page > 0 && items[0].ID == all[0].ID) {
			return all, nil
		}
		all = append(all, items...)
		if len(items) < pageSize {
			return all, nil
		}
	}
	return nil, fmt.Errorf("thunder list applications exceeded %d pages", maxPages)
}

// listRoles returns every role in the instance.
func (s *PlatformSyncer) listRoles(ctx context.Context, token string) ([]ThunderRole, error) {
	const pageSize = 100
	var all []ThunderRole
	for {
		body, err := s.c.doRequest(ctx, http.MethodGet, fmt.Sprintf("%s/roles?offset=%d&limit=%d", s.c.baseURL, len(all), pageSize), token, nil)
		if err != nil {
			return nil, fmt.Errorf("thunder list roles: %w", err)
		}
		var page thunderRoleList
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, fmt.Errorf("thunder list roles decode: %w", err)
		}
		all = append(all, page.Roles...)
		if len(page.Roles) == 0 || len(all) >= page.TotalResults {
			return all, nil
		}
	}
}
