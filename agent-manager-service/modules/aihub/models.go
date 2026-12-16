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

import (
	"strings"
	"time"

	"github.com/google/uuid"
)

// Portal registration statuses. They don't limit what is published to a portal. A
// portal registered through the API is active at once; a portal provisioned
// elsewhere (Cloud) starts pending and is moved on by whoever provisions it.
const (
	PortalStatusPending = "pending"
	PortalStatusActive  = "active"
	PortalStatusFailed  = "failed"
)

// defaultPortalOrgPath is the path of the organization a portal ships with, under its
// root: where "View in portal" links go when a registration has no public URL.
const defaultPortalOrgPath = "/api-portal/default"

// Kinds of artifact that can be published.
const (
	KindMCPProxy = "mcp-proxy"
	KindAgent    = "agent"
)

// Statuses of a live listing. A draft has none. A deprecated listing stays on
// the portal, marked as deprecated, until it is republished or unpublished.
const (
	StatusPublished  = "PUBLISHED"
	StatusDeprecated = "DEPRECATED"
)

// Whether AI agents in the portal may discover and call a listing.
const (
	AgentVisibilityVisible = "VISIBLE"
	AgentVisibilityHidden  = "HIDDEN"
)

// Types of content a listing holds. The first three are named as on the API Control Plane.
const (
	// ContentImage is the thumbnail.
	ContentImage = "IMAGE"
	// ContentMarketing is the landing page.
	ContentMarketing = "MARKETING"
	// ContentAPIDefinition is what the listing lists: an MCP proxy's tools, resources and prompts, or the
	// Agent Card (Publication.Definition).
	ContentAPIDefinition = "API_DEFINITION"
	// ContentSyncedDefinition is Publication.SyncedDefinition. Only here, and never sent to the portal.
	ContentSyncedDefinition = "SYNCED_DEFINITION"
	// ContentCardURL is Publication.CardURL, as text. Only here: the portal takes it in the listing's details.
	ContentCardURL = "CARD_URL"
)

// Portal is an API portal registered for an organization: where it is and
// how it trusts this control plane: by a shared key, kept in the secret
// store at sharedKeyPath(ID).
type Portal struct {
	ID          uuid.UUID `gorm:"column:id;primaryKey"`
	OrgID       string    `gorm:"column:org_id"`
	Handle      string    `gorm:"column:handle"`
	DisplayName string    `gorm:"column:display_name"`
	Description *string   `gorm:"column:description"`
	// URL is the portal root as this service reaches it; listings are pushed here.
	URL string `gorm:"column:url"`
	// PublicURL is the portal organization's URL as browsers reach it, e.g.
	// https://portal.example.com/api-portal/acme. Nil means the default
	// organization under URL.
	PublicURL *string   `gorm:"column:public_url"`
	Status    string    `gorm:"column:status"`
	CreatedBy *string   `gorm:"column:created_by"`
	CreatedAt time.Time `gorm:"column:created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at"`
}

// TableName returns the table name for Portal.
func (Portal) TableName() string { return "mod_ai_hub_portals" }

// LinkBase is the portal organization's URL to build browser links from: the public
// URL as given, else the default organization under the push URL.
func (p *Portal) LinkBase() string {
	if p.PublicURL != nil && *p.PublicURL != "" {
		return strings.TrimRight(*p.PublicURL, "/")
	}
	return strings.TrimRight(p.URL, "/") + defaultPortalOrgPath
}

