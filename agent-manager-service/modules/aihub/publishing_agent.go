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
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/agentcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

const (
	viewPathAgent = "/views/default/agent/"
	// maxAgentHandle is the portal's limit on a listing's handle.
	maxAgentHandle = 255
)

// The states of what a new agent listing starts from (AgentSource.Status).
const (
	// AgentCardReady means the agent's Agent Card can be listed.
	AgentCardReady = "READY"
	// AgentCardNotReady means the card is being fetched: through the gateway when it serves the
	// agent, else from the agent's registered card URL.
	AgentCardNotReady = "NOT_READY"
	// AgentCardFailed means fetching the card failed for good: the card URL or the agent needs fixing.
	AgentCardFailed = "FAILED"
	// AgentNotExposed means the gateway doesn't serve the agent and it has no card URL registered.
	AgentNotExposed = "NOT_EXPOSED"
)

// AgentRef names an agent: agent names are unique within a project.
type AgentRef struct {
	Project string
	Name    string
}

// AgentCatalogLookup finds the module that describes A2A agents (agent.catalog/v1,
// provided by the AI Gateway). It is looked up on every call: the provider may be off.
type AgentCatalogLookup func() (agentcatalogv1.Catalog, bool)

// AgentCardSkill is a skill an Agent Card lists.
type AgentCardSkill struct {
	ID          string
	Name        string
	Description string
}

// AgentCardInfo is what a listing's Agent Card offers.
type AgentCardInfo struct {
	Name        string
	Version     string
	Description string
	Skills      []AgentCardSkill
}

// AgentListing is a draft or live listing of an A2A agent on a portal.
type AgentListing struct {
	Publication *Publication
	Portal      *Portal
	Agent       AgentRef
	Card        AgentCardInfo
	// ViewURL is the listing's page on the portal; set for a live listing.
	ViewURL        string
	HasThumbnail   bool
	HasLandingPage bool
	// Partial is set when the content couldn't be read after a change that succeeded:
	// it is unknown, not absent.
	Partial bool
}

// AgentSource is what a new listing of an agent starts from: the agent as A2A
// clients reach it now. The publish page offers it; the server stores only what
// the page sends, as on the API Control Plane.
type AgentSource struct {
	// Status is AgentCardReady, AgentCardNotReady, AgentCardFailed or AgentNotExposed.
	Status string
	// Direct is true when the gateway doesn't serve the agent: URL, CardURL and Card are its own.
	Direct  bool
	URL     string
	CardURL string
	// Card is the Agent Card; set only when Status is AgentCardReady.
	Card json.RawMessage
}

// AgentPublishingService publishes A2A agents to API portals, as PublishingService does MCP
// proxies: a listing is drafted, then published; a live listing can be deprecated or taken down
// again. The portal gets a kind: Agent document and the Agent Card the draft holds.
type AgentPublishingService interface {
	GetDraft(ctx context.Context, orgID, portalHandle string, agent AgentRef) (*AgentListing, error)
	SaveDraft(ctx context.Context, orgID, portalHandle string, agent AgentRef, in DraftInput) (*AgentListing, error)
	GetDraftCard(ctx context.Context, orgID, portalHandle string, agent AgentRef) (json.RawMessage, error)
	// ReplaceDraftCard sets the Agent Card the draft lists, and returns the draft's new revision.
	ReplaceDraftCard(
		ctx context.Context, orgID, portalHandle string, agent AgentRef, card []byte, match ListingMatch,
	) (time.Time, error)
	GetPublication(ctx context.Context, orgID, portalHandle string, agent AgentRef) (*AgentListing, error)
	GetPublicationCard(ctx context.Context, orgID, portalHandle string, agent AgentRef) (json.RawMessage, error)
	// Publish pushes the draft to the portal and makes it the live listing. It reports whether this
	// is the first publish from here (a listing the portal already had under the handle is updated
	// either way).
	Publish(ctx context.Context, orgID, portalHandle string, agent AgentRef, match ListingMatch) (*AgentListing, bool, error)
	Unpublish(ctx context.Context, orgID, portalHandle string, agent AgentRef, match ListingMatch) error
	Deprecate(ctx context.Context, orgID, portalHandle string, agent AgentRef, match ListingMatch) (*AgentListing, error)
	GetDraftContent(ctx context.Context, orgID, portalHandle string, agent AgentRef, kind string) (*Content, error)
	GetPublicationContent(ctx context.Context, orgID, portalHandle string, agent AgentRef, kind string) (*Content, error)
	SaveDraftThumbnail(
		ctx context.Context, orgID, portalHandle string, agent AgentRef, fileName string, data []byte, match ListingMatch,
	) (time.Time, error)
	SaveDraftLandingPage(
		ctx context.Context, orgID, portalHandle string, agent AgentRef, markdown []byte, match ListingMatch,
	) (time.Time, error)
	DeleteDraftContent(
		ctx context.Context, orgID, portalHandle string, agent AgentRef, kind string, match ListingMatch,
	) (time.Time, error)
	// ListForAgent returns the agent's listings, and what a new listing starts from.
	ListForAgent(ctx context.Context, orgID string, agent AgentRef) ([]ListingSummary, *AgentSource, error)
}

