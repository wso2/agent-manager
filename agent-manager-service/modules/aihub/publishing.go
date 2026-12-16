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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/mcpcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

const (
	// MaxDefinitionBytes bounds a listing's definition.
	MaxDefinitionBytes = 1 << 20
	maxListingName     = 255
	maxListingVersion  = 30
	maxListingDesc     = 1023
	// maxListingURL bounds a production or sandbox URL: the portal keeps no more.
	maxListingURL = 255
	// maxGatewayURL bounds the gateway URL kept with a listing.
	maxGatewayURL = 2048
	// portalOperationTimeout bounds all the portal calls of one publish, unpublish or
	// deprecate together, as Platform API does: below the API server's default write
	// timeout (90s), so the caller gets the outcome.
	portalOperationTimeout = 65 * time.Second
	viewPathMCP            = "/views/default/mcp/"
)

// DefinitionCounts counts what a listing's definition lists.
type DefinitionCounts struct {
	Tools     int
	Resources int
	Prompts   int
}

// DraftInput saves a draft listing.
type DraftInput struct {
	// Match is the revision the draft is saved over.
	Match       ListingMatch
	DisplayName string
	Version     string
	Description string
	// ProductionURL and SandboxURL are the URLs the listing shows; empty for none.
	// Both are absolute http(s) URLs, as on the API Control Plane's publish page.
	ProductionURL string
	SandboxURL    string
	// CardURL is where A2A clients read an agent listing's card, an absolute
	// http(s) URL; empty for none. MCP listings have none.
	CardURL string
	// AgentVisibility is VISIBLE or HIDDEN; empty means VISIBLE.
	AgentVisibility string
	Tags            []string
	// Labels are the handles of the portal views that show the listing; none
	// means the portal's default view.
	Labels []string
	Owners Owners
	// SubscriptionPlans are the handles of the plans the listing offers, from
	// those the proxy offers. Nil keeps the draft's, none for a new draft. Empty
	// offers none.
	SubscriptionPlans *[]string
}

// Owners are the contacts a listing shows on the portal.
type Owners struct {
	BusinessOwner       string
	BusinessOwnerEmail  string
	TechnicalOwner      string
	TechnicalOwnerEmail string
}

// Listing is a draft or live listing of an MCP proxy on a portal.
type Listing struct {
	Publication *Publication
	Portal      *Portal
	ProxyHandle string
	Counts      DefinitionCounts
	// ViewURL is the listing's page on the portal; set for a live listing.
	ViewURL string
	// HasThumbnail and HasLandingPage say which content the listing carries.
	HasThumbnail   bool
	HasLandingPage bool
	// Partial is set when the plan names and content couldn't be read after a change
	// that succeeded: they are unknown, not absent.
	Partial bool
	// Plans are the subscription plans the listing offers, named as they are now.
	Plans []PlanRef
}

// ListingSummary is where an MCP proxy is listed or drafted, per portal.
type ListingSummary struct {
	Portal  *Portal
	Live    *Publication
	Draft   *Publication
	ViewURL string
}

// CatalogLookup finds the module that describes MCP proxies (mcp.catalog/v1,
// provided by the AI Gateway). It is looked up on every call, since the
// active modules can change at runtime.
type CatalogLookup func() (mcpcatalogv1.Catalog, bool)

// mcpProxy is an organization MCP proxy as the catalog describes it, with its
// id parsed.
type mcpProxy struct {
	*mcpcatalogv1.Proxy
	itemID uuid.UUID
}

