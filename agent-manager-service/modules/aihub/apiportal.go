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

// The AI Hub's API portals: an organization adds the API portals it publishes
// to. A portal trusts this control plane by a portal access key made in the
// portal, kept in the module's secret store. aihub.go adds these pieces to the
// module.

import (
	"fmt"
	"strconv"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalperm"
)

// ActionCheckPortal is the audit action of the connection check, whose
// permission (portals.read) gates reads too.
const ActionCheckPortal = "portals.check-connection"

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

// publishingManifest is what the API portals add to the module's manifest.
func publishingManifest() (perms []modkit.Permission, audits []modkit.AuditAction, page modkit.Page) {
	portalDetails := map[string]string{
		"url":                       "url",
		"publicUrl":                 "url",
		"orgHandle":                 "name",
		"status":                    "enum",
		portalAuditKeyRotatedDetail: "flag",
		portalAuditKeyFingerprint:   "fingerprint",
	}
	audits = []modkit.AuditAction{
		{Name: portalperm.Short(portalperm.PortalsCreate), Class: "credential", Description: "Add an API portal", Details: portalDetails},
		{Name: portalperm.Short(portalperm.PortalsUpdate), Class: "credential", Description: "Update an API portal or replace its key", Details: portalDetails},
		{Name: portalperm.Short(portalperm.PortalsDelete), Class: "credential", Description: "Remove an API portal", Details: portalDetails},
		{Name: ActionCheckPortal, Description: "Check that an API portal accepts this control plane's key"},
	}
	return permissions(), audits, modkit.Page{ID: "ai-hub/api-portals", Permission: portalperm.Short(portalperm.PortalsRead)}
}

// activatePublishing wires the API portals on the runtime. It only builds and
// registers; nothing here writes.
func activatePublishing(rt modkit.Runtime) error {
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
	RegisterRoutes(NewModuleRouter(rt), NewController(registry, NewConnectionService(portals, registry, client, rt.Logger())))
	return nil
}

// publishingManifestSettings document the publishing settings in the manifest.
var publishingManifestSettings = []modkit.Setting{
	{Key: SettingAllowPrivateAddresses, Default: "false", Description: "Let API portals resolve to private, loopback or link-local addresses (an on-premises portal on an internal network). Off, a portal URL must reach a public address."},
	{Key: SettingCACertPath, Default: "", Description: "A PEM bundle trusted besides the system roots when calling API portals (a portal with a certificate from a private CA)."},
	{Key: SettingRequestTimeoutSeconds, Default: strconv.Itoa(int(defaultRequestTimeout / time.Second)), Description: "How long each call to an API portal may take, in seconds (1 to 300)."},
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
		if err != nil || n < 1 || time.Duration(n)*time.Second > maxRequestTimeout {
			return s, fmt.Errorf("%s must be a number of seconds from 1 to %d", SettingRequestTimeoutSeconds, int(maxRequestTimeout/time.Second))
		}
		s.timeout = time.Duration(n) * time.Second
	}
	return s, nil
}