type agentPublishingService struct {
	// The MCP publishing service holds the repositories, the portal client and the helpers
	// both kinds share.
	*publishingService
	agents AgentCatalogLookup
}

// describedAgent is an agent as the catalog describes it, with its id parsed and the state
// of its card.
type describedAgent struct {
	*agentcatalogv1.Agent
	itemID uuid.UUID
	status string
}

// NewAgentPublishingService creates the AgentPublishingService.
func NewAgentPublishingService(
	portals PortalRepository,
	publications PublicationRepository,
	agents AgentCatalogLookup,
	credentials Credentials,
	client portalclient.Client,
	logger *slog.Logger,
) AgentPublishingService {
	return &agentPublishingService{
		publishingService: &publishingService{
			portals: portals, publications: publications, credentials: credentials, client: client, logger: logger,
		},
		agents: agents,
	}
}

func (s *agentPublishingService) GetDraft(ctx context.Context, orgID, portalHandle string, ref AgentRef) (*AgentListing, error) {
	portal, agent, err := s.loadAgent(ctx, orgID, portalHandle, ref)
	if err != nil {
		return nil, err
	}
	draft, err := s.get(ctx, orgID, agent.itemID, portal.ID, true)
	if err != nil {
		return nil, err
	}
	return s.agentView(ctx, portal, agent, draft)
}