// PublishingService publishes organization MCP proxies to API portals. A listing
// is drafted first, then published; a live listing can be taken down again and
// is then kept as a draft.
type PublishingService interface {
	GetDraft(ctx context.Context, orgID, portalHandle, proxyHandle string) (*Listing, error)
	SaveDraft(ctx context.Context, orgID, portalHandle, proxyHandle string, in DraftInput) (*Listing, error)
	GetDraftDefinition(ctx context.Context, orgID, portalHandle, proxyHandle string) (json.RawMessage, error)
	// ReplaceDraftDefinition sets what the draft lists. It returns the draft's new revision, as every change of a
	// draft's parts does.
	ReplaceDraftDefinition(
		ctx context.Context, orgID, portalHandle, proxyHandle string, definition []byte, match ListingMatch,
	) (time.Time, error)
	GetPublication(ctx context.Context, orgID, portalHandle, proxyHandle string) (*Listing, error)
	GetPublicationDefinition(ctx context.Context, orgID, portalHandle, proxyHandle string) (json.RawMessage, error)
	// GetDraftSyncedDefinition and GetPublicationSyncedDefinition return the MCP proxy's
	// whole definition as the listing was last synced with it (the listing's own
	// definition when that is not known). ReplaceDraftSyncedDefinition records it.
	GetDraftSyncedDefinition(ctx context.Context, orgID, portalHandle, proxyHandle string) (json.RawMessage, error)
	ReplaceDraftSyncedDefinition(
		ctx context.Context, orgID, portalHandle, proxyHandle string, definition []byte, match ListingMatch,
	) (time.Time, error)
	GetPublicationSyncedDefinition(ctx context.Context, orgID, portalHandle, proxyHandle string) (json.RawMessage, error)
	// Publish pushes the draft to the portal and makes it the live listing. It
	// reports whether this is the first publish from here (a listing the portal
	// already had under the handle is updated either way).
	Publish(ctx context.Context, orgID, portalHandle, proxyHandle string, match ListingMatch) (*Listing, bool, error)
	// Unpublish takes the listing off the portal, only at the revision the caller asks for, as Deprecate.
	Unpublish(ctx context.Context, orgID, portalHandle, proxyHandle string, match ListingMatch) error
	// Deprecate marks a published listing as deprecated on the portal. The
	// listing stays until it is unpublished; publishing again lifts it.
	Deprecate(ctx context.Context, orgID, portalHandle, proxyHandle string, match ListingMatch) (*Listing, error)
	// GetDraftContent and GetPublicationContent return a listing's thumbnail or
	// landing page (ContentThumbnail, ContentLandingPage); ErrContentNotFound when it has none.
	GetDraftContent(ctx context.Context, orgID, portalHandle, proxyHandle, kind string) (*Content, error)
	GetPublicationContent(ctx context.Context, orgID, portalHandle, proxyHandle, kind string) (*Content, error)
	// SaveDraftThumbnail stores a PNG or JPEG as the draft's thumbnail.
	SaveDraftThumbnail(
		ctx context.Context, orgID, portalHandle, proxyHandle, fileName string, data []byte, match ListingMatch,
	) (time.Time, error)
	// SaveDraftLandingPage stores the draft's Markdown landing page; blank removes it.
	SaveDraftLandingPage(
		ctx context.Context, orgID, portalHandle, proxyHandle string, markdown []byte, match ListingMatch,
	) (time.Time, error)
	// DeleteDraftContent removes the draft's thumbnail or landing page.
	DeleteDraftContent(
		ctx context.Context, orgID, portalHandle, proxyHandle, kind string, match ListingMatch,
	) (time.Time, error)
	// ListForProxy returns the proxy's listings, and the gateway URL it is served on now ("" when not deployed):
	// a listing's production URL before any draft holds one.
	ListForProxy(ctx context.Context, orgID, proxyHandle string) ([]ListingSummary, string, error)
	// RemoveProxyListings removes the drafts and listing records of a deleted MCP
	// proxy. As in Platform API, the portals are not called: published listings
	// stay there.
	RemoveProxyListings(ctx context.Context, orgID, proxyID string) error
}

type publishingService struct {
	portals      PortalRepository
	publications PublicationRepository
	catalog      CatalogLookup
	credentials  Credentials
	client       portalclient.Client
	logger       *slog.Logger
	// plans reads the organization's subscription plans (SetPlans); nil: listings offer none.
	plans PlanLookup
}

// NewPublishingService creates the PublishingService.
func NewPublishingService(
	portals PortalRepository,
	publications PublicationRepository,
	catalog CatalogLookup,
	credentials Credentials,
	client portalclient.Client,
	logger *slog.Logger,
) PublishingService {
	return &publishingService{
		portals:      portals,
		publications: publications,
		catalog:      catalog,
		credentials:  credentials,
		client:       client,
		logger:       logger,
	}
}

func (s *publishingService) GetDraft(ctx context.Context, orgID, portalHandle, proxyHandle string) (*Listing, error) {
	portal, proxy, err := s.load(ctx, orgID, portalHandle, proxyHandle)
	if err != nil {
		return nil, err
	}
	draft, err := s.get(ctx, orgID, proxy.itemID, portal.ID, true)
	if err != nil {
		return nil, err
	}
	return s.view(ctx, portal, proxy.Handle, draft)
}

