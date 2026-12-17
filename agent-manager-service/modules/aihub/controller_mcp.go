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
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// PathParamProxyID is the path parameter that names an MCP proxy.
const PathParamProxyID = "proxyId"

// MCPController serves the publishing of organization MCP proxies to API
// portals.
type MCPController interface {
	GetMCPProxyDraft(w http.ResponseWriter, r *http.Request)
	SaveMCPProxyDraft(w http.ResponseWriter, r *http.Request)
	GetMCPProxyDraftDefinition(w http.ResponseWriter, r *http.Request)
	ReplaceMCPProxyDraftDefinition(w http.ResponseWriter, r *http.Request)
	GetMCPProxyDraftSyncedDefinition(w http.ResponseWriter, r *http.Request)
	ReplaceMCPProxyDraftSyncedDefinition(w http.ResponseWriter, r *http.Request)
	GetMCPProxyPublicationSyncedDefinition(w http.ResponseWriter, r *http.Request)
	GetMCPProxyPublication(w http.ResponseWriter, r *http.Request)
	GetMCPProxyPublicationDefinition(w http.ResponseWriter, r *http.Request)
	ChangeMCPProxyStatus(w http.ResponseWriter, r *http.Request)
	ListMCPProxyPublications(w http.ResponseWriter, r *http.Request)
	GetMCPProxyDraftThumbnail(w http.ResponseWriter, r *http.Request)
	SaveMCPProxyDraftThumbnail(w http.ResponseWriter, r *http.Request)
	DeleteMCPProxyDraftThumbnail(w http.ResponseWriter, r *http.Request)
	GetMCPProxyDraftLandingPage(w http.ResponseWriter, r *http.Request)
	SaveMCPProxyDraftLandingPage(w http.ResponseWriter, r *http.Request)
	DeleteMCPProxyDraftLandingPage(w http.ResponseWriter, r *http.Request)
	GetMCPProxyPublicationThumbnail(w http.ResponseWriter, r *http.Request)
	GetMCPProxyPublicationLandingPage(w http.ResponseWriter, r *http.Request)
}

type mcpController struct {
	publications PublishingService
}

// NewMCPController creates the MCPController.
func NewMCPController(publications PublishingService) MCPController {
	return &mcpController{publications: publications}
}

// publicationPath reads the organization, portal and proxy a publishing route is about.
func publicationPath(r *http.Request) (string, string, string) {
	return modkit.OrgID(r.Context()), r.PathValue(PathParamPortalHandle), r.PathValue(PathParamProxyID)
}

// match reads the revision a change is based on, answering 400 when its header can't be read.
func (c *mcpController) match(w http.ResponseWriter, r *http.Request) (ListingMatch, bool) {
	m, err := listingMatch(r)
	if err != nil {
		writeAPIPortalError(w, r, err, "")
	}
	return m, err == nil
}

func (c *mcpController) GetMCPProxyDraft(w http.ResponseWriter, r *http.Request) {
	ouID, portal, proxy := publicationPath(r)
	pub, err := c.publications.GetDraft(r.Context(), ouID, portal, proxy)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to get the draft listing")
		return
	}
	writeRevision(w, pub.Publication.UpdatedAt)
	httpx.WriteSuccessResponse(w, http.StatusOK, toDraftResponse(pub))
}

func (c *mcpController) SaveMCPProxyDraft(w http.ResponseWriter, r *http.Request) {
	var req apiv1.MCPProxyPublicationDraftRequest
	if !decodeBounded(w, r, &req, maxDraftRequestBytes) {
		return
	}
	in := DraftInput{DisplayName: req.DisplayName, Version: req.Version, Tags: req.Tags, Labels: req.Labels}
	if req.Description != nil {
		in.Description = *req.Description
	}
	if req.AgentVisibility != nil {
		in.AgentVisibility = *req.AgentVisibility
	}
	in.ProductionURL, in.SandboxURL = valueOrEmpty(req.ProductionUrl), valueOrEmpty(req.SandboxUrl)
	// Left out (nil) keeps the draft's plans; [] decodes to an empty list and offers none.
	if req.SubscriptionPlanIds != nil {
		plans := req.SubscriptionPlanIds
		in.SubscriptionPlans = &plans
	}
	if o := req.Owners; o != nil {
		in.Owners = Owners{
			BusinessOwner:       valueOrEmpty(o.BusinessOwner),
			BusinessOwnerEmail:  valueOrEmpty(o.BusinessOwnerEmail),
			TechnicalOwner:      valueOrEmpty(o.TechnicalOwner),
			TechnicalOwnerEmail: valueOrEmpty(o.TechnicalOwnerEmail),
		}
	}
	match, ok := c.match(w, r)
	if !ok {
		return
	}
	in.Match = match
	ouID, portal, proxy := publicationPath(r)
	pub, err := c.publications.SaveDraft(r.Context(), ouID, portal, proxy, in)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to save the draft listing")
		return
	}
	writeRevision(w, pub.Publication.UpdatedAt)
	httpx.WriteSuccessResponse(w, http.StatusOK, toDraftResponse(pub))
}