func (s *agentPublishingService) SaveDraft(
	ctx context.Context, orgID, portalHandle string, ref AgentRef, in DraftInput,
) (*AgentListing, error) {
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
	if err := checkAgentDetails(details); err != nil {
		return nil, err
	}
	portal, agent, err := s.loadAgent(ctx, orgID, portalHandle, ref)
	if err != nil {
		return nil, err
	}
	endpoint := agent.URL
	if utf8.RuneCountInString(endpoint) > maxGatewayURL {
		return nil, fmt.Errorf("%w: the agent's URL is too long to list", httpx.ErrInvalidInput)
	}
	existing, err := s.publications.Get(ctx, orgID, agent.itemID, portal.ID, true)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("failed to read the draft listing: %w", err)
	}
	if in.Match.isSet() {
		base := existing
		if base == nil {
			// Without a draft, the change starts from the published listing.
			base, err = s.publications.Get(ctx, orgID, agent.itemID, portal.ID, false)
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
	if existing == nil {
		handle, herr := s.newAgentHandle(ctx, orgID, portal, agent)
		if herr != nil {
			return nil, herr
		}
		// A new draft holds only what the caller sent, as for MCP proxies: the publish page
		// fills in the agent's URLs and its Agent Card, which publishing needs.
		draft := &Publication{
			OrgID:       orgID,
			PortalID:    portal.ID,
			ItemID:      agent.itemID,
			Kind:        KindAgent,
			IsDraft:     true,
			PortalRef:   handle,
			DisplayName: displayName,
			Version:     version,
			Description: desc,
			EndpointURL: endpoint,
			CreatedBy:   actor,
			UpdatedBy:   actor,
		}
		details.applyTo(draft)
		if err := s.publications.CreateDraft(ctx, draft, in.Match); err != nil {
			err = in.Match.conflict(err)
			if errors.Is(err, ErrListingChanged) || errors.Is(err, httpx.ErrConflict) {
				return nil, err
			}
			return nil, fmt.Errorf("failed to save the draft listing: %w", err)
		}
		// The agent may have been deleted since it was read, and its listings removed before
		// this one was saved: nothing would remove it later. When that can't be told, this
		// draft is removed too and the save fails, so the caller retries.
		rctx, recorded := recordContext(ctx)
		defer recorded()
		gone, err := s.agentDeleted(rctx, orgID, agent)
		switch {
		case err != nil:
			dctx, removed := recordContext(ctx)
			defer removed()
			if derr := s.publications.DeleteDraft(dctx, orgID, draft.ID, draft.UpdatedAt); derr != nil {
				return nil, fmt.Errorf("failed to remove a draft whose agent can't be read: %w", errors.Join(err, derr))
			}
			return nil, err
		case gone:
			if err := s.publications.DeleteByItem(rctx, orgID, agent.itemID); err != nil {
				return nil, fmt.Errorf("failed to remove the draft of a deleted agent: %w", err)
			}
			return nil, ErrAgentNotFound
		}
		return s.recordedAgentView(ctx, portal, agent, draft), nil
	}
	readAt := existing.UpdatedAt
	// A first draft whose handle another agent's listing has since published under (two first
	// drafts saved at once) takes a free one now, so it can be published.
	if taken, err := s.publications.LiveRefTakenByOther(ctx, orgID, portal.ID, KindAgent, existing.PortalRef, agent.itemID); err != nil {
		return nil, fmt.Errorf("failed to check the portal handle: %w", err)
	} else if taken {
		if existing.PortalRef, err = s.newAgentHandle(ctx, orgID, portal, agent); err != nil {
			return nil, err
		}
	}
	existing.DisplayName, existing.Version, existing.Description = displayName, version, desc
	existing.EndpointURL, existing.UpdatedBy = endpoint, actor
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
	return s.recordedAgentView(ctx, portal, agent, existing), nil
}

func (s *agentPublishingService) GetDraftCard(ctx context.Context, orgID, portalHandle string, ref AgentRef) (json.RawMessage, error) {
	draft, err := s.agentRow(ctx, orgID, portalHandle, ref, true)
	if err != nil {
		return nil, err
	}
	return cardOrNotFound(draft.Definition)
}

func (s *agentPublishingService) ReplaceDraftCard(
	ctx context.Context, orgID, portalHandle string, ref AgentRef, card []byte, match ListingMatch,
) (time.Time, error) {
	normalized, err := normalizeAgentCard(card)
	if err != nil {
		return time.Time{}, err
	}
	portal, agent, err := s.loadAgent(ctx, orgID, portalHandle, ref)
	if err != nil {
		return time.Time{}, err
	}
	return s.changeItemDraft(ctx, orgID, agent.itemID, portal.ID, match, func(d *Publication) { d.Definition = &normalized })
}

func (s *agentPublishingService) GetPublication(ctx context.Context, orgID, portalHandle string, ref AgentRef) (*AgentListing, error) {
	portal, agent, err := s.loadAgent(ctx, orgID, portalHandle, ref)
	if err != nil {
		return nil, err
	}
	live, err := s.get(ctx, orgID, agent.itemID, portal.ID, false)
	if err != nil {
		return nil, err
	}
	return s.agentView(ctx, portal, agent, live)
}

func (s *agentPublishingService) GetPublicationCard(
	ctx context.Context, orgID, portalHandle string, ref AgentRef,
) (json.RawMessage, error) {
	live, err := s.agentRow(ctx, orgID, portalHandle, ref, false)
	if err != nil {
		return nil, err
	}
	return cardOrNotFound(live.Definition)
}

func (s *agentPublishingService) Publish(
	ctx context.Context, orgID, portalHandle string, ref AgentRef, match ListingMatch,
) (*AgentListing, bool, error) {
	portal, agent, err := s.loadAgent(ctx, orgID, portalHandle, ref)
	if err != nil {
		return nil, false, err
	}
	draft, err := s.matchedDraft(ctx, orgID, agent.itemID, portal.ID, match)
	if err != nil {
		return nil, false, err
	}
	if draft.Definition == nil {
		return nil, false, fmt.Errorf("%w: the draft has no Agent Card; set it first", ErrDefinitionInvalid)
	}
	card, err := normalizeAgentCard([]byte(*draft.Definition))
	if err != nil {
		return nil, false, err
	}
	// The portal lists an A2A agent only with the endpoint developers call.
	if productionURL(draft) == "" {
		return nil, false, fmt.Errorf("%w: the draft has no production URL; set the agent's A2A endpoint first", httpx.ErrInvalidInput)
	}
	// Two first drafts saved at once can take the same handle; publishing would then update the
	// other agent's listing.
	taken, err := s.publications.LiveRefTakenByOther(ctx, orgID, portal.ID, KindAgent, draft.PortalRef, agent.itemID)
	if err != nil {
		return nil, false, fmt.Errorf("failed to check the portal handle: %w", err)
	}
	if taken {
		return nil, false, ErrListingHandleTaken
	}
	archive, err := s.contentArchive(ctx, orgID, draft)
	if err != nil {
		return nil, false, err
	}
	target, err := s.target(ctx, orgID, portal)
	if err != nil {
		return nil, false, err
	}
	listing := agentPortalListing(draft, StatusPublished)
	listing.Card = []byte(card)
	// Only the portal calls share the deadline: what they did is recorded after it, and after
	// the caller has gone (recordContext).
	pctx, cancel := context.WithTimeout(ctx, portalOperationTimeout)
	defer cancel()
	exists, err := s.client.Exists(pctx, target, portalclient.Agent, listing.Handle)
	if err != nil {
		return nil, false, s.agentPortalError(ctx, orgID, portal, "check the listing", err, true)
	}
	listing.Labels = clearedLabels(listing.Labels, exists)
	// As Platform API: a listing with this handle is updated, whoever made it, so a publish
	// whose reply was lost (or not recorded here) heals on the next one.
	if exists {
		err = s.client.UpdateAgent(pctx, target, listing)
	} else {
		err = s.client.CreateAgent(pctx, target, listing)
	}
	if err != nil {
		return nil, false, s.agentPortalError(ctx, orgID, portal, "push the listing", err, true)
	}
	// The content goes after the listing it belongs to, every time: an empty archive clears
	// what an earlier publish sent.
	if err := s.client.PutContent(pctx, target, portalclient.Agent, listing.Handle, archive); err != nil {
		return nil, false, s.agentPortalError(ctx, orgID, portal, "push the listing's content", err, false)
	}
	actor := valueOrEmpty(callerID(ctx))
	rctx, recorded := recordContext(ctx)
	defer recorded()
	promoted, created, err := s.publications.Promote(rctx, orgID, draft.ID, draft.UpdatedAt, actor)
	if err != nil {
		if errors.Is(err, ErrDraftChanged) || errors.Is(err, ErrDraftNotFound) {
			if s.agentGone(rctx, orgID, agent) {
				return nil, false, ErrAgentNotFound
			}
			return nil, false, err
		}
		return nil, false, fmt.Errorf("failed to record the published listing: %w", err)
	}
	s.logger.InfoContext(ctx, "Agent published to API portal", "orgID", orgID, "portal", portal.Handle,
		"project", agent.ProjectName, "agent", agent.Name, "first", created)
	return s.recordedAgentView(ctx, portal, agent, promoted), created, nil
}

func (s *agentPublishingService) Unpublish(
	ctx context.Context, orgID, portalHandle string, ref AgentRef, match ListingMatch,
) error {
	portal, agent, err := s.loadAgent(ctx, orgID, portalHandle, ref)
	if err != nil {
		return err
	}
	live, err := s.get(ctx, orgID, agent.itemID, portal.ID, false)
	if errors.Is(err, ErrNotPublished) {
		return fmt.Errorf("%w: the agent is not published to this API portal", ErrStateConflict)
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
	pctx, cancel := context.WithTimeout(ctx, portalOperationTimeout)
	defer cancel()
	// The client takes a 404 on delete as done, which a portal with agents off also answers; the
	// listing would stay there, hidden, and show again once agents are back on.
	if serves, err := s.client.Serves(pctx, target, portalclient.Agent); err != nil {
		return s.agentPortalError(ctx, orgID, portal, "check the portal's agents", err, false)
	} else if !serves {
		return ErrAgentsNotEnabled
	}
	if err := s.client.Delete(pctx, target, portalclient.Agent, live.PortalRef); err != nil {
		return s.agentPortalError(ctx, orgID, portal, "remove the listing", err, false)
	}
	// Agents may have been switched off between the two calls, and the delete's 404 then left
	// the listing there: ask again before recording it as removed.
	if serves, err := s.client.Serves(pctx, target, portalclient.Agent); err != nil {
		return s.agentPortalError(ctx, orgID, portal, "check the portal's agents", err, false)
	} else if !serves {
		return ErrAgentsNotEnabled
	}
	rctx, recorded := recordContext(ctx)
	defer recorded()
	if err := s.publications.Demote(rctx, orgID, live.ID, valueOrEmpty(callerID(ctx))); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if s.agentGone(rctx, orgID, agent) {
				return ErrAgentNotFound
			}
			return fmt.Errorf("%w: the agent was already unpublished by another request", ErrStateConflict)
		}
		return fmt.Errorf("failed to record the removed listing: %w", err)
	}
	s.logger.InfoContext(ctx, "Agent unpublished from API portal", "orgID", orgID, "portal", portal.Handle,
		"project", agent.ProjectName, "agent", agent.Name)
	return nil
}