func (s *publishingService) SaveDraft(
	ctx context.Context, orgID, portalHandle, proxyHandle string, in DraftInput,
) (*Listing, error) {
	displayName := strings.TrimSpace(in.DisplayName)
	version := strings.TrimSpace(in.Version)
	description := strings.TrimSpace(in.Description)
	switch {
	case displayName == "" || utf8.RuneCountInString(displayName) > maxListingName:
		return nil, fmt.Errorf("%w: displayName is required and must be at most %d characters", httpx.ErrInvalidInput, maxListingName)
	case version == "" || utf8.RuneCountInString(version) > maxListingVersion:
		return nil, fmt.Errorf("%w: version is required and must be at most %d characters", httpx.ErrInvalidInput, maxListingVersion)
	case utf8.RuneCountInString(description) > maxListingDesc:
		return nil, fmt.Errorf("%w: description must be at most %d characters", httpx.ErrInvalidInput, maxListingDesc)
	}
	if err := checkText(displayName, version, description); err != nil {
		return nil, err
	}
	details, err := normalizeDetails(in)
	if err != nil {
		return nil, err
	}
	portal, proxy, err := s.load(ctx, orgID, portalHandle, proxyHandle)
	if err != nil {
		return nil, err
	}
	if utf8.RuneCountInString(proxy.URL) > maxGatewayURL {
		return nil, fmt.Errorf("%w: the MCP proxy's URL is too long to list", httpx.ErrInvalidInput)
	}
	existing, err := s.publications.Get(ctx, orgID, proxy.itemID, portal.ID, true)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("failed to read the draft listing: %w", err)
	}
	if in.Match.isSet() {
		base := existing
		if base == nil {
			// Without a draft, the change starts from the published listing.
			base, err = s.publications.Get(ctx, orgID, proxy.itemID, portal.ID, false)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				base = nil
			} else if err != nil {
				return nil, fmt.Errorf("failed to read the published listing: %w", err)
			}
		}
		if err := in.Match.check(base); err != nil {
			return nil, err
		}
	}
	actor := callerID(ctx)
	var desc *string
	if description != "" {
		desc = &description
	}
	var current []string
	if existing != nil {
		current = existing.SubscriptionPlans
	}
	var requested []string
	if in.SubscriptionPlans != nil {
		requested = *in.SubscriptionPlans
	}
	keepPlans := in.SubscriptionPlans == nil
	// As Platform API: once the proxy is published here, the draft may keep the plans the live listing offers
	// and those it selects already, although since deactivated, expired or deprecated. A first draft keeps none.
	var kept []string
	if !keepPlans {
		livePlans, published, lerr := s.livePlans(ctx, orgID, proxy.itemID, portal.ID)
		if lerr != nil {
			return nil, lerr
		}
		if published {
			kept = append(livePlans, current...)
		}
	}
	plans, err := s.draftPlans(ctx, orgID, proxy.SubscriptionPlans, current, kept, requested, keepPlans)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		// A new draft holds only what the caller sent, as on Platform API: the publish page
		// fills in the gateway URL and the tools. Publishing needs a definition.
		draft := &Publication{
			OrgID:             orgID,
			PortalID:          portal.ID,
			ItemID:            proxy.itemID,
			Kind:              KindMCPProxy,
			IsDraft:           true,
			PortalRef:         proxy.Handle,
			DisplayName:       displayName,
			Version:           version,
			Description:       desc,
			EndpointURL:       proxy.URL,
			CreatedBy:         actor,
			UpdatedBy:         actor,
			SubscriptionPlans: plans,
		}
		details.applyTo(draft)
		if err := s.publications.CreateDraft(ctx, draft, in.Match); err != nil {
			err = in.Match.conflict(err)
			if errors.Is(err, ErrListingChanged) || errors.Is(err, httpx.ErrConflict) {
				return nil, err
			}
			return nil, fmt.Errorf("failed to save the draft listing: %w", err)
		}
		// The proxy may have been deleted since it was read, and its listings removed
		// before this one was saved: nothing would remove it later. When that can't be
		// told, this draft is removed too and the save fails, so the caller retries.
		rctx, recorded := recordContext(ctx)
		defer recorded()
		gone, err := s.proxyDeleted(rctx, orgID, proxy)
		switch {
		case err != nil:
			// A fresh bound: the check may have used up the first one.
			dctx, removed := recordContext(ctx)
			defer removed()
			if derr := s.publications.DeleteDraft(dctx, orgID, draft.ID, draft.UpdatedAt); derr != nil {
				return nil, fmt.Errorf("failed to remove a draft whose MCP proxy can't be read: %w", errors.Join(err, derr))
			}
			return nil, err
		case gone:
			if err := s.publications.DeleteByItem(rctx, orgID, proxy.itemID); err != nil {
				return nil, fmt.Errorf("failed to remove the draft of a deleted MCP proxy: %w", err)
			}
			return nil, ErrMCPProxyNotFound
		}
		return s.recordedView(ctx, portal, proxy.Handle, draft), nil
	}
	readAt := existing.UpdatedAt
	existing.DisplayName, existing.Version, existing.Description = displayName, version, desc
	existing.EndpointURL, existing.UpdatedBy = proxy.URL, actor
	existing.SubscriptionPlans = plans
	details.applyTo(existing)
	if err := s.publications.UpdateDraft(ctx, existing, readAt); err != nil {
		err = in.Match.conflict(err)
		switch {
		case errors.Is(err, ErrListingChanged):
			return nil, err
		case errors.Is(err, gorm.ErrRecordNotFound):
			return nil, fmt.Errorf("%w: the draft was published or removed by another request; save it again", httpx.ErrConflict)
		case errors.Is(err, httpx.ErrConflict):
			return nil, err
		default:
			return nil, fmt.Errorf("failed to save the draft listing: %w", err)
		}
	}
	return s.recordedView(ctx, portal, proxy.Handle, existing), nil
}

func (s *publishingService) GetDraftDefinition(ctx context.Context, orgID, portalHandle, proxyHandle string) (json.RawMessage, error) {
	draft, err := s.row(ctx, orgID, portalHandle, proxyHandle, true)
	if err != nil {
		return nil, err
	}
	return definitionOrNotFound(draft.Definition)
}

func (s *publishingService) ReplaceDraftDefinition(
	ctx context.Context, orgID, portalHandle, proxyHandle string, definition []byte, match ListingMatch,
) (time.Time, error) {
	normalized, _, err := NormalizeMCPDefinition(definition)
	if err != nil {
		return time.Time{}, err
	}
	return s.changeDraft(ctx, orgID, portalHandle, proxyHandle, match, func(d *Publication) { d.Definition = &normalized })
}