func (c *mcpController) GetMCPProxyDraftDefinition(w http.ResponseWriter, r *http.Request) {
	ouID, portal, proxy := publicationPath(r)
	def, err := c.publications.GetDraftDefinition(r.Context(), ouID, portal, proxy)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to get the draft definition")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, def)
}

func (c *mcpController) ReplaceMCPProxyDraftDefinition(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxDefinitionBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeAPIPortalError(w, r, ErrDefinitionTooLarge, "")
			return
		}
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	match, ok := c.match(w, r)
	if !ok {
		return
	}
	ouID, portal, proxy := publicationPath(r)
	savedAt, err := c.publications.ReplaceDraftDefinition(r.Context(), ouID, portal, proxy, body, match)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to replace the draft definition")
		return
	}
	writeRevision(w, savedAt)
	w.WriteHeader(http.StatusNoContent)
}

func (c *mcpController) GetMCPProxyDraftSyncedDefinition(w http.ResponseWriter, r *http.Request) {
	ouID, portal, proxy := publicationPath(r)
	def, err := c.publications.GetDraftSyncedDefinition(r.Context(), ouID, portal, proxy)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to get the draft's synced definition")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, def)
}

func (c *mcpController) ReplaceMCPProxyDraftSyncedDefinition(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxDefinitionBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeAPIPortalError(w, r, ErrDefinitionTooLarge, "")
			return
		}
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	match, ok := c.match(w, r)
	if !ok {
		return
	}
	ouID, portal, proxy := publicationPath(r)
	savedAt, err := c.publications.ReplaceDraftSyncedDefinition(r.Context(), ouID, portal, proxy, body, match)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to replace the draft's synced definition")
		return
	}
	writeRevision(w, savedAt)
	w.WriteHeader(http.StatusNoContent)
}

func (c *mcpController) GetMCPProxyPublicationSyncedDefinition(w http.ResponseWriter, r *http.Request) {
	ouID, portal, proxy := publicationPath(r)
	def, err := c.publications.GetPublicationSyncedDefinition(r.Context(), ouID, portal, proxy)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to get the published listing's synced definition")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, def)
}

func (c *mcpController) GetMCPProxyPublication(w http.ResponseWriter, r *http.Request) {
	ouID, portal, proxy := publicationPath(r)
	pub, err := c.publications.GetPublication(r.Context(), ouID, portal, proxy)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to get the published listing")
		return
	}
	writeRevision(w, pub.Publication.UpdatedAt)
	httpx.WriteSuccessResponse(w, http.StatusOK, toPublicationResponse(pub))
}

func (c *mcpController) GetMCPProxyPublicationDefinition(w http.ResponseWriter, r *http.Request) {
	ouID, portal, proxy := publicationPath(r)
	def, err := c.publications.GetPublicationDefinition(r.Context(), ouID, portal, proxy)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to get the published definition")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, def)
}

// ChangeMCPProxyStatus publishes, unpublishes or deprecates the proxy's listing, as the action
// query parameter says.
func (c *mcpController) ChangeMCPProxyStatus(w http.ResponseWriter, r *http.Request) {
	action, ok := statusAction(w, r)
	if !ok {
		return
	}
	switch action {
	case StatusActionPublish:
		c.publish(w, r)
	case StatusActionUnpublish:
		c.unpublish(w, r)
	default:
		c.deprecate(w, r)
	}
}

func (c *mcpController) publish(w http.ResponseWriter, r *http.Request) {
	match, ok := c.match(w, r)
	if !ok {
		return
	}
	ouID, portal, proxy := publicationPath(r)
	pub, created, err := c.publications.Publish(r.Context(), ouID, portal, proxy, match)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to publish the MCP proxy")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
		w.Header().Set("Location", "/api/v1/ai-hubs/"+url.PathEscape(portal)+"/mcp-proxies/"+url.PathEscape(proxy)+"/publication")
	}
	httpx.WriteSuccessResponse(w, status, toPublicationResponse(pub))
}