func (s *agentPublishingService) Deprecate(
	ctx context.Context, orgID, portalHandle string, ref AgentRef, match ListingMatch,
) (*AgentListing, error) {
	portal, agent, err := s.loadAgent(ctx, orgID, portalHandle, ref)
	if err != nil {
		return nil, err
	}
	live, err := s.get(ctx, orgID, agent.itemID, portal.ID, false)
	if errors.Is(err, ErrNotPublished) {
		return nil, fmt.Errorf("%w: the agent is not published to this API portal", ErrStateConflict)
	}
	if err != nil {
		return nil, err
	}
	if err := match.check(live); err != nil {
		return nil, err
	}
	if valueOrEmpty(live.Status) != StatusPublished {
		return nil, fmt.Errorf("%w: it is already deprecated on this API portal", ErrStateConflict)
	}
	target, err := s.target(ctx, orgID, portal)
	if err != nil {
		return nil, err
	}
	// The portal has no status-only call: the live document is sent again with the new
	// status, without the card, which the portal keeps.
	pctx, cancel := context.WithTimeout(ctx, portalOperationTimeout)
	defer cancel()
	if err := s.client.UpdateAgent(pctx, target, agentPortalListing(live, StatusDeprecated)); err != nil {
		// A 404 is the listing gone, or agents switched off on the portal: ask which.
		var portalErr *portalclient.Error
		if errors.As(err, &portalErr) && portalErr.StatusCode == http.StatusNotFound {
			if serves, serr := s.client.Serves(pctx, target, portalclient.Agent); serr == nil && !serves {
				return nil, ErrAgentsNotEnabled
			}
		}
		return nil, s.agentPortalError(ctx, orgID, portal, "deprecate the listing", err, false)
	}
	rctx, recorded := recordContext(ctx)
	defer recorded()
	deprecated, err := s.publications.Deprecate(rctx, orgID, live.ID, valueOrEmpty(callerID(ctx)))
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if s.agentGone(rctx, orgID, agent) {
				return nil, ErrAgentNotFound
			}
			return nil, fmt.Errorf("%w: the listing changed during the request; read it again", ErrStateConflict)
		}
		return nil, fmt.Errorf("failed to record the deprecated listing: %w", err)
	}
	s.logger.InfoContext(ctx, "Agent deprecated on API portal", "orgID", orgID, "portal", portal.Handle,
		"project", agent.ProjectName, "agent", agent.Name)
	return s.recordedAgentView(ctx, portal, agent, deprecated), nil
}