// changeDraft saves one change of a draft at the revision the caller asks for, and returns the new revision.
func (s *publishingService) changeDraft(
	ctx context.Context, orgID, portalHandle, proxyHandle string, match ListingMatch, change func(*Publication),
) (time.Time, error) {
	portal, proxy, err := s.load(ctx, orgID, portalHandle, proxyHandle)
	if err != nil {
		return time.Time{}, err
	}
	return s.changeItemDraft(ctx, orgID, proxy.itemID, portal.ID, match, change)
}

// changeItemDraft saves one change of an item's draft on a portal at the revision the caller asks for,
// and returns the new revision.
func (s *publishingService) changeItemDraft(
	ctx context.Context, orgID string, itemID, portalID uuid.UUID, match ListingMatch, change func(*Publication),
) (time.Time, error) {
	draft, err := s.matchedDraft(ctx, orgID, itemID, portalID, match)
	if err != nil {
		return time.Time{}, err
	}
	readAt := draft.UpdatedAt
	change(draft)
	draft.UpdatedBy = callerID(ctx)
	if err := s.publications.UpdateDraft(ctx, draft, readAt); err != nil {
		err = match.conflict(err)
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			return time.Time{}, ErrDraftNotFound
		case errors.Is(err, httpx.ErrConflict), errors.Is(err, ErrListingChanged):
			return time.Time{}, err
		default:
			return time.Time{}, fmt.Errorf("failed to save the draft: %w", err)
		}
	}
	return draft.UpdatedAt, nil
}

// matchedDraft reads a draft at the revision the caller asks for.
func (s *publishingService) matchedDraft(
	ctx context.Context, orgID string, itemID, portalID uuid.UUID, match ListingMatch,
) (*Publication, error) {
	draft, err := s.get(ctx, orgID, itemID, portalID, true)
	if err != nil {
		return nil, match.conflict(err)
	}
	if err := match.check(draft); err != nil {
		return nil, err
	}
	return draft, nil
}

func (s *publishingService) GetDraftSyncedDefinition(
	ctx context.Context, orgID, portalHandle, proxyHandle string,
) (json.RawMessage, error) {
	draft, err := s.row(ctx, orgID, portalHandle, proxyHandle, true)
	if err != nil {
		return nil, err
	}
	return syncedDefinition(draft), nil
}

// ReplaceDraftSyncedDefinition records the MCP proxy's whole definition the draft was
// just synced with. It may be empty (a proxy that offers nothing).
func (s *publishingService) ReplaceDraftSyncedDefinition(
	ctx context.Context, orgID, portalHandle, proxyHandle string, definition []byte, match ListingMatch,
) (time.Time, error) {
	normalized, _, err := normalizeDefinition(definition, false)
	if err != nil {
		return time.Time{}, err
	}
	return s.changeDraft(ctx, orgID, portalHandle, proxyHandle, match,
		func(d *Publication) { d.SyncedDefinition = &normalized })
}

func (s *publishingService) GetPublicationSyncedDefinition(
	ctx context.Context, orgID, portalHandle, proxyHandle string,
) (json.RawMessage, error) {
	live, err := s.row(ctx, orgID, portalHandle, proxyHandle, false)
	if err != nil {
		return nil, err
	}
	return syncedDefinition(live), nil
}

// syncedDefinition is what the listing was last synced with; a listing saved before that
// was recorded falls back to its own definition.
func syncedDefinition(p *Publication) json.RawMessage {
	if p.SyncedDefinition != nil {
		return json.RawMessage(*p.SyncedDefinition)
	}
	if p.Definition != nil {
		return json.RawMessage(*p.Definition)
	}
	return json.RawMessage(`{"tools":[],"resources":[],"prompts":[]}`)
}

func (s *publishingService) GetPublication(ctx context.Context, orgID, portalHandle, proxyHandle string) (*Listing, error) {
	portal, proxy, err := s.load(ctx, orgID, portalHandle, proxyHandle)
	if err != nil {
		return nil, err
	}
	live, err := s.get(ctx, orgID, proxy.itemID, portal.ID, false)
	if err != nil {
		return nil, err
	}
	return s.view(ctx, portal, proxy.Handle, live)
}

func (s *publishingService) GetPublicationDefinition(
	ctx context.Context, orgID, portalHandle, proxyHandle string,
) (json.RawMessage, error) {
	live, err := s.row(ctx, orgID, portalHandle, proxyHandle, false)
	if err != nil {
		return nil, err
	}
	return definitionOrNotFound(live.Definition)
}

// livePlans returns the plans the live listing offers, and whether there is one.
func (s *publishingService) livePlans(
	ctx context.Context, orgID string, itemID, portalID uuid.UUID,
) ([]string, bool, error) {
	live, err := s.publications.Get(ctx, orgID, itemID, portalID, false)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return nil, false, nil
	case err != nil:
		return nil, false, fmt.Errorf("failed to read the published listing: %w", err)
	}
	return live.SubscriptionPlans, true, nil
}

