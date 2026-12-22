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

// Package aihub is the AI Hub module: the self-service catalog where developers find MCP servers and agents and
// subscribe to them. Subscription plans (sets of request, tool-call, token and custom conditions that MCP proxies
// offer and agents subscribe to) are core resources: the core keeps them and serves their API. The gateway
// enforces them with the subscription-validation (v2) and subscription rate-limit policies.
//
// It is an optional module: the acp distribution links it, and an operator turns it on by listing it under
// `modules:` in config.yaml. Its first part is a webhook (plan_webhook_controller.go) at /m/ai-hub/webhooks/events on
// the internal server, through which plans made in a developer portal are copied into the core (rt.Core()), with
// the subscriptions made there, which the module keeps. Gateways get each subscription, and the plan it is on,
// through the AI Gateway (subplanv1); the core counts a plan's subscriptions through subplanv1.Subscriptions.
//
// Its second part is publishing (apiportal.go): an organization adds the API portals it publishes to and
// publishes its MCP proxies to them, reading them from the AI Gateway (mcp.catalog/v1) and removing a deleted
// proxy's records on the gateway's mcpcatalogv1.ProxyDeleted.
package aihub

import (
	"context"
	"embed"
	"io/fs"
	"net/http"
	"slices"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modkit/contracts/mcpcatalogv1"
	"github.com/wso2/agent-manager/acp/modkit/contracts/subplanv1"
	"github.com/wso2/agent-manager/acp/modules/aihub/portalperm"
	"github.com/wso2/agent-manager/acp/pkg/subscriptionplan"
)

// Name is the module's name: its routes are under /api/v2 (the webhook secrets at /api/v2/webhook-secrets, the
// portals at /api/v2/ai-hubs), its tables are mod_ai_hub_*, and its permissions are ai_hub:<resource>:<verb>.
const Name = portalperm.Module

// A subscription change is published, in the same transaction, as the contract's
// subplanv1.SubscriptionChanged; the AI Gateway sends it to the organization's gateways.

// Permissions, by their short names: the host names them ai_hub:<name>, and each action
// has its own, so the audit trail names it.
const (
	PermWebhookSecretRead   = "webhook_secret:read"
	PermWebhookSecretCreate = "webhook_secret:create"
	PermWebhookSecretRotate = "webhook_secret:rotate"
	PermWebhookSecretDelete = "webhook_secret:delete"
)

// ActionPortalSync is the audit action of a developer portal's webhook delivery, which creates, changes or
// deletes a plan or a subscription.
const ActionPortalSync = "portal:sync"

// ActionWebhookSecretVersionDelete is the audit action of deleting one version of a webhook secret, which the
// webhook-secret-delete permission gates with deleting the whole secret.
const ActionWebhookSecretVersionDelete = "webhook_secret:version_delete"

// auditResourceWebhookSecret and auditDetailVersion name, in the audit records of webhook secret changes, the secret
// and the version made or removed.
const (
	auditResourceWebhookSecret = "webhook-secret"
	auditDetailVersion         = "version"
)

func init() { modkit.Register(Module()) }

// Module returns the module, for tests that build their own host.
func Module() modkit.Module { return module{} }

type module struct{}