func (s *agentPublishingService) GetDraftContent(
	ctx context.Context, orgID, portalHandle string, ref AgentRef, kind string,
) (*Content, error) {
	return s.agentContent(ctx, orgID, portalHandle, ref, kind, true)
}

func (s *agentPublishingService) GetPublicationContent(
	ctx context.Context, orgID, portalHandle string, ref AgentRef, kind string,
) (*Content, error) {
	return s.agentContent(ctx, orgID, portalHandle, ref, kind, false)
}

func (s *agentPublishingService) agentContent(
	ctx context.Context, orgID, portalHandle string, ref AgentRef, kind string, draft bool,
) (*Content, error) {
	portal, agent, err := s.loadAgent(ctx, orgID, portalHandle, ref)
	if err != nil {
		return nil, err
	}
	return s.itemContent(ctx, orgID, agent.itemID, portal.ID, kind, draft)
}

func (s *agentPublishingService) SaveDraftThumbnail(
	ctx context.Context, orgID, portalHandle string, ref AgentRef, fileName string, data []byte, match ListingMatch,
) (time.Time, error) {
	c, err := thumbnailContent(fileName, data)
	if err != nil {
		return time.Time{}, err
	}
	return s.putAgentDraftContent(ctx, orgID, portalHandle, ref, ContentThumbnail, c, match)
}

func (s *agentPublishingService) SaveDraftLandingPage(
	ctx context.Context, orgID, portalHandle string, ref AgentRef, markdown []byte, match ListingMatch,
) (time.Time, error) {
	c, err := landingPageContent(markdown)
	if err != nil {
		return time.Time{}, err
	}
	return s.putAgentDraftContent(ctx, orgID, portalHandle, ref, ContentLandingPage, c, match)
}

func (s *agentPublishingService) DeleteDraftContent(
	ctx context.Context, orgID, portalHandle string, ref AgentRef, kind string, match ListingMatch,
) (time.Time, error) {
	return s.putAgentDraftContent(ctx, orgID, portalHandle, ref, kind, nil, match)
}

func (s *agentPublishingService) putAgentDraftContent(
	ctx context.Context, orgID, portalHandle string, ref AgentRef, kind string, c *Content, match ListingMatch,
) (time.Time, error) {
	portal, agent, err := s.loadAgent(ctx, orgID, portalHandle, ref)
	if err != nil {
		return time.Time{}, err
	}
	return s.putItemDraftContent(ctx, orgID, agent.itemID, portal.ID, kind, c, match)
}

