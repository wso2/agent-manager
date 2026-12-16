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
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// Limits on a listing's details and content.
const (
	// maxListingTagChars is the portal's tag and label column: Platform API sets no
	// limit, but the portal would refuse a longer one.
	maxListingTagChars = 255
	maxListingOwner    = 255
	// MaxThumbnailBytes bounds a thumbnail, as Platform API does: an icon, not a document.
	MaxThumbnailBytes = 2 << 20
	// MaxLandingPageBytes bounds a landing page's Markdown.
	MaxLandingPageBytes = 1 << 20
	maxContentFileName  = 255
)

// The size errors name their limit.
var (
	errThumbnailTooLarge   = fmt.Errorf("%w: a thumbnail upload must be under 2 MiB, counting its form data", ErrContentTooLarge)
	errLandingPageTooLarge = fmt.Errorf("%w: a landing page must be at most 1 MiB", ErrContentTooLarge)
)

// listingDetails are a draft's details besides its name, version and
// description, checked and cleaned.
type listingDetails struct {
	agentVisibility           string
	tags, labels              []string
	owners                    [4]*string
	productionURL, sandboxURL *string
	// cardURL is an agent listing's card URL; nil for none, and for every MCP listing.
	cardURL *string
}

func (d listingDetails) applyTo(p *Publication) {
	p.AgentVisibility, p.Tags, p.Labels = d.agentVisibility, d.tags, d.labels
	p.BusinessOwner, p.BusinessOwnerEmail, p.TechnicalOwner, p.TechnicalOwnerEmail = d.owners[0], d.owners[1], d.owners[2], d.owners[3]
	p.ProductionURL, p.SandboxURL, p.CardURL = d.productionURL, d.sandboxURL, d.cardURL
}

// productionURL is the production URL a listing shows; empty for none.
func productionURL(p *Publication) string {
	return valueOrEmpty(p.ProductionURL)
}

// listingURL checks a production or sandbox URL: empty (nil), or an absolute
// http(s) URL with a host that fits the column. Platform API checks only the
// length, as it lists every kind of API; an MCP server or A2A agent is reached over HTTP, so
// any other scheme (javascript:, ws:, a bare path) could never work.
func listingURL(name, value string) (*string, error) {
	v := strings.TrimSpace(value)
	if v == "" {
		return nil, nil //nolint:nilnil // no URL is not an error: the listing has none
	}
	if utf8.RuneCountInString(v) > maxListingURL {
		return nil, fmt.Errorf("%w: %s must be at most %d characters", httpx.ErrInvalidInput, name, maxListingURL)
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("%w: %s must be an absolute http or https URL", httpx.ErrInvalidInput, name)
	}
	return &v, nil
}

// normalizeDetails checks a draft's details as Platform API does: visibility
// is VISIBLE (the default) or HIDDEN, owners fit their columns and their
// emails are addresses ("Name <a@b>" keeps the address). Tags and labels are
// trimmed, blanks dropped and duplicates removed.
func normalizeDetails(in DraftInput) (listingDetails, error) {
	out := listingDetails{}
	switch v := in.AgentVisibility; v {
	case "":
		out.agentVisibility = AgentVisibilityVisible
	case AgentVisibilityVisible, AgentVisibilityHidden:
		out.agentVisibility = v
	default:
		return out, fmt.Errorf("%w: agentVisibility must be VISIBLE or HIDDEN", httpx.ErrInvalidInput)
	}
	var err error
	if out.productionURL, err = listingURL("productionUrl", in.ProductionURL); err != nil {
		return out, err
	}
	if out.sandboxURL, err = listingURL("sandboxUrl", in.SandboxURL); err != nil {
		return out, err
	}
	if out.cardURL, err = listingURL("cardUrl", in.CardURL); err != nil {
		return out, err
	}
	if out.tags, err = cleanList("tags", in.Tags); err != nil {
		return out, err
	}
	if out.labels, err = cleanList("labels", in.Labels); err != nil {
		return out, err
	}
	fields := []struct {
		name, value string
		email       bool
	}{
		{"businessOwner", in.Owners.BusinessOwner, false},
		{"businessOwnerEmail", in.Owners.BusinessOwnerEmail, true},
		{"technicalOwner", in.Owners.TechnicalOwner, false},
		{"technicalOwnerEmail", in.Owners.TechnicalOwnerEmail, true},
	}
	for i, f := range fields {
		v := strings.TrimSpace(f.value)
		if v == "" {
			continue
		}
		if err := checkText(v); err != nil {
			return out, err
		}
		if utf8.RuneCountInString(v) > maxListingOwner {
			return out, fmt.Errorf("%w: %s must be at most %d characters", httpx.ErrInvalidInput, f.name, maxListingOwner)
		}
		if f.email {
			addr, perr := mail.ParseAddress(v)
			if perr != nil {
				return out, fmt.Errorf("%w: %s must be an email address", httpx.ErrInvalidInput, f.name)
			}
			v = addr.Address
		}
		out.owners[i] = &v
	}
	return out, nil
}

