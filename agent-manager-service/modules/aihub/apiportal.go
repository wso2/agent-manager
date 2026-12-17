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

package aihub

// The AI Hub's publishing part: an organization adds the API portals it
// publishes to, and publishes its MCP proxies to them as listings developers
// find in the portal. It reads MCP proxies from the AI Gateway through
// mcp.catalog/v1, and removes the records of a deleted MCP proxy on the AI
// Gateway's mcpcatalogv1.ProxyDeleted event (as Platform API, the portal is not
// called: its listings stay there). A portal
// trusts this control plane by a portal access key made in the portal, kept in
// the module's secret store. aihub.go adds these pieces to the module.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/agentcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/mcpcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalperm"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// Audit actions of routes whose permission gates more than one operation.
const (
	ActionPublish           = "publication:publish"
	ActionSaveDraft         = "publication:save_draft"
	ActionReplaceDefinition = "publication:replace_definition"
	ActionUnpublish         = "publication:unpublish"
	ActionDeprecate         = "publication:deprecate"
	ActionSaveThumbnail     = "publication:save_thumbnail"
	ActionDeleteThumbnail   = "publication:delete_thumbnail"
	ActionSaveLandingPage   = "publication:save_landing_page"
	ActionDeleteLandingPage = "publication:delete_landing_page"
)

// Settings, read with rt.Config: MODULE_AI_HUB_<KEY> (upper case), or the
// module's config block in amp.yaml. Declared in the manifest (publishingSettings
// below), so they reach the configuration reference.
const (
	// SettingAllowPrivateAddresses lets portals resolve to non-public
	// addresses ("true"), for on-premises portals on an internal network.
	SettingAllowPrivateAddresses = "allow_private_addresses"
	// SettingCACertPath is a PEM bundle trusted besides the system roots, for
	// portals with a certificate from a private CA.
	SettingCACertPath = "ca_cert_path"
	// SettingRequestTimeoutSeconds bounds each call to a portal (1-300; 5 by default, as
	// Platform API). A content upload may take twice as long.
	SettingRequestTimeoutSeconds = "request_timeout_seconds"
)

const (
	defaultRequestTimeout = 5 * time.Second
	maxRequestTimeout     = 300 * time.Second
)

func permissions() []modkit.Permission {
	out := make([]modkit.Permission, 0, len(portalperm.Actions))
	for _, a := range portalperm.Actions {
		out = append(out, modkit.Permission{Name: a.Name, DisplayName: a.DisplayName, Description: a.Description})
	}
	return out
}

// publishingManifest is what publishing adds to the module's manifest.
func publishingManifest() (perms []modkit.Permission, audits []modkit.AuditAction) {
	portalDetails := map[string]string{
		"url":                       "url",
		"publicUrl":                 "url",
		"status":                    "enum",
		portalAuditKeyRotatedDetail: "flag",
		portalAuditKeyFingerprint:   "fingerprint",
	}
	// A delete records the portal it removed; no key is set.
	deleteDetails := map[string]string{"url": "url", "publicUrl": "url", "status": "enum"}
	listingDetails := map[string]string{"portal": "name"}
	audits = []modkit.AuditAction{
		{Name: portalperm.Short(portalperm.APIPortalCreate), Class: "credential", Description: "Add an AI Hub", Details: portalDetails},
		{Name: portalperm.Short(portalperm.APIPortalUpdate), Class: "credential", Description: "Update an AI Hub or replace its key", Details: portalDetails},
		{Name: portalperm.Short(portalperm.APIPortalDelete), Class: "credential", Description: "Remove an AI Hub", Details: deleteDetails},
		{Name: ActionPublish, Class: "deployment", Severity: "notice", Description: "Publish an MCP proxy or agent to an AI Hub", Details: listingDetails},
		{Name: ActionSaveDraft, Description: "Save the draft listing of an MCP proxy or agent for an AI Hub", Details: listingDetails},
		{Name: ActionReplaceDefinition, Description: "Replace the tools of an MCP proxy's draft listing or record what its MCP server offered, or replace the Agent Card of an agent's draft listing", Details: listingDetails},
		{Name: ActionUnpublish, Class: "deployment", Severity: "notice", Description: "Take an MCP proxy's or agent's listing off an AI Hub", Details: listingDetails},
		{Name: ActionDeprecate, Class: "deployment", Severity: "notice", Description: "Mark an MCP proxy's or agent's listing on an AI Hub as deprecated", Details: listingDetails},
		{Name: ActionSaveThumbnail, Description: "Set the thumbnail of a draft listing", Details: listingDetails},
		{Name: ActionDeleteThumbnail, Description: "Remove the thumbnail of a draft listing", Details: listingDetails},
		{Name: ActionSaveLandingPage, Description: "Set the landing page of a draft listing", Details: listingDetails},
		{Name: ActionDeleteLandingPage, Description: "Remove the landing page of a draft listing", Details: listingDetails},
	}
	return permissions(), audits
}