func (s *agentPublishingService) ListForAgent(
	ctx context.Context, orgID string, ref AgentRef,
) ([]ListingSummary, *AgentSource, error) {
	if err := checkText(ref.Project, ref.Name); err != nil {
		return nil, nil, err
	}
	agent, err := s.describeAgent(ctx, orgID, ref)
	if err != nil {
		return nil, nil, err
	}
	rows, err := s.publications.ListByItem(ctx, orgID, agent.itemID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list the agent's listings: %w", err)
	}
	source := &AgentSource{Status: agent.status, Direct: agent.Direct, URL: agent.URL, CardURL: agent.CardURL}
	if agent.status == AgentCardReady {
		source.Card = agent.Card
	}
	return summarize(rows, agentListingViewURL), source, nil
}

// RemoveAgentListings removes every draft and listing record of an agent being deleted, in the
// delete's transaction (tx), as Platform API does when an API goes; the portals are not called, so
// its listings stay there. It keeps the transaction's own context: the host gives it one that a
// deadline can't cancel, as a cancelled statement would close the core's transaction on PostgreSQL.
func RemoveAgentListings(tx *gorm.DB, orgID, agentID string) error {
	id, err := uuid.Parse(agentID)
	if err != nil {
		return fmt.Errorf("the deleted agent has an unexpected id %q: %w", agentID, err)
	}
	if err := NewPublicationRepository(tx).DeleteByItem(tx.Statement.Context, orgID, id); err != nil {
		return fmt.Errorf("failed to remove the API portal listings of deleted agent %s: %w", agentID, err)
	}
	return nil
}

// describeAgent reads an agent from the catalog. One the gateway doesn't serve and that has no
// card URL, or whose card isn't fetched yet, is described with what is known of it and its status
// says so: every operation works whatever the agent's state, as on the API Control Plane.
func (s *agentPublishingService) describeAgent(ctx context.Context, orgID string, ref AgentRef) (*describedAgent, error) {
	if s.agents == nil {
		return nil, ErrAgentCatalogUnavailable
	}
	catalog, ok := s.agents()
	if !ok {
		return nil, ErrAgentCatalogUnavailable
	}
	a, err := catalog.Describe(ctx, orgID, strings.TrimSpace(ref.Project), strings.TrimSpace(ref.Name))
	status := AgentCardReady
	switch {
	case errors.Is(err, agentcatalogv1.ErrNotFound):
		return nil, ErrAgentNotFound
	case errors.Is(err, agentcatalogv1.ErrNotA2A):
		return nil, fmt.Errorf("%w: only external A2A agents can be published to an API portal for now", httpx.ErrInvalidInput)
	case errors.Is(err, agentcatalogv1.ErrNotExposed):
		status = AgentNotExposed
	case errors.Is(err, agentcatalogv1.ErrCardNotReady):
		status = AgentCardNotReady
	case errors.Is(err, agentcatalogv1.ErrCardFailed):
		status = AgentCardFailed
	case err != nil:
		return nil, fmt.Errorf("failed to read the agent: %w", err)
	}
	if a == nil {
		return nil, ErrAgentNotFound
	}
	id, perr := uuid.Parse(a.ID)
	if perr != nil {
		return nil, fmt.Errorf("the agent has an unexpected id %q: %w", a.ID, perr)
	}
	return &describedAgent{Agent: a, itemID: id, status: status}, nil
}