func (s *publishingService) Publish(
	ctx context.Context, orgID, portalHandle, proxyHandle string, match ListingMatch,
) (*Listing, bool, error) {
	portal, proxy, err := s.load(ctx, orgID, portalHandle, proxyHandle)
	if err != nil {
		return nil, false, err
	}
	draft, err := s.matchedDraft(ctx, orgID, proxy.itemID, portal.ID, match)
	if err != nil {
		return nil, false, err
	}
	if draft.Definition == nil {
		return nil, false, fmt.Errorf("%w: the draft has no tools, resources or prompts; set its definition first", ErrDefinitionInvalid)
	}
	definition, _, err := NormalizeMCPDefinition([]byte(*draft.Definition))
	if err != nil {
		return nil, false, err
	}
	archive, err := s.contentArchive(ctx, orgID, draft)
	if err != nil {
		return nil, false, err
	}
	livePlans, _, err := s.livePlans(ctx, orgID, proxy.itemID, portal.ID)
	if err != nil {
		return nil, false, err
	}
	plans, err := s.publishPlans(ctx, orgID, proxy.SubscriptionPlans, livePlans, draft.SubscriptionPlans)
	if err != nil {
		return nil, false, err
	}
	target, err := s.target(ctx, orgID, portal)
	if err != nil {
		return nil, false, err
	}
	listing := portalListing(draft, StatusPublished)
	listing.Definition = []byte(definition)
	// Only the portal calls share the deadline: what they did is recorded after it, and
	// after the caller has gone (recordContext).
	pctx, cancel := context.WithTimeout(ctx, portalOperationTimeout)
	defer cancel()
	exists, err := s.client.Exists(pctx, target, portalclient.MCPServer, listing.Handle)
	if err != nil {
		return nil, false, s.portalError(ctx, orgID, portal, "check the listing", err)
	}
	listing.Labels = clearedLabels(listing.Labels, exists)
	// The portal must have the plans before a listing can name them (Platform API's order).
	createdPlans, err := s.syncPlans(pctx, orgID, portal, target, plans)
	if err != nil {
		return nil, false, err
	}
	// As Platform API: a listing with this handle is updated, whoever made it, so a
	// publish whose reply was lost (or not recorded here) heals on the next one.
	if exists {
		err = s.client.Update(pctx, target, portalclient.MCPServer, listing)
	} else {
		err = s.client.Create(pctx, target, portalclient.MCPServer, listing)
	}
	if err != nil {
		s.undoPlans(ctx, orgID, portal, target, createdPlans)
		return nil, false, s.portalError(ctx, orgID, portal, "push the listing", err)
	}
	// The content goes after the listing it belongs to, every time: an empty
	// archive clears what an earlier publish sent.
	if err := s.client.PutContent(pctx, target, portalclient.MCPServer, listing.Handle, archive); err != nil {
		return nil, false, s.portalError(ctx, orgID, portal, "push the listing's content", err)
	}
	actor := valueOrEmpty(callerID(ctx))
	rctx, recorded := recordContext(ctx)
	defer recorded()
	promoted, created, err := s.publications.Promote(rctx, orgID, draft.ID, draft.UpdatedAt, actor)
	if err != nil {
		if errors.Is(err, ErrDraftChanged) || errors.Is(err, ErrDraftNotFound) {
			if s.proxyGone(rctx, orgID, proxy) {
				return nil, false, ErrMCPProxyNotFound
			}
			return nil, false, err
		}
		return nil, false, fmt.Errorf("failed to record the published listing: %w", err)
	}
	s.logger.InfoContext(ctx, "MCP proxy published to API portal", "orgID", orgID, "portal", portal.Handle, "proxy", proxy.Handle, "first", created)
	return s.recordedView(ctx, portal, proxy.Handle, promoted), created, nil
}

func (s *publishingService) Unpublish(
	ctx context.Context, orgID, portalHandle, proxyHandle string, match ListingMatch,
) error {
	portal, proxy, err := s.load(ctx, orgID, portalHandle, proxyHandle)
	if err != nil {
		return err
	}
	live, err := s.get(ctx, orgID, proxy.itemID, portal.ID, false)
	if errors.Is(err, ErrNotPublished) {
		return fmt.Errorf("%w: the MCP proxy is not published to this API portal", ErrStateConflict)
	}
	if err != nil {
		return err
	}
	if err := match.check(live); err != nil {
		return err
	}
	target, err := s.target(ctx, orgID, portal)
	if err != nil {
		return err
	}
	// Only the portal calls share the deadline: what they did is recorded after it, and
	// after the caller has gone (recordContext).
	pctx, cancel := context.WithTimeout(ctx, portalOperationTimeout)
	defer cancel()
	if err := s.client.Delete(pctx, target, portalclient.MCPServer, live.PortalRef); err != nil {
		return s.portalError(ctx, orgID, portal, "remove the listing", err)
	}
	rctx, recorded := recordContext(ctx)
	defer recorded()
	if err := s.publications.Demote(rctx, orgID, live.ID, valueOrEmpty(callerID(ctx))); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if s.proxyGone(rctx, orgID, proxy) {
				return ErrMCPProxyNotFound
			}
			return fmt.Errorf("%w: the MCP proxy was already unpublished by another request", ErrStateConflict)
		}
		return fmt.Errorf("failed to record the removed listing: %w", err)
	}
	s.logger.InfoContext(ctx, "MCP proxy unpublished from API portal", "orgID", orgID, "portal", portal.Handle, "proxy", proxy.Handle)
	return nil
}