// checkText refuses text PostgreSQL can't store or compare: a NUL character, or bytes
// that aren't UTF-8 (a path or query value can carry either).
func checkText(values ...string) error {
	for _, v := range values {
		if strings.ContainsRune(v, 0) {
			return fmt.Errorf("%w: text can't contain a NUL character", httpx.ErrInvalidInput)
		}
		if !utf8.ValidString(v) {
			return fmt.Errorf("%w: text must be UTF-8", httpx.ErrInvalidInput)
		}
	}
	return nil
}

func cleanList(name string, items []string) ([]string, error) {
	if items == nil {
		return nil, nil
	}
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	for _, item := range items {
		v := strings.TrimSpace(item)
		if v == "" || seen[v] {
			continue
		}
		if err := checkText(v); err != nil {
			return nil, err
		}
		if utf8.RuneCountInString(v) > maxListingTagChars {
			return nil, fmt.Errorf("%w: each of %s must be at most %d characters", httpx.ErrInvalidInput, name, maxListingTagChars)
		}
		seen[v] = true
		out = append(out, v)
	}
	return out, nil
}

// portalListing is what the portal is sent for a listing, with status, and
// without its definition. handle is the item's own, which names the listing on the
// portal, as Platform API: handles are unique in the organization and never change.
func portalListing(p *Publication, handle, status string) portalclient.Listing {
	return portalclient.Listing{
		Handle:          handle,
		DisplayName:     p.DisplayName,
		Version:         p.Version,
		Description:     valueOrEmpty(p.Description),
		Status:          status,
		AgentVisibility: p.AgentVisibility,
		Tags:            p.Tags,
		Labels:          p.Labels,
		Owners: portalclient.Owners{
			BusinessOwner:       valueOrEmpty(p.BusinessOwner),
			BusinessOwnerEmail:  valueOrEmpty(p.BusinessOwnerEmail),
			TechnicalOwner:      valueOrEmpty(p.TechnicalOwner),
			TechnicalOwnerEmail: valueOrEmpty(p.TechnicalOwnerEmail),
		},
		ProductionURL:     productionURL(p),
		SandboxURL:        valueOrEmpty(p.SandboxURL),
		SubscriptionPlans: p.PlanHandles(),
	}
}

// contentArchive packs a listing's thumbnail and landing page into the
// content ZIP the portal takes.
func (s *publishingService) contentArchive(ctx context.Context, orgID string, pub *Publication) ([]byte, error) {
	var thumb *portalclient.Thumbnail
	c, err := s.optionalContent(ctx, orgID, pub, ContentImage)
	if err != nil {
		return nil, err
	}
	if c != nil {
		thumb = &portalclient.Thumbnail{MediaType: c.ContentType, Content: c.Content}
	}
	var landing []byte
	if c, err = s.optionalContent(ctx, orgID, pub, ContentMarketing); err != nil {
		return nil, err
	}
	if c != nil {
		landing = c.Content
	}
	archive, err := portalclient.BuildContentArchive(thumb, landing)
	if errors.Is(err, portalclient.ErrUnsupportedThumbnail) {
		return nil, fmt.Errorf("%w: %w", ErrContentInvalid, err)
	}
	return archive, err
}

func (s *publishingService) optionalContent(ctx context.Context, orgID string, pub *Publication, kind string) (*Content, error) {
	c, err := s.publications.GetContent(ctx, orgID, pub.ID, kind)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return nil, nil //nolint:nilnil // having no thumbnail or landing page is not an error
	case err != nil:
		return nil, fmt.Errorf("failed to read the listing's content: %w", err)
	}
	return c, nil
}

