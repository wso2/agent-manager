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
// publishes to (AI Hubs), where developers find what it lists. A portal
// trusts this control plane by a portal access key made in the portal, kept in
// the module's secret store. aihub.go adds these pieces to the module.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalperm"
)

// ActionCheckPortal is the audit action of checking a portal's connection, which
// the read permission gates.
const ActionCheckPortal = "api_portal:check_connection"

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
	// SettingRequestTimeoutSeconds bounds each call to a portal (1-300; 30 by default).
	SettingRequestTimeoutSeconds = "request_timeout_seconds"
)

const (
	defaultRequestTimeout = 30 * time.Second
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
	audits = []modkit.AuditAction{
		{Name: portalperm.Short(portalperm.APIPortalCreate), Class: "credential", Description: "Add an AI Hub", Details: portalDetails},
		{Name: portalperm.Short(portalperm.APIPortalUpdate), Class: "credential", Description: "Update an AI Hub or replace its key", Details: portalDetails},
		{Name: portalperm.Short(portalperm.APIPortalDelete), Class: "credential", Description: "Remove an AI Hub", Details: deleteDetails},
		{Name: ActionCheckPortal, Description: "Check that an AI Hub accepts this control plane's key"},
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
	router := NewModuleRouter(rt)
	RegisterRoutes(router, NewController(registry, NewConnectionService(portals, registry, client, rt.Logger())))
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
	{Key: SettingRequestTimeoutSeconds, Default: strconv.Itoa(int(defaultRequestTimeout / time.Second)), Description: "How long each call to an API portal may take, in seconds (1 to 300). A connection check, with its retries, stops after 60 seconds."},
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