func (module) Manifest() modkit.Manifest {
	pubPerms, pubAudits := publishingManifest()
	return modkit.Manifest{
		Name:        Name,
		DisplayName: "AI Hub",
		Description: "AI Hub: subscriptions from developer portals, and publishing MCP servers and agents to API portals",
		CoreAPI:     modkit.CoreAPIVersion,
		Settings:    append(append([]modkit.Setting{}, settings...), publishingManifestSettings...),
		Permissions: append([]modkit.Permission{
			{Name: PermWebhookSecretRead, DisplayName: "View Webhook Secrets", Description: "View developer portal webhook secrets (masked)"},
			{Name: PermWebhookSecretCreate, DisplayName: "Create Webhook Secrets", Description: "Create developer portal webhook secrets"},
			{Name: PermWebhookSecretRotate, DisplayName: "Rotate Webhook Secrets", Description: "Rotate developer portal webhook secrets"},
			{Name: PermWebhookSecretDelete, DisplayName: "Delete Webhook Secrets", Description: "Delete developer portal webhook secrets and their versions"},
		}, pubPerms...),
		RoleGrants: mergeRoleGrants(map[string][]string{
			"ACP Admin": {
				PermWebhookSecretRead, PermWebhookSecretCreate, PermWebhookSecretRotate, PermWebhookSecretDelete,
			},
			// Platform engineers add AI Hubs, so they also set up each hub's portal events:
			// here the person adding a hub issues its webhook secret, where the API Control
			// Plane issues it itself. Deleting stays with admins, as there.
			"Platform Engineer": {
				PermWebhookSecretRead, PermWebhookSecretCreate, PermWebhookSecretRotate,
			},
			"Developer": {PermWebhookSecretRead},
		}, portalperm.RoleGrants),
		Subscribes: []string{mcpcatalogv1.ProxyDeleted.Name()},
		Events: []modkit.EventType{
			{Name: subplanv1.SubscriptionChanged.Name(), Description: "A subscription was created, changed or deleted."},
		},
		AuditActions: append([]modkit.AuditAction{
			// A plan made in a developer portal, copied in by a signed webhook delivery: a change to the
			// organization's configuration, made on the internal server.
			{Name: ActionPortalSync, Description: "Copy in a subscription plan or a subscription from a developer portal"},
			// Webhook secrets are credentials: their records name the secret (AuditResource, by its handle) and the
			// version made or removed, never its value or hash.
			{
				Name: PermWebhookSecretCreate, Class: "credential", Description: "Create a developer portal webhook secret",
				Details: map[string]string{auditDetailVersion: "count"},
			},
			{
				Name: PermWebhookSecretRotate, Class: "credential", Description: "Rotate a developer portal webhook secret",
				Details: map[string]string{auditDetailVersion: "count"},
			},
			{
				Name: PermWebhookSecretDelete, Class: "credential", Description: "Delete a developer portal webhook secret",
			},
			// Deleting one version shares the delete permission but is its own action, so its intent record,
			// written before the handler runs, already says which operation it is.
			{
				Name: ActionWebhookSecretVersionDelete, Class: "credential", Description: "Delete a version of a developer portal webhook secret",
				Details: map[string]string{auditDetailVersion: "count"},
			},
		}, pubAudits...),
	}
}

// mergeRoleGrants joins two role → permissions maps, keeping each permission once per role.
func mergeRoleGrants(a, b map[string][]string) map[string][]string {
	out := make(map[string][]string, len(a)+len(b))
	for _, m := range []map[string][]string{a, b} {
		for role, perms := range m {
			for _, p := range perms {
				if !slices.Contains(out[role], p) {
					out[role] = append(out[role], p)
				}
			}
		}
	}
	return out
}

//go:embed migrations
var migrations embed.FS

// Migrations creates the module's tables (mod_ai_hub_*), rendered from schema/ by make schema.
func (module) Migrations() fs.FS {
	sub, err := fs.Sub(migrations, "migrations")
	if err != nil {
		panic(err)
	}
	return sub
}

// DeleteHooks removes a deleted agent's drafts and listing records, in the delete's transaction, whether the
// module is on or off; the portals are not called, so its listings stay there, as Platform API. It also keeps a plan with subscriptions from changing what its subscribers get while the module is off: the
// core then has no subscription counter (subplanv1.Subscriptions), and asks this hook instead. Subscriptions belong
// to the organization, not to a project, agent or environment, so no other delete is hooked.
func (module) DeleteHooks(h modkit.Hooks) {
	h.OnDelete(modkit.ResourceSubscriptionPlan, modkit.Validate, planLockHook(h.DB))
	h.OnDelete(modkit.ResourceAgent, modkit.Finalize, func(_ context.Context, req modkit.HookRequest) error {
		return RemoveAgentListings(req.Tx, req.OrgID, req.ID)
	})
}

// planLockHook refuses, with 409, an update of a plan's name, conditions or expiry while subscriptions are on it or
// a developer portal listing, a draft or a published one, offers it.
func planLockHook(db func() *gorm.DB) modkit.HookFunc {
	return func(ctx context.Context, req modkit.HookRequest) error {
		if req.Action != modkit.ActionUpdate {
			return nil
		}
		name, _ := req.Object["name"].(string)
		n, err := (&subscriptionService{db: db}).countOnPlan(ctx, nil, req.OrgID, req.ID)
		if err != nil {
			return err
		}
		if n > 0 {
			return &modkit.Error{Status: http.StatusConflict, Message: subscriptionplan.EditInUse(name).Error()}
		}
		if n, err = countListingsOnPlan(db())(ctx, nil, req.OrgID, req.ID); err != nil {
			return err
		}
		if n > 0 {
			return &modkit.Error{Status: http.StatusConflict, Message: subscriptionplan.EditListed(name).Error()}
		}
		return nil
	}
}