func (s *publishingService) Deprecate(
	ctx context.Context, orgID, portalHandle, proxyHandle string, match ListingMatch,
) (*Listing, error) {
	portal, proxy, err := s.load(ctx, orgID, portalHandle, proxyHandle)
	if err != nil {
		return nil, err
	}
	live, err := s.get(ctx, orgID, proxy.itemID, portal.ID, false)
	if errors.Is(err, ErrNotPublished) {
		return nil, fmt.Errorf("%w: the MCP proxy is not published to this API portal", ErrStateConflict)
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
	// The portal has no status-only call: the live details are sent again
	// with the new status, without the definition, which the portal keeps.
	pctx, cancel := context.WithTimeout(ctx, portalOperationTimeout)
	defer cancel()
	if err := s.client.Update(pctx, target, portalclient.MCPServer, portalListing(live, proxy.Handle, StatusDeprecated)); err != nil {
		return nil, s.portalError(ctx, orgID, portal, "deprecate the listing", err)
	}
	rctx, recorded := recordContext(ctx)
	defer recorded()
	deprecated, err := s.publications.Deprecate(rctx, orgID, live.ID, valueOrEmpty(callerID(ctx)))
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if s.proxyGone(rctx, orgID, proxy) {
				return nil, ErrMCPProxyNotFound
			}
			return nil, fmt.Errorf("%w: the listing changed during the request; read it again", ErrStateConflict)
		}
		return nil, fmt.Errorf("failed to record the deprecated listing: %w", err)
	}
	s.logger.InfoContext(ctx, "MCP proxy deprecated on API portal", "orgID", orgID, "portal", portal.Handle, "proxy", proxy.Handle)
	return s.recordedView(ctx, portal, proxy.Handle, deprecated), nil
}

// recordedView is the view of a listing just changed: the change succeeded, so a failed
// read of its plan names or content leaves those unknown (Partial) rather than fail it.
func (s *publishingService) recordedView(ctx context.Context, portal *Portal, proxyHandle string, p *Publication) *Listing {
	out, err := s.view(ctx, portal, proxyHandle, p)
	if err != nil {
		// The change is done: answer with what is known, the rest marked unknown.
		s.logger.WarnContext(ctx, "failed to read a saved listing's plan names or content", "orgID", p.OrgID,
			"portal", portal.Handle, "proxy", proxyHandle, "error", err)
	}
	return out
}

func (s *publishingService) GetDraftContent(ctx context.Context, orgID, portalHandle, proxyHandle, kind string) (*Content, error) {
	return s.listingContent(ctx, orgID, portalHandle, proxyHandle, kind, true)
}

func (s *publishingService) GetPublicationContent(ctx context.Context, orgID, portalHandle, proxyHandle, kind string) (*Content, error) {
	return s.listingContent(ctx, orgID, portalHandle, proxyHandle, kind, false)
}

func (s *publishingService) listingContent(
	ctx context.Context, orgID, portalHandle, proxyHandle, kind string, draft bool,
) (*Content, error) {
	portal, proxy, err := s.load(ctx, orgID, portalHandle, proxyHandle)
	if err != nil {
		return nil, err
	}
	return s.itemContent(ctx, orgID, proxy.itemID, portal.ID, kind, draft)
}

// itemContent returns the thumbnail or landing page of an item's draft or live listing on a portal.
func (s *publishingService) itemContent(
	ctx context.Context, orgID string, itemID, portalID uuid.UUID, kind string, draft bool,
) (*Content, error) {
	pub, err := s.get(ctx, orgID, itemID, portalID, draft)
	if err != nil {
		return nil, err
	}
	c, err := s.optionalContent(ctx, orgID, pub, kind)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, ErrContentNotFound
	}
	return c, nil
}

func (s *publishingService) SaveDraftThumbnail(
	ctx context.Context, orgID, portalHandle, proxyHandle, fileName string, data []byte, match ListingMatch,
) (time.Time, error) {
	c, err := thumbnailContent(fileName, data)
	if err != nil {
		return time.Time{}, err
	}
	return s.putDraftContent(ctx, orgID, portalHandle, proxyHandle, ContentImage, c, match)
}