// loadAgent resolves the agent and then the portal a call is about, in Platform API's order. As
// for MCP proxies, the portal's status is not checked: a portal that can't be reached fails the
// call to it.
func (s *agentPublishingService) loadAgent(
	ctx context.Context, orgID, portalHandle string, ref AgentRef,
) (*Portal, *describedAgent, error) {
	if err := checkText(portalHandle, ref.Project, ref.Name); err != nil {
		return nil, nil, err
	}
	agent, err := s.describeAgent(ctx, orgID, ref)
	if err != nil {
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
	auditListing(ctx, KindAgent, agent.itemID, agent.Name, portal)
	return portal, agent, nil
}

// agentRow reads a listing's own record, for the routes that return only its card.
func (s *agentPublishingService) agentRow(
	ctx context.Context, orgID, portalHandle string, ref AgentRef, draft bool,
) (*Publication, error) {
	portal, agent, err := s.loadAgent(ctx, orgID, portalHandle, ref)
	if err != nil {
		return nil, err
	}
	return s.get(ctx, orgID, agent.itemID, portal.ID, draft)
}

// agentGone reports whether the agent was deleted, or replaced by one with its name, since it was
// read. When that can't be read it is taken to be there.
func (s *agentPublishingService) agentGone(ctx context.Context, orgID string, agent *describedAgent) bool {
	gone, _ := s.agentDeleted(ctx, orgID, agent)
	return gone
}

// agentDeleted is agentGone with the read's error, when it couldn't tell.
func (s *agentPublishingService) agentDeleted(ctx context.Context, orgID string, agent *describedAgent) (bool, error) {
	now, err := s.describeAgent(ctx, orgID, AgentRef{Project: agent.ProjectName, Name: agent.Name})
	switch {
	case errors.Is(err, ErrAgentNotFound):
		return true, nil
	case err != nil:
		return false, err
	}
	return now.itemID != agent.itemID, nil
}

func (s *agentPublishingService) agentView(
	ctx context.Context, portal *Portal, agent *describedAgent, p *Publication,
) (*AgentListing, error) {
	out := &AgentListing{
		Publication: p,
		Portal:      portal,
		Agent:       AgentRef{Project: agent.ProjectName, Name: agent.Name},
		Card:        parseAgentCard(p.Definition),
	}
	if !p.IsDraft {
		out.ViewURL = agentListingViewURL(portal, p.PortalRef)
	}
	// Until the content is read, it is unknown (Partial), not absent.
	out.Partial = true
	var err error
	if out.HasThumbnail, out.HasLandingPage, err = s.contentFlags(ctx, p); err != nil {
		return out, err
	}
	out.Partial = false
	return out, nil
}

// recordedAgentView is the view of a listing just changed: the change succeeded, so a failed read
// of its content leaves it unknown (Partial) rather than fail it.
func (s *agentPublishingService) recordedAgentView(
	ctx context.Context, portal *Portal, agent *describedAgent, p *Publication,
) *AgentListing {
	out, err := s.agentView(ctx, portal, agent, p)
	if err != nil {
		s.logger.WarnContext(ctx, "failed to read a saved agent listing's content", "orgID", p.OrgID,
			"portal", portal.Handle, "project", agent.ProjectName, "agent", agent.Name, "error", err)
	}
	return out
}

// agentPortalError is portalError for the calls of agent listings, with two of the portal's answers
// read for agents. A 403 means the portal doesn't let this control plane's key manage agents (its
// role lacks the agent scopes), not that the key was refused. A 404 on the calls a portal without
// agents answers 404 to (check, create, update: agentsOff) means agents are off there; on content
// and deprecate it means the listing itself went, and the client already takes a 404 on unpublish
// as done.
func (s *agentPublishingService) agentPortalError(
	ctx context.Context, orgID string, portal *Portal, what string, err error, agentsOff bool,
) error {
	var portalErr *portalclient.Error
	if errors.As(err, &portalErr) {
		switch {
		case portalErr.StatusCode == http.StatusForbidden:
			s.logger.WarnContext(ctx, "API portal refused this control plane's key for agents", "orgID", orgID,
				"portal", portal.Handle, "operation", what)
			return fmt.Errorf("%w: it doesn't let this control plane's key manage agents; give the key's role the "+
				"portal's agent scopes", ErrPortalRejected)
		case agentsOff && portalErr.Failure == portalclient.FailureRejected && portalErr.StatusCode == http.StatusNotFound:
			s.logger.WarnContext(ctx, "API portal answered 404 for agents", "orgID", orgID, "portal", portal.Handle, "operation", what)
			return ErrAgentsNotEnabled
		}
	}
	return s.portalError(ctx, orgID, portal, what, err)
}

// agentPortalListing is what the portal is sent for an agent listing, with status, and without
// its card. Its referenceId is the listing's handle, as Platform API sends the artifact's handle
// for every kind; portal events name the agent by it (api.ref_id).
func agentPortalListing(p *Publication, status string) portalclient.AgentListing {
	return portalclient.AgentListing{
		Listing:     portalListing(p, status),
		ReferenceID: p.PortalRef,
		CardURL:     valueOrEmpty(p.CardURL),
	}
}

// newAgentHandle is the portal handle of a new draft. A published listing keeps its own, so the
// draft can't rename it. Otherwise it is the agent's name, as the portal takes handles; agent names
// are unique only in a project, so when another agent's listing on this portal holds that name, a
// short piece of this agent's ID is added (more of it while that is taken too). Listings made outside this control plane aren't seen:
// as for MCP proxies, publishing updates a portal listing with the handle, whoever made it.
func (s *agentPublishingService) newAgentHandle(ctx context.Context, orgID string, portal *Portal, agent *describedAgent) (string, error) {
	live, err := s.publications.Get(ctx, orgID, agent.itemID, portal.ID, false)
	switch {
	case err == nil:
		return live.PortalRef, nil
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return "", fmt.Errorf("failed to read the published listing: %w", err)
	}
	handle, err := agentHandle(agent.Name, "")
	if err != nil {
		return "", err
	}
	// Agent ids are time-ordered (UUIDv7), so the suffix comes from their random end, longer
	// while it is still taken.
	id := strings.ReplaceAll(agent.itemID.String(), "-", "")
	for _, n := range []int{0, 6, 12, len(id)} {
		candidate := handle
		if n > 0 {
			if candidate, err = agentHandle(agent.Name, id[len(id)-n:]); err != nil {
				return "", err
			}
		}
		taken, err := s.publications.RefTakenByOther(ctx, orgID, portal.ID, KindAgent, candidate, agent.itemID)
		if err != nil {
			return "", fmt.Errorf("failed to check the portal handle: %w", err)
		}
		if !taken {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%w: no free portal handle for the agent", ErrListingHandleTaken)
}

// agentHandle is a portal handle made from an agent's name, as the portal takes handles
// (lower-case letters, digits, dots and hyphens), with suffix after a hyphen when it is set.
func agentHandle(name, suffix string) (string, error) {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	handle := strings.Trim(b.String(), ".-")
	if handle == "" {
		return "", fmt.Errorf("%w: the agent's name makes no portal handle", httpx.ErrInvalidInput)
	}
	if suffix != "" {
		handle = strings.TrimRight(handle[:min(len(handle), maxAgentHandle-len(suffix)-1)], ".-") + "-" + suffix
	}
	if len(handle) > maxAgentHandle {
		return "", fmt.Errorf("%w: the agent's name is too long for a portal handle", httpx.ErrInvalidInput)
	}
	return handle, nil
}

// agentListingViewURL is the agent listing's page on the portal.
func agentListingViewURL(portal *Portal, ref string) string {
	return portal.LinkBase() + viewPathAgent + url.PathEscape(ref)
}

// checkAgentDetails refuses what the portal refuses in an agent listing, so it fails on save
// with a reason rather than at publish with the portal's bare 400: URLs carrying a user name or
// password (which would also leak), and owner emails whose domain has no dot.
func checkAgentDetails(d listingDetails) error {
	for _, u := range []struct {
		name  string
		value *string
	}{{"productionUrl", d.productionURL}, {"sandboxUrl", d.sandboxURL}, {"cardUrl", d.cardURL}} {
		if u.value == nil {
			continue
		}
		if parsed, err := url.Parse(*u.value); err == nil && parsed.User != nil {
			return fmt.Errorf("%w: %s must not contain a user name or password", httpx.ErrInvalidInput, u.name)
		}
	}
	for _, e := range []struct {
		name  string
		value *string
	}{{"businessOwnerEmail", d.owners[1]}, {"technicalOwnerEmail", d.owners[3]}} {
		if e.value == nil {
			continue
		}
		at := strings.LastIndex(*e.value, "@")
		if at < 0 || !strings.Contains((*e.value)[at+1:], ".") {
			return fmt.Errorf("%w: %s must be an email address with a domain such as example.com", httpx.ErrInvalidInput, e.name)
		}
	}
	return nil
}

// normalizeAgentCard checks an Agent Card: one UTF-8 JSON object, at most MaxDefinitionBytes,
// with nothing after it. It is kept as sent, so the portal gets the card as the agent or
// gateway serves it.
func normalizeAgentCard(raw []byte) (string, error) {
	// A byte order mark is skipped, as the portal does.
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if len(raw) > MaxDefinitionBytes {
		return "", ErrDefinitionTooLarge
	}
	if !utf8.Valid(raw) {
		return "", fmt.Errorf("%w: the Agent Card must be UTF-8 JSON", ErrDefinitionInvalid)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	var doc map[string]json.RawMessage
	if err := dec.Decode(&doc); err != nil || doc == nil {
		return "", fmt.Errorf("%w: the Agent Card must be a JSON object", ErrDefinitionInvalid)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("%w: the Agent Card must be a single JSON object", ErrDefinitionInvalid)
	}
	return strings.TrimSpace(string(raw)), nil
}

// cardOrNotFound is a listing's Agent Card; one it has none of is not found, as a definition.
func cardOrNotFound(card *string) (json.RawMessage, error) {
	if card == nil {
		return nil, fmt.Errorf("%w: the listing has no Agent Card", ErrContentNotFound)
	}
	return json.RawMessage(*card), nil
}

// parseAgentCard reads what a listing's card offers; empty when it holds none.
func parseAgentCard(card *string) AgentCardInfo {
	out := AgentCardInfo{Skills: []AgentCardSkill{}}
	if card == nil {
		return out
	}
	var doc struct {
		Name        string `json:"name"`
		Version     string `json:"version"`
		Description string `json:"description"`
		Skills      []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"skills"`
	}
	if err := json.Unmarshal([]byte(*card), &doc); err != nil {
		return out
	}
	out.Name, out.Version, out.Description = doc.Name, doc.Version, doc.Description
	for _, sk := range doc.Skills {
		out.Skills = append(out.Skills, AgentCardSkill{ID: sk.ID, Name: sk.Name, Description: sk.Description})
	}
	return out
}