func (s *publishingService) ListForProxy(ctx context.Context, orgID, proxyHandle string) ([]ListingSummary, string, error) {
	if err := checkText(proxyHandle); err != nil {
		return nil, "", err
	}
	proxy, err := s.describe(ctx, orgID, proxyHandle)
	if err != nil && !errors.Is(err, ErrMCPProxyNotDeployed) {
		return nil, "", err
	}
	gatewayURL := ""
	if err == nil {
		gatewayURL = proxy.URL
	}
	rows, err := s.publications.ListByItem(ctx, orgID, proxy.itemID)
	if err != nil {
		return nil, "", fmt.Errorf("failed to list the MCP proxy's listings: %w", err)
	}
	return summarize(rows, mcpListingViewURL), gatewayURL, nil
}

// summarize groups an item's listings by portal, in the order the rows come:
// at most one draft and one live listing per portal.
func summarize(rows []PublicationWithPortal, viewURL func(*Portal, string) string) []ListingSummary {
	byPortal := map[uuid.UUID]*ListingSummary{}
	order := []uuid.UUID{}
	for i := range rows {
		row := &rows[i]
		summary, ok := byPortal[row.Portal.ID]
		if !ok {
			portal := row.Portal
			summary = &ListingSummary{Portal: &portal}
			byPortal[portal.ID] = summary
			order = append(order, portal.ID)
		}
		pub := row.Publication
		if pub.IsDraft {
			summary.Draft = &pub
		} else {
			summary.Live = &pub
			summary.ViewURL = viewURL(summary.Portal, pub.PortalRef)
		}
	}
	out := make([]ListingSummary, 0, len(order))
	for _, id := range order {
		out = append(out, *byPortal[id])
	}
	return out
}

// RemoveProxyListings removes every draft and listing record of a deleted proxy, as
// Platform API does when an API goes; the portals are not called. It handles an event
// delivered at least once: removing none is not an error, and a failure is retried.
func (s *publishingService) RemoveProxyListings(ctx context.Context, orgID, proxyID string) error {
	id, err := uuid.Parse(proxyID)
	if err != nil {
		return fmt.Errorf("the deleted MCP proxy has an unexpected id %q: %w", proxyID, err)
	}
	if err := s.publications.DeleteByItem(ctx, orgID, id); err != nil {
		return fmt.Errorf("failed to remove the API portal listings of deleted MCP proxy %s: %w", proxyID, err)
	}
	return nil
}

// describe reads an organization MCP proxy from the catalog. A proxy that is
// not deployed comes back with ErrMCPProxyNotDeployed, no URL, and its stored
// tools, resources and prompts.
func (s *publishingService) describe(ctx context.Context, orgID, handle string) (*mcpProxy, error) {
	catalog, ok := s.catalog()
	if !ok {
		return nil, ErrCatalogUnavailable
	}
	p, err := catalog.Describe(ctx, orgID, handle)
	switch {
	case errors.Is(err, mcpcatalogv1.ErrNotFound):
		return nil, ErrMCPProxyNotFound
	case errors.Is(err, mcpcatalogv1.ErrProjectOwned):
		return nil, fmt.Errorf("%w: only organization-level MCP proxies can be published to an API portal", httpx.ErrInvalidInput)
	case err != nil && !errors.Is(err, mcpcatalogv1.ErrNotDeployed):
		return nil, fmt.Errorf("failed to read the MCP proxy: %w", err)
	}
	if p == nil {
		return nil, ErrMCPProxyNotFound
	}
	id, perr := uuid.Parse(p.ID)
	if perr != nil {
		return nil, fmt.Errorf("the MCP proxy has an unexpected id %q: %w", p.ID, perr)
	}
	out := &mcpProxy{Proxy: p, itemID: id}
	if err != nil {
		return out, ErrMCPProxyNotDeployed
	}
	return out, nil
}

// load resolves the organization MCP proxy and then the portal a call is about, in
// Platform API's order. As there, the portal's status is not checked: a portal
// that can't be reached fails the call to it.
func (s *publishingService) load(
	ctx context.Context, orgID, portalHandle, proxyHandle string,
) (*Portal, *mcpProxy, error) {
	if err := checkText(portalHandle, proxyHandle); err != nil {
		return nil, nil, err
	}
	proxy, err := s.describe(ctx, orgID, proxyHandle)
	// Every operation works whatever the proxy's deployment, as on the API
	// Control Plane: a proxy not deployed has no gateway URL, so its listing
	// shows the production URL set on it, or none.
	if err != nil && (!errors.Is(err, ErrMCPProxyNotDeployed) || proxy == nil) {
		return nil, nil, err
	}
	portal, err := s.portals.GetByHandle(ctx, orgID, portalHandle)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrPortalNotFound
		}
		return nil, nil, fmt.Errorf("failed to get API portal: %w", err)
	}
	// Every change records what it acted on once both are found, refused ones too; reads
	// record nothing.
	auditListing(ctx, KindMCPProxy, proxy.itemID, proxy.Handle, portal)
	return portal, proxy, nil
}

func (s *publishingService) get(ctx context.Context, orgID string, artifactID, portalID uuid.UUID, draft bool) (*Publication, error) {
	p, err := s.publications.Get(ctx, orgID, artifactID, portalID, draft)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if draft {
				return nil, ErrDraftNotFound
			}
			return nil, ErrNotPublished
		}
		return nil, fmt.Errorf("failed to read the listing: %w", err)
	}
	return p, nil
}