func (c *mcpController) unpublish(w http.ResponseWriter, r *http.Request) {
	match, ok := c.match(w, r)
	if !ok {
		return
	}
	ouID, portal, proxy := publicationPath(r)
	if err := c.publications.Unpublish(r.Context(), ouID, portal, proxy, match); err != nil {
		writeAPIPortalError(w, r, err, "Failed to unpublish the MCP proxy")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *mcpController) ListMCPProxyPublications(w http.ResponseWriter, r *http.Request) {
	list, gatewayURL, err := c.publications.ListForProxy(r.Context(), modkit.OrgID(r.Context()), r.PathValue(PathParamProxyID))
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to list the MCP proxy's listings")
		return
	}
	items := make([]apiv1.MCPProxyPublicationSummary, 0, len(list))
	for i := range list {
		items = append(items, toPublicationSummary(&list[i]))
	}
	resp := apiv1.MCPProxyPublicationListResponse{Count: int32(len(items)), List: items} //nolint:gosec // at most one per portal
	if gatewayURL != "" {
		resp.GatewayUrl = &gatewayURL
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

func (c *mcpController) deprecate(w http.ResponseWriter, r *http.Request) {
	match, ok := c.match(w, r)
	if !ok {
		return
	}
	ouID, portal, proxy := publicationPath(r)
	pub, err := c.publications.Deprecate(r.Context(), ouID, portal, proxy, match)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to deprecate the MCP proxy")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, toPublicationResponse(pub))
}

func (c *mcpController) GetMCPProxyDraftThumbnail(w http.ResponseWriter, r *http.Request) {
	c.writeContent(w, r, ContentImage, true)
}

func (c *mcpController) GetMCPProxyDraftLandingPage(w http.ResponseWriter, r *http.Request) {
	c.writeContent(w, r, ContentMarketing, true)
}

func (c *mcpController) GetMCPProxyPublicationThumbnail(w http.ResponseWriter, r *http.Request) {
	c.writeContent(w, r, ContentImage, false)
}

func (c *mcpController) GetMCPProxyPublicationLandingPage(w http.ResponseWriter, r *http.Request) {
	c.writeContent(w, r, ContentMarketing, false)
}

// writeContent answers with a listing's thumbnail or landing page as stored,
// under its stored type (PNG, JPEG or Markdown, never what an upload claimed).
func (c *mcpController) writeContent(w http.ResponseWriter, r *http.Request, kind string, draft bool) {
	ouID, portal, proxy := publicationPath(r)
	get := c.publications.GetPublicationContent
	if draft {
		get = c.publications.GetDraftContent
	}
	content, err := get(r.Context(), ouID, portal, proxy, kind)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to get the listing's content")
		return
	}
	mediaType := content.ContentType
	if kind == ContentMarketing {
		mediaType = "text/markdown; charset=utf-8"
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(content.Content)
}

func (c *mcpController) SaveMCPProxyDraftThumbnail(w http.ResponseWriter, r *http.Request) {
	// The whole request, as on Platform API.
	limit := int64(MaxThumbnailBytes)
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := r.ParseMultipartForm(limit); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeAPIPortalError(w, r, errThumbnailTooLarge, "")
			return
		}
		writeAPIPortalError(w, r, fmt.Errorf("%w: the thumbnail must be sent as a multipart form", ErrContentInvalid), "")
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	file, header, err := r.FormFile("file")
	if err != nil {
		writeAPIPortalError(w, r, fmt.Errorf("%w: the multipart part \"file\" is required", ErrContentInvalid), "")
		return
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, MaxThumbnailBytes+1))
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	match, ok := c.match(w, r)
	if !ok {
		return
	}
	ouID, portal, proxy := publicationPath(r)
	savedAt, err := c.publications.SaveDraftThumbnail(r.Context(), ouID, portal, proxy, header.Filename, data, match)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to save the draft thumbnail")
		return
	}
	writeRevision(w, savedAt)
	w.WriteHeader(http.StatusNoContent)
}

func (c *mcpController) SaveMCPProxyDraftLandingPage(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxLandingPageBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeAPIPortalError(w, r, errLandingPageTooLarge, "")
			return
		}
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	match, ok := c.match(w, r)
	if !ok {
		return
	}
	ouID, portal, proxy := publicationPath(r)
	savedAt, err := c.publications.SaveDraftLandingPage(r.Context(), ouID, portal, proxy, body, match)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to save the draft landing page")
		return
	}
	writeRevision(w, savedAt)
	w.WriteHeader(http.StatusNoContent)
}

func (c *mcpController) DeleteMCPProxyDraftThumbnail(w http.ResponseWriter, r *http.Request) {
	c.deleteContent(w, r, ContentImage)
}

func (c *mcpController) DeleteMCPProxyDraftLandingPage(w http.ResponseWriter, r *http.Request) {
	c.deleteContent(w, r, ContentMarketing)
}

func (c *mcpController) deleteContent(w http.ResponseWriter, r *http.Request, kind string) {
	match, ok := c.match(w, r)
	if !ok {
		return
	}
	ouID, portal, proxy := publicationPath(r)
	savedAt, err := c.publications.DeleteDraftContent(r.Context(), ouID, portal, proxy, kind, match)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to remove the draft's content")
		return
	}
	writeRevision(w, savedAt)
	w.WriteHeader(http.StatusNoContent)
}