// Publication is one item's listing on one portal: its draft, or its live
// listing (the one the portal shows). An artifact has at most one of each per
// portal. CardURL, Definition, SyncedDefinition and Plans are kept in tables of
// their own (Content, PublicationPlan): the repository loads and saves them with it.
type Publication struct {
	ID       uuid.UUID `gorm:"column:id;primaryKey"`
	OrgID    string    `gorm:"column:org_id"`
	PortalID uuid.UUID `gorm:"column:portal_id"`
	ItemID   uuid.UUID `gorm:"column:item_id"`
	Kind     string    `gorm:"column:kind"`
	IsDraft  bool      `gorm:"column:is_draft"`
	// Status is set on the live listing only.
	Status *string `gorm:"column:status"`
	// PortalRef is the listing's handle on the portal.
	PortalRef   string  `gorm:"column:portal_ref"`
	DisplayName string  `gorm:"column:display_name"`
	Version     string  `gorm:"column:version"`
	Description *string `gorm:"column:description"`
	// EndpointURL is the item's URL when the draft was saved: the gateway's, or an agent's own when the gateway
	// does not serve it; empty for an MCP proxy not deployed. It is what the console offers; the draft's own
	// URLs are only what the page sent.
	EndpointURL string `gorm:"column:endpoint_url"`
	// ProductionURL is the production URL the listing shows; nil for none (an agent can't be published then).
	ProductionURL *string `gorm:"column:production_url"`
	// SandboxURL is the sandbox URL the listing shows; nil for none.
	SandboxURL *string `gorm:"column:sandbox_url"`
	// CardURL is where A2A clients read an agent listing's card, as the page sent it; nil sends none, and
	// the portal then shows only the card itself.
	CardURL *string `gorm:"-"`
	// Definition is the listing's tools, resources and prompts as JSON.
	Definition *string `gorm:"-"`
	// SyncedDefinition is the MCP proxy's whole definition (every tool, resource and
	// prompt it offered, listed or not) when the listing was last synced with it. Nil
	// when not known: the listing's own definition stands in.
	SyncedDefinition *string `gorm:"-"`
	// AgentVisibility is VISIBLE or HIDDEN.
	AgentVisibility string `gorm:"column:agent_visibility"`
	// Tags and Labels (portal view handles) are sent as they are; nil means none.
	Tags   []string `gorm:"column:tags;serializer:json"`
	Labels []string `gorm:"column:labels;serializer:json"`
	// Plans are the subscription plans the listing offers (MCP proxies), by name.
	Plans               []PublicationPlan `gorm:"-"`
	BusinessOwner       *string           `gorm:"column:business_owner"`
	BusinessOwnerEmail  *string           `gorm:"column:business_owner_email"`
	TechnicalOwner      *string           `gorm:"column:technical_owner"`
	TechnicalOwnerEmail *string           `gorm:"column:technical_owner_email"`
	CreatedBy           *string           `gorm:"column:created_by"`
	CreatedAt           time.Time         `gorm:"column:created_at"`
	UpdatedBy           *string           `gorm:"column:updated_by"`
	UpdatedAt           time.Time         `gorm:"column:updated_at"`
}

// TableName returns the table name for Publication.
func (Publication) TableName() string { return "mod_ai_hub_publications" }

// PlanHandles are the handles of the plans the listing offers, in their order.
func (p *Publication) PlanHandles() []string {
	out := make([]string, 0, len(p.Plans))
	for _, plan := range p.Plans {
		out = append(out, plan.PlanHandle)
	}
	return out
}

// PublicationPlan is a subscription plan a listing offers. The plan itself is the core's.
type PublicationPlan struct {
	OrgID              string    `gorm:"column:org_id;primaryKey"`
	PublicationID      uuid.UUID `gorm:"column:publication_id;primaryKey"`
	SubscriptionPlanID string    `gorm:"column:subscription_plan_id;primaryKey"`
	PlanHandle         string    `gorm:"column:plan_handle"`
	// DisplayName is the plan's name when the listing was last saved with it.
	DisplayName string    `gorm:"column:display_name"`
	CreatedBy   *string   `gorm:"column:created_by"`
	CreatedAt   time.Time `gorm:"column:created_at"`
}

// TableName returns the table name for PublicationPlan.
func (PublicationPlan) TableName() string { return "mod_ai_hub_publication_plan_mappings" }

// Content is one thing a listing holds, such as its thumbnail (the Content* types).
type Content struct {
	ID            uuid.UUID `gorm:"column:id;primaryKey"`
	OrgID         string    `gorm:"column:org_id"`
	PublicationID uuid.UUID `gorm:"column:publication_id"`
	Type          string    `gorm:"column:type"`
	// ContentType is image/png or image/jpeg for a thumbnail, text/markdown for a landing page.
	ContentType string    `gorm:"column:content_type"`
	FileName    *string   `gorm:"column:file_name"`
	Content     []byte    `gorm:"column:content"`
	CreatedBy   *string   `gorm:"column:created_by"`
	CreatedAt   time.Time `gorm:"column:created_at"`
	UpdatedBy   *string   `gorm:"column:updated_by"`
	UpdatedAt   time.Time `gorm:"column:updated_at"`
}

// TableName returns the table name for Content.
func (Content) TableName() string { return "mod_ai_hub_publication_contents" }

// PublicationWithPortal is a publication with the portal it belongs to.
type PublicationWithPortal struct {
	Publication Publication
	Portal      Portal
}