// Start registers the routes. It runs once, at boot, on every replica.
func (module) Start(_ context.Context, rt modkit.Runtime) error {
	log := rt.Logger()
	// Plans are core resources, read and copied in through rt.Core().
	plans := corePlans{core: rt.Core}
	subs := &subscriptionService{
		db: rt.DB, secrets: rt.Secrets, plans: plans,
		publish: func(ctx context.Context, tx *gorm.DB, data subplanv1.SubscriptionChange) error {
			return modkit.PublishTx(rt, ctx, tx, subplanv1.SubscriptionChanged, data)
		},
		log: log.With("component", "subscriptions"), now: time.Now,
	}
	cfg, err := webhookConfigFrom(rt.Config)
	if err != nil {
		return err
	}
	secrets := &webhookSecretService{
		db: rt.DB, secrets: rt.Secrets, maxVersions: cfg.SecretMaxVersions,
		log: log.With("component", "webhook-secrets"), now: time.Now, generate: newWebhookSecretValue,
	}
	// The webhook a developer portal delivers plans to, on the internal server at /m/ai-hub/webhooks/events. It
	// has no user sign-in: the receiver authenticates each delivery by its signature, with one of the
	// organizations' webhook secrets.
	rt.HandleWebhook(http.MethodPost, webhookPath, (&webhookReceiver{
		cfg: cfg, plans: plans, subscriptions: subs, secrets: secrets, core: rt.Core(),
		log: log.With("component", "plan-webhook"), now: time.Now,
	}).ServeHTTP, modkit.Audit(ActionPortalSync))
	// The organization's webhook secrets, one per developer portal that sends it deliveries.
	// Changes to them are credential changes, so they are audited fail-closed, as the AI Gateway's API keys and
	// gateway tokens are: the core writes an intent record before the handler runs, and answers 503 when it can't.
	ws := &webhookSecretController{secrets: secrets, core: rt.Core, log: log}
	failClosed := modkit.AuditFailClosed()
	rt.Handle(http.MethodPost, "/webhook-secrets", PermWebhookSecretCreate, ws.createSecret, failClosed)
	rt.Handle(http.MethodGet, "/webhook-secrets", PermWebhookSecretRead, ws.listSecrets)
	rt.Handle(http.MethodGet, "/webhook-secrets/{webhookSecretId}", PermWebhookSecretRead, ws.getSecret)
	rt.Handle(http.MethodDelete, "/webhook-secrets/{webhookSecretId}", PermWebhookSecretDelete, ws.deleteSecret, failClosed)
	rt.Handle(http.MethodPost, "/webhook-secrets/{webhookSecretId}/rotate", PermWebhookSecretRotate, ws.rotateSecret,
		failClosed)
	rt.Handle(http.MethodDelete, "/webhook-secrets/{webhookSecretId}/versions/{version}", PermWebhookSecretDelete,
		ws.deleteSecretVersion, modkit.Audit(ActionWebhookSecretVersionDelete), failClosed)
	// Gateways pull the subscriptions, and the plans they are on, when they connect; the AI Gateway pushes each
	// subscription change, after its plan, on subplanv1.SubscriptionChanged.
	modkit.Provide(rt, subplanv1.ID, subplanv1.Source(planSource{plans: plans, subscriptions: subs}))
	// The core counts a plan's subscriptions, which keep its name, conditions and expiry from changing.
	modkit.Provide(rt, subplanv1.Subscriptions, subplanv1.SubscriptionCounter(subs.countOnPlan))
	// and the listings, drafts and published, that offer it: a plan any of them uses isn't deleted.
	modkit.Provide(rt, subplanv1.Publications, subplanv1.PublicationCounter(countListingsOnPlan(rt.DB())))
	// Publishing: API portals and listings, under /api/v2/ai-hubs and /api/v2/mcp-proxies/{proxyId}/publications.
	return activatePublishing(rt, secrets)
}