// row reads a listing's own record, without the reads a full view makes, for the
// routes that return only its definition.
func (s *publishingService) row(ctx context.Context, orgID, portalHandle, proxyHandle string, draft bool) (*Publication, error) {
	portal, proxy, err := s.load(ctx, orgID, portalHandle, proxyHandle)
	if err != nil {
		return nil, err
	}
	return s.get(ctx, orgID, proxy.itemID, portal.ID, draft)
}

func (s *publishingService) view(ctx context.Context, portal *Portal, proxyHandle string, p *Publication) (*Listing, error) {
	out := &Listing{Publication: p, Portal: portal, ProxyHandle: proxyHandle}
	if p.Definition != nil {
		if _, counts, err := NormalizeMCPDefinition([]byte(*p.Definition)); err == nil {
			out.Counts = counts
		}
	}
	if !p.IsDraft {
		out.ViewURL = mcpListingViewURL(portal, p.PortalRef)
	}
	// Until the plan names and content are read, they are unknown (Partial), not absent.
	out.Partial = true
	for _, h := range p.SubscriptionPlans {
		out.Plans = append(out.Plans, PlanRef{Handle: h})
	}
	plans, err := s.planRefs(ctx, p.OrgID, p.SubscriptionPlans)
	if err != nil {
		return out, err
	}
	out.Plans = plans
	if out.HasThumbnail, out.HasLandingPage, err = s.contentFlags(ctx, p); err != nil {
		return out, err
	}
	out.Partial = false
	return out, nil
}

// contentFlags says whether a listing has a thumbnail and a landing page.
func (s *publishingService) contentFlags(ctx context.Context, p *Publication) (thumbnail, landingPage bool, err error) {
	kinds, err := s.publications.ContentKinds(ctx, p.OrgID, p.ID)
	if err != nil {
		return false, false, fmt.Errorf("failed to read the listing's content: %w", err)
	}
	for _, kind := range kinds {
		switch kind {
		case ContentThumbnail:
			thumbnail = true
		case ContentLandingPage:
			landingPage = true
		}
	}
	return thumbnail, landingPage, nil
}

// portalError logs a failed portal call with its detail and returns the error
// the caller sees. The portal's free text never reaches the caller.
func (s *publishingService) portalError(ctx context.Context, orgID string, portal *Portal, what string, err error) error {
	var portalErr *portalclient.Error
	if !errors.As(err, &portalErr) {
		return fmt.Errorf("failed to %s on the API portal: %w", what, err)
	}
	s.logger.WarnContext(ctx, "API portal call failed", "orgID", orgID, "portal", portal.Handle, "operation", what,
		"failure", portalErr.Failure, "status", portalErr.StatusCode, "code", portalErr.Code, "error", err)
	switch portalErr.Failure {
	case portalclient.FailureRejected:
		reason := portalConflictReasons[portalErr.Code]
		if reason == "" {
			reason = fmt.Sprintf("the portal answered %d", portalErr.StatusCode)
		}
		return fmt.Errorf("%w: %s", ErrPortalRejected, reason)
	case portalclient.FailureUnauthorized:
		return fmt.Errorf("%w: it refused the portal access key", ErrPortalUnavailable)
	case portalclient.FailureTLS:
		return fmt.Errorf("%w: its TLS certificate is not trusted", ErrPortalUnavailable)
	default:
		return fmt.Errorf("%w: it could not be reached or did not answer as expected", ErrPortalUnavailable)
	}
}

// portalConflictReasons maps the portal's error codes to what the caller must
// resolve first, as Platform API does.
var portalConflictReasons = map[string]string{
	"ERR_SUB_EXIST":       "remove its active subscriptions first",
	"ERR_KEY_EXIST":       "remove its active API keys first",
	"ERR_PLAN_SUB_EXIST":  "end the subscriptions to its plans first",
	"ERR_BILLING_CATALOG": "make sure its paid plans can be created with the billing provider first",
}

// mcpListingViewURL is the listing's page on the portal.
func mcpListingViewURL(portal *Portal, ref string) string {
	return portal.LinkBase() + viewPathMCP + url.PathEscape(ref)
}

// definitionOrNotFound is a listing's definition; one it has none of is not found, as on Platform API.
func definitionOrNotFound(def *string) (json.RawMessage, error) {
	if def == nil {
		return nil, fmt.Errorf("%w: the listing has no definition", ErrContentNotFound)
	}
	return json.RawMessage(*def), nil
}

// NormalizeMCPDefinition checks a listing definition and returns it in the shape
// the portal reads: an object with tools, resources and prompts lists, each
// entry an object with a non-empty name. Other top-level keys are dropped. It
// needs at least one entry.
func NormalizeMCPDefinition(raw []byte) (string, DefinitionCounts, error) {
	return normalizeDefinition(raw, true)
}