// thumbnailContent checks a thumbnail and makes it a listing's content.
func thumbnailContent(fileName string, data []byte) (*Content, error) {
	if len(data) > MaxThumbnailBytes {
		return nil, errThumbnailTooLarge
	}
	// The bytes decide the type, never the declared one: only PNG and JPEG,
	// which the portal serves with the right type (and SVG can carry scripts).
	mediaType := http.DetectContentType(data)
	if mediaType != "image/png" && mediaType != "image/jpeg" {
		return nil, fmt.Errorf("%w: %w", ErrContentInvalid, portalclient.ErrUnsupportedThumbnail)
	}
	// The file name only, as Platform API keeps it; one with nothing usable left is
	// refused. Cut to the column, where Platform API would fail to store it.
	name := path.Base(strings.ReplaceAll(strings.ToValidUTF8(fileName, ""), "\\", "/"))
	if strings.ContainsRune(fileName, 0) || name == "." || name == ".." || name == "/" {
		return nil, fmt.Errorf("%w: the thumbnail's file name is not valid", ErrContentInvalid)
	}
	if utf8.RuneCountInString(name) > maxContentFileName {
		name = string([]rune(name)[:maxContentFileName])
	}
	return &Content{ContentType: mediaType, FileName: &name, Content: data}, nil
}

func (s *publishingService) SaveDraftLandingPage(
	ctx context.Context, orgID, portalHandle, proxyHandle string, markdown []byte, match ListingMatch,
) (time.Time, error) {
	c, err := landingPageContent(markdown)
	if err != nil {
		return time.Time{}, err
	}
	return s.putDraftContent(ctx, orgID, portalHandle, proxyHandle, ContentMarketing, c, match)
}

// landingPageContent checks a Markdown landing page and makes it a listing's
// content, with embedded HTML removed. A blank page is kept, as on Platform API:
// the portal is sent none (DeleteDraftContent removes it).
func landingPageContent(markdown []byte) (*Content, error) {
	if len(markdown) > MaxLandingPageBytes {
		return nil, errLandingPageTooLarge
	}
	if !utf8.Valid(markdown) {
		return nil, fmt.Errorf("%w: the landing page must be UTF-8 text", ErrContentInvalid)
	}
	cleaned := []byte(stripEmbeddedHTML(string(markdown)))
	return &Content{ContentType: "text/markdown", Content: cleaned}, nil
}

func (s *publishingService) DeleteDraftContent(
	ctx context.Context, orgID, portalHandle, proxyHandle, kind string, match ListingMatch,
) (time.Time, error) {
	return s.putDraftContent(ctx, orgID, portalHandle, proxyHandle, kind, nil, match)
}

// putDraftContent replaces (nil: removes) the thumbnail or landing page of a draft, and returns its new revision.
func (s *publishingService) putDraftContent(
	ctx context.Context, orgID, portalHandle, proxyHandle, kind string, c *Content, match ListingMatch,
) (time.Time, error) {
	portal, proxy, err := s.load(ctx, orgID, portalHandle, proxyHandle)
	if err != nil {
		return time.Time{}, err
	}
	return s.putItemDraftContent(ctx, orgID, proxy.itemID, portal.ID, kind, c, match)
}

// putItemDraftContent replaces (nil: removes) the thumbnail or landing page of an item's draft on a portal,
// and returns its new revision.
func (s *publishingService) putItemDraftContent(
	ctx context.Context, orgID string, itemID, portalID uuid.UUID, kind string, c *Content, match ListingMatch,
) (time.Time, error) {
	draft, err := s.matchedDraft(ctx, orgID, itemID, portalID, match)
	if err != nil {
		return time.Time{}, err
	}
	savedAt, err := s.publications.PutDraftContent(ctx, orgID, draft.ID, kind, c, valueOrEmpty(callerID(ctx)), match.Revision)
	if err != nil {
		err = match.conflict(err)
		switch {
		case errors.Is(err, ErrListingChanged):
			return time.Time{}, err
		case errors.Is(err, gorm.ErrRecordNotFound):
			return time.Time{}, ErrDraftNotFound
		default:
			return time.Time{}, fmt.Errorf("failed to save the draft's content: %w", err)
		}
	}
	return savedAt, nil
}