func agentVisibility(p *Publication) string {
	if p.AgentVisibility == "" {
		return AgentVisibilityVisible
	}
	return p.AgentVisibility
}

func nonNilList(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

func toOwners(p *Publication) apiv1.ListingOwners {
	return apiv1.ListingOwners{
		BusinessOwner:       p.BusinessOwner,
		BusinessOwnerEmail:  p.BusinessOwnerEmail,
		TechnicalOwner:      p.TechnicalOwner,
		TechnicalOwnerEmail: p.TechnicalOwnerEmail,
	}
}

func toDefinitionSummary(c DefinitionCounts) apiv1.MCPDefinitionSummary {
	return apiv1.MCPDefinitionSummary{
		Tools:     int32(c.Tools),     //nolint:gosec // bounded by the definition size limit
		Resources: int32(c.Resources), //nolint:gosec // bounded by the definition size limit
		Prompts:   int32(c.Prompts),   //nolint:gosec // bounded by the definition size limit
	}
}

func toDraftResponse(pub *Listing) apiv1.MCPProxyPublicationDraftResponse {
	p := pub.Publication
	return apiv1.MCPProxyPublicationDraftResponse{
		PortalHandle:      pub.Portal.Handle,
		ProxyId:           pub.ProxyHandle,
		DisplayName:       p.DisplayName,
		Version:           p.Version,
		Description:       valueOrEmpty(p.Description),
		AgentVisibility:   agentVisibility(p),
		Tags:              nonNilList(p.Tags),
		Labels:            nonNilList(p.Labels),
		Owners:            toOwners(p),
		ProductionUrl:     productionURL(p),
		SandboxUrl:        valueOrEmpty(p.SandboxURL),
		Definition:        toDefinitionSummary(pub.Counts),
		HasThumbnail:      knownFlag(pub, pub.HasThumbnail),
		HasLandingPage:    knownFlag(pub, pub.HasLandingPage),
		SubscriptionPlans: toListingPlans(pub.Plans),
		UpdatedBy:         valueOrEmpty(p.UpdatedBy),
		UpdatedAt:         p.UpdatedAt,
	}
}

func toPublicationResponse(pub *Listing) apiv1.MCPProxyPublicationResponse {
	p := pub.Publication
	return apiv1.MCPProxyPublicationResponse{
		PortalHandle:      pub.Portal.Handle,
		PortalName:        pub.Portal.DisplayName,
		ProxyId:           pub.ProxyHandle,
		DisplayName:       p.DisplayName,
		Version:           p.Version,
		Description:       valueOrEmpty(p.Description),
		AgentVisibility:   agentVisibility(p),
		Tags:              nonNilList(p.Tags),
		Labels:            nonNilList(p.Labels),
		Owners:            toOwners(p),
		ProductionUrl:     productionURL(p),
		SandboxUrl:        valueOrEmpty(p.SandboxURL),
		Status:            valueOrEmpty(p.Status),
		Definition:        toDefinitionSummary(pub.Counts),
		HasThumbnail:      knownFlag(pub, pub.HasThumbnail),
		HasLandingPage:    knownFlag(pub, pub.HasLandingPage),
		SubscriptionPlans: toListingPlans(pub.Plans),
		ViewUrl:           pub.ViewURL,
		UpdatedBy:         valueOrEmpty(p.UpdatedBy),
		UpdatedAt:         p.UpdatedAt,
	}
}

func toPublicationSummary(s *ListingSummary) apiv1.MCPProxyPublicationSummary {
	out := apiv1.MCPProxyPublicationSummary{
		PortalHandle: s.Portal.Handle,
		PortalName:   s.Portal.DisplayName,
		HasDraft:     s.Draft != nil,
	}
	shown := s.Draft
	out.State = "DRAFT"
	if s.Live != nil {
		shown = s.Live
		out.State = StatusPublished
		if valueOrEmpty(s.Live.Status) == StatusDeprecated {
			out.State = StatusDeprecated
		}
		viewURL := s.ViewURL
		updatedAt := s.Live.UpdatedAt
		out.ViewUrl, out.UpdatedAt = &viewURL, &updatedAt
	}
	if shown != nil {
		out.DisplayName, out.Version = shown.DisplayName, shown.Version
	}
	return out
}

func toListingPlans(plans []PlanRef) []apiv1.ListingPlan {
	out := make([]apiv1.ListingPlan, 0, len(plans))
	for _, p := range plans {
		out = append(out, apiv1.ListingPlan{Id: p.Handle, DisplayName: p.Name})
	}
	return out
}

// knownFlag is a content flag of a listing, nil when its content couldn't be read.
func knownFlag(pub *Listing, v bool) *bool {
	if pub.Partial {
		return nil
	}
	return &v
}