// normalizeDefinition is NormalizeMCPDefinition; needEntry says whether an empty
// definition is refused.
func normalizeDefinition(raw []byte, needEntry bool) (string, DefinitionCounts, error) {
	if len(raw) > MaxDefinitionBytes {
		return "", DefinitionCounts{}, ErrDefinitionTooLarge
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return "", DefinitionCounts{}, fmt.Errorf("%w: it must be a JSON object with tools, resources and prompts lists",
			ErrDefinitionInvalid)
	}
	out := map[string][]map[string]any{}
	total := 0
	for _, kind := range []string{"tools", "resources", "prompts"} {
		items := []map[string]any{}
		if rawItems, ok := doc[kind]; ok && string(rawItems) != "null" {
			var list []json.RawMessage
			if err := json.Unmarshal(rawItems, &list); err != nil {
				return "", DefinitionCounts{}, fmt.Errorf("%w: %s must be a list", ErrDefinitionInvalid, kind)
			}
			for i, rawItem := range list {
				// Numbers stay as written: as float64, a large one in a tool's schema would change.
				var item map[string]any
				dec := json.NewDecoder(bytes.NewReader(rawItem))
				dec.UseNumber()
				if err := dec.Decode(&item); err != nil || item == nil {
					return "", DefinitionCounts{}, fmt.Errorf("%w: entry %d of %s must be an object", ErrDefinitionInvalid, i+1, kind)
				}
				name, _ := item["name"].(string)
				if strings.TrimSpace(name) == "" {
					return "", DefinitionCounts{}, fmt.Errorf("%w: entry %d of %s must have a name", ErrDefinitionInvalid, i+1, kind)
				}
				items = append(items, item)
			}
		}
		out[kind] = items
		total += len(items)
	}
	if total == 0 && needEntry {
		return "", DefinitionCounts{}, fmt.Errorf("%w: it must list at least one tool, resource or prompt", ErrDefinitionInvalid)
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return "", DefinitionCounts{}, fmt.Errorf("failed to encode the definition: %w", err)
	}
	if len(encoded) > MaxDefinitionBytes {
		return "", DefinitionCounts{}, ErrDefinitionTooLarge
	}
	return string(encoded), DefinitionCounts{Tools: len(out["tools"]), Resources: len(out["resources"]), Prompts: len(out["prompts"])}, nil
}

const (
	// cleanupTimeout bounds a cleanup call that runs after its request may be gone. With
	// portalOperationTimeout it stays below the server's write timeout, so the caller is answered.
	cleanupTimeout = 15 * time.Second
	// recordTimeout bounds recording what the portal calls did.
	recordTimeout = 10 * time.Second
)

// recordContext is for recording what the portal calls did: it outlives the request, so a
// caller who disconnects doesn't leave the portal and the records apart.
func recordContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
}

// proxyGone reports whether the MCP proxy was deleted, or replaced by one with its handle,
// since it was read. When that can't be read it is taken to be there.
func (s *publishingService) proxyGone(ctx context.Context, orgID string, proxy *mcpProxy) bool {
	gone, _ := s.proxyDeleted(ctx, orgID, proxy)
	return gone
}

// proxyDeleted is proxyGone with the read's error, when it couldn't tell.
func (s *publishingService) proxyDeleted(ctx context.Context, orgID string, proxy *mcpProxy) (bool, error) {
	now, err := s.describe(ctx, orgID, proxy.Handle)
	switch {
	case errors.Is(err, ErrMCPProxyNotFound):
		return true, nil
	case now != nil:
		return now.itemID != proxy.itemID, nil
	case err != nil:
		return false, err
	}
	return false, nil
}

// defaultView is the portal's default view, by its handle.
const defaultView = "default"

// target reads the portal's key for a call to it. An edit writes the portal's URL and key
// in one transaction, but the portal was read before the key here, so it is read again: if it
// changed in between, the call is refused rather than send the new key to the old URL (as
// the connection check does, which reads again instead).
func (s *publishingService) target(ctx context.Context, orgID string, portal *Portal) (portalclient.Target, error) {
	target, err := s.credentials.Target(ctx, portal)
	if err != nil {
		return portalclient.Target{}, err
	}
	again, err := s.portals.GetByHandle(ctx, orgID, portal.Handle)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return portalclient.Target{}, ErrPortalNotFound
	}
	if err != nil {
		return portalclient.Target{}, fmt.Errorf("failed to get API portal: %w", err)
	}
	if again.ID != portal.ID || !again.UpdatedAt.Equal(portal.UpdatedAt) {
		return portalclient.Target{}, fmt.Errorf("%w: the API portal changed during the request; try again", httpx.ErrConflict)
	}
	return target, nil
}

// clearedLabels is what to send for a draft's labels. The portal puts a new listing without
// labels under its default label, but keeps an existing listing's labels when none are sent;
// so a listing the portal already has (exists, its own answer, which also covers a first
// publish whose record was never written) is sent the default label to clear its others.
func clearedLabels(labels []string, exists bool) []string {
	if len(labels) > 0 || !exists {
		return labels
	}
	return []string{defaultView}
}

// auditListing names, on the request's audit record, what a change to a listing acted
// on: the MCP proxy or agent, and the portal.
func auditListing(ctx context.Context, kind string, itemID uuid.UUID, name string, portal *Portal) {
	modkit.AuditResource(ctx, kind, itemID.String(), name)
	modkit.AuditDetail(ctx, "portal", portal.Handle)
}