// activatePublishing wires publishing on the runtime. It only builds and
// registers; nothing here writes.
func activatePublishing(rt modkit.Runtime, webhooks *webhookSecretService) error {
	settings, err := loadSettings(rt.Config)
	if err != nil {
		return fmt.Errorf("ai-hub settings: %w", err)
	}
	client, err := portalclient.New(portalclient.Config{
		CACertPath:            settings.caCertPath,
		AllowPrivateAddresses: settings.allowPrivate,
		Timeout:               settings.timeout,
	})
	if err != nil {
		return fmt.Errorf("ai-hub client: %w", err)
	}
	portals := NewPortalRepository(rt.DB())
	registry := NewRegistryService(portals, rt.Secrets(), settings.allowPrivate, rt.Logger())
	// A deleted portal's webhook secrets go with it, as in Platform API.
	registry.(*registryService).webhooks = portalWebhookSecrets{webhooks}
	// A draft locks each plan it starts to offer, so a plan isn't deleted under it.
	publications := NewPublicationRepository(rt.DB(), withPlanLock(func(ctx context.Context, tx *gorm.DB, orgID, planID string) error {
		if _, err := rt.Core().LockSubscriptionPlanByID(ctx, tx, orgID, planID); err != nil {
			if errors.Is(err, modkit.ErrNotFound) {
				return fmt.Errorf("%w: a subscription plan the listing offers was deleted; read it again and retry", httpx.ErrConflict)
			}
			return fmt.Errorf("lock subscription plan %s: %w", planID, err)
		}
		return nil
	}))
	publishing := NewPublishingService(portals, publications,
		func() (mcpcatalogv1.Catalog, bool) { return modkit.Lookup(rt, mcpcatalogv1.ID) },
		registry, client, rt.Logger())
	// Listings offer the organization's subscription plans, read from the core.
	publishing.(*publishingService).SetPlans(corePlans{core: rt.Core}.listingPlans)
	// A deleted MCP proxy's drafts and listing records go; the portal is not called, as Platform API. The event
	// waits while this module is off, so a proxy deleted meanwhile is cleaned up when it is on again.
	modkit.On(rt, mcpcatalogv1.ProxyDeleted, func(ctx context.Context, _ modkit.Event, d mcpcatalogv1.ProxyDeletion) error {
		return publishing.RemoveProxyListings(ctx, d.OrgID, d.ProxyID)
	})
	router := NewModuleRouter(rt)
	RegisterRoutes(router, NewController(registry))
	RegisterMCPRoutes(router, NewMCPController(publishing))
	// A2A agents, read from the AI Gateway while it is on (agent.catalog/v1). A deleted agent's drafts and listing
	// records go in the delete's transaction (DeleteHooks); the portal is not called, as Platform API.
	agents := NewAgentPublishingService(portals, NewPublicationRepository(rt.DB()),
		func() (agentcatalogv1.Catalog, bool) { return modkit.Lookup(rt, agentcatalogv1.ID) },
		registry, client, rt.Logger())
	RegisterAgentRoutes(router, NewAgentController(agents))
	return nil
}

// portalWebhookSecrets removes an API portal's webhook secrets: the ones whose
// referenceId is the portal's id, as the console's Portal events card creates
// them. A secret made through /webhook-secrets for anything else is left alone,
// even when its id matches the portal's handle.
type portalWebhookSecrets struct{ secrets *webhookSecretService }

// deletePortalSecrets removes those secrets with their versions, each by its id and
// only while it still carries the portal's id. None is not an error, and neither is
// one deleted meanwhile.
func (w portalWebhookSecrets) deletePortalSecrets(ctx context.Context, orgID, portalID string) error {
	if portalID == "" {
		return nil // list("") is every secret of the org: never treat them as the portal's
	}
	owned, err := w.secrets.list(ctx, orgID, portalID)
	if err != nil {
		return err
	}
	for i := range owned {
		err := w.secrets.deleteOwned(ctx, orgID, owned[i].ID, portalID)
		if err != nil && !errors.Is(err, errWebhookSecretNotFound) {
			return err
		}
	}
	return nil
}

// publishingManifestSettings document the publishing settings in the manifest.
var publishingManifestSettings = []modkit.Setting{
	{Key: SettingAllowPrivateAddresses, Default: "false", Description: "Let API portals resolve to private or loopback addresses (an on-premises portal on an internal network); link-local (cloud metadata), unspecified, multicast and broadcast addresses stay refused. Off, a portal URL must reach a public address."},
	{Key: SettingCACertPath, Default: "", Description: "A PEM bundle trusted besides the system roots when calling API portals (a portal with a certificate from a private CA)."},
	{Key: SettingRequestTimeoutSeconds, Default: strconv.Itoa(int(defaultRequestTimeout / time.Second)), Description: "How long each call to an API portal may take, in seconds (1 to 300), as on the API Control Plane; uploading a listing's content may take twice as long. A failed call that can be repeated is tried once more."},
}

type publishingSettings struct {
	allowPrivate bool
	caCertPath   string
	timeout      time.Duration
}

func loadSettings(config func(string) string) (publishingSettings, error) {
	s := publishingSettings{
		caCertPath: config(SettingCACertPath),
		timeout:    defaultRequestTimeout,
	}
	if v := config(SettingAllowPrivateAddresses); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return s, fmt.Errorf("%s must be true or false", SettingAllowPrivateAddresses)
		}
		s.allowPrivate = b
	}
	if v := config(SettingRequestTimeoutSeconds); v != "" {
		n, err := strconv.Atoi(v)
		// Compared as seconds: a huge number would overflow once made a duration.
		if err != nil || n < 1 || n > int(maxRequestTimeout/time.Second) {
			return s, fmt.Errorf("%s must be a number of seconds from 1 to %d", SettingRequestTimeoutSeconds, int(maxRequestTimeout/time.Second))
		}
		s.timeout = time.Duration(n) * time.Second
	}
	return s, nil
}
