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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

const (
	// PathParamAgentName is the path parameter that names an agent.
	PathParamAgentName = "agentName"
	// QueryParamProject is the query parameter that names the agent's project, as on the
	// core's and the AI Gateway's agent routes.
	QueryParamProject = "project"
)

// AgentController serves the publishing of A2A agents to API portals.
type AgentController interface {
	GetAgentDraft(w http.ResponseWriter, r *http.Request)
	SaveAgentDraft(w http.ResponseWriter, r *http.Request)
	GetAgentDraftDefinition(w http.ResponseWriter, r *http.Request)
	ReplaceAgentDraftDefinition(w http.ResponseWriter, r *http.Request)
	GetAgentPublication(w http.ResponseWriter, r *http.Request)
	GetAgentPublicationDefinition(w http.ResponseWriter, r *http.Request)
	ChangeAgentStatus(w http.ResponseWriter, r *http.Request)
	ListAgentPublications(w http.ResponseWriter, r *http.Request)
	GetAgentDraftThumbnail(w http.ResponseWriter, r *http.Request)
	SaveAgentDraftThumbnail(w http.ResponseWriter, r *http.Request)
	DeleteAgentDraftThumbnail(w http.ResponseWriter, r *http.Request)
	GetAgentDraftLandingPage(w http.ResponseWriter, r *http.Request)
	SaveAgentDraftLandingPage(w http.ResponseWriter, r *http.Request)
	DeleteAgentDraftLandingPage(w http.ResponseWriter, r *http.Request)
	GetAgentPublicationThumbnail(w http.ResponseWriter, r *http.Request)
	GetAgentPublicationLandingPage(w http.ResponseWriter, r *http.Request)
}

type agentController struct {
	publications AgentPublishingService
}

// NewAgentController creates the AgentController.
func NewAgentController(publications AgentPublishingService) AgentController {
	return &agentController{publications: publications}
}

// agentPath reads the organization, portal and agent a publishing route is about. It answers 400
// and reports false when the project is missing, or has spaces around it: the route's audit
// record and event take the project as sent, so it must be the name itself.
func agentPath(w http.ResponseWriter, r *http.Request) (string, string, AgentRef, bool) {
	raw := r.URL.Query().Get(QueryParamProject)
	ref := AgentRef{Project: strings.TrimSpace(raw), Name: r.PathValue(PathParamAgentName)}
	if ref.Project == "" {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "project query parameter is required")
		return "", "", ref, false
	}
	if ref.Project != raw {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "project query parameter must not have spaces around it")
		return "", "", ref, false
	}
	return modkit.OrgID(r.Context()), r.PathValue(PathParamPortalHandle), ref, true
}

// match reads the revision a change is based on, answering 400 when its header can't be read.
func (c *agentController) match(w http.ResponseWriter, r *http.Request) (ListingMatch, bool) {
	m, err := listingMatch(r)
	if err != nil {
		writeAPIPortalError(w, r, err, "")
	}
	return m, err == nil
}

func (c *agentController) GetAgentDraft(w http.ResponseWriter, r *http.Request) {
	ouID, portal, agent, ok := agentPath(w, r)
	if !ok {
		return
	}
	pub, err := c.publications.GetDraft(r.Context(), ouID, portal, agent)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to get the draft listing")
		return
	}
	writeRevision(w, pub.Publication.UpdatedAt)
	httpx.WriteSuccessResponse(w, http.StatusOK, toAgentDraftResponse(pub))
}

func (c *agentController) SaveAgentDraft(w http.ResponseWriter, r *http.Request) {
	ouID, portal, agent, ok := agentPath(w, r)
	if !ok {
		return
	}
	var req apiv1.AgentPublicationDraftRequest
	if !decodeBounded(w, r, &req, maxDraftRequestBytes) {
		return
	}
	in := DraftInput{
		DisplayName: req.DisplayName, Version: req.Version, Tags: req.Tags, Labels: req.Labels,
		Description:     valueOrEmpty(req.Description),
		AgentVisibility: valueOrEmpty(req.AgentVisibility),
		ProductionURL:   valueOrEmpty(req.ProductionUrl), SandboxURL: valueOrEmpty(req.SandboxUrl),
		CardURL: valueOrEmpty(req.CardUrl),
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
	pub, err := c.publications.SaveDraft(r.Context(), ouID, portal, agent, in)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to save the draft listing")
		return
	}
	writeRevision(w, pub.Publication.UpdatedAt)
	httpx.WriteSuccessResponse(w, http.StatusOK, toAgentDraftResponse(pub))
}

func (c *agentController) GetAgentDraftDefinition(w http.ResponseWriter, r *http.Request) {
	ouID, portal, agent, ok := agentPath(w, r)
	if !ok {
		return
	}
	card, err := c.publications.GetDraftCard(r.Context(), ouID, portal, agent)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to get the draft's Agent Card")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, card)
}

func (c *agentController) ReplaceAgentDraftDefinition(w http.ResponseWriter, r *http.Request) {
	ouID, portal, agent, ok := agentPath(w, r)
	if !ok {
		return
	}
	body, ok := readBody(w, r, MaxDefinitionBytes, ErrDefinitionTooLarge)
	if !ok {
		return
	}
	match, ok := c.match(w, r)
	if !ok {
		return
	}
	savedAt, err := c.publications.ReplaceDraftCard(r.Context(), ouID, portal, agent, body, match)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to replace the draft's Agent Card")
		return
	}
	writeRevision(w, savedAt)
	w.WriteHeader(http.StatusNoContent)
}

func (c *agentController) GetAgentPublication(w http.ResponseWriter, r *http.Request) {
	ouID, portal, agent, ok := agentPath(w, r)
	if !ok {
		return
	}
	pub, err := c.publications.GetPublication(r.Context(), ouID, portal, agent)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to get the published listing")
		return
	}
	writeRevision(w, pub.Publication.UpdatedAt)
	httpx.WriteSuccessResponse(w, http.StatusOK, toAgentPublicationResponse(pub))
}

func (c *agentController) GetAgentPublicationDefinition(w http.ResponseWriter, r *http.Request) {
	ouID, portal, agent, ok := agentPath(w, r)
	if !ok {
		return
	}
	card, err := c.publications.GetPublicationCard(r.Context(), ouID, portal, agent)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to get the published Agent Card")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, card)
}

// ChangeAgentStatus publishes, unpublishes or deprecates the agent's listing, as the action
// query parameter says. A missing project is refused first, as on every agent route.
func (c *agentController) ChangeAgentStatus(w http.ResponseWriter, r *http.Request) {
	if _, _, _, ok := agentPath(w, r); !ok {
		return
	}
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

func (c *agentController) publish(w http.ResponseWriter, r *http.Request) {
	ouID, portal, agent, ok := agentPath(w, r)
	if !ok {
		return
	}
	match, ok := c.match(w, r)
	if !ok {
		return
	}
	pub, created, err := c.publications.Publish(r.Context(), ouID, portal, agent, match)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to publish the agent")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
		w.Header().Set("Location", "/api/v2/ai-hubs/"+url.PathEscape(portal)+"/agents/"+url.PathEscape(agent.Name)+
			"/publication?"+url.Values{QueryParamProject: {agent.Project}}.Encode())
	}
	httpx.WriteSuccessResponse(w, status, toAgentPublicationResponse(pub))
}

func (c *agentController) unpublish(w http.ResponseWriter, r *http.Request) {
	ouID, portal, agent, ok := agentPath(w, r)
	if !ok {
		return
	}
	match, ok := c.match(w, r)
	if !ok {
		return
	}
	if err := c.publications.Unpublish(r.Context(), ouID, portal, agent, match); err != nil {
		writeAPIPortalError(w, r, err, "Failed to unpublish the agent")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *agentController) deprecate(w http.ResponseWriter, r *http.Request) {
	ouID, portal, agent, ok := agentPath(w, r)
	if !ok {
		return
	}
	match, ok := c.match(w, r)
	if !ok {
		return
	}
	pub, err := c.publications.Deprecate(r.Context(), ouID, portal, agent, match)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to deprecate the agent")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, toAgentPublicationResponse(pub))
}

func (c *agentController) ListAgentPublications(w http.ResponseWriter, r *http.Request) {
	ouID, _, agent, ok := agentPath(w, r)
	if !ok {
		return
	}
	list, source, err := c.publications.ListForAgent(r.Context(), ouID, agent)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to list the agent's listings")
		return
	}
	items := make([]apiv1.AgentPublicationSummary, 0, len(list))
	for i := range list {
		items = append(items, toAgentPublicationSummary(&list[i]))
	}
	resp := apiv1.AgentPublicationListResponse{
		Count: int32(len(items)), //nolint:gosec // at most one per portal
		List:  items, CardStatus: source.Status, Direct: &source.Direct,
	}
	if source.URL != "" {
		resp.AgentUrl = &source.URL
	}
	if source.CardURL != "" {
		resp.CardUrl = &source.CardURL
	}
	if len(source.Card) > 0 {
		var card map[string]any
		if err := jsonUnmarshalNumbers(source.Card, &card); err == nil {
			resp.AgentCard = card
		}
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

func (c *agentController) GetAgentDraftThumbnail(w http.ResponseWriter, r *http.Request) {
	c.writeContent(w, r, ContentImage, true)
}

func (c *agentController) GetAgentDraftLandingPage(w http.ResponseWriter, r *http.Request) {
	c.writeContent(w, r, ContentMarketing, true)
}

func (c *agentController) GetAgentPublicationThumbnail(w http.ResponseWriter, r *http.Request) {
	c.writeContent(w, r, ContentImage, false)
}

func (c *agentController) GetAgentPublicationLandingPage(w http.ResponseWriter, r *http.Request) {
	c.writeContent(w, r, ContentMarketing, false)
}

// writeContent answers with a listing's thumbnail or landing page as stored, under its stored type.
func (c *agentController) writeContent(w http.ResponseWriter, r *http.Request, kind string, draft bool) {
	ouID, portal, agent, ok := agentPath(w, r)
	if !ok {
		return
	}
	get := c.publications.GetPublicationContent
	if draft {
		get = c.publications.GetDraftContent
	}
	content, err := get(r.Context(), ouID, portal, agent, kind)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to get the listing's content")
		return
	}
	writeStoredContent(w, kind, content)
}

func (c *agentController) SaveAgentDraftThumbnail(w http.ResponseWriter, r *http.Request) {
	ouID, portal, agent, ok := agentPath(w, r)
	if !ok {
		return
	}
	fileName, data, ok := readThumbnail(w, r)
	if !ok {
		return
	}
	match, ok := c.match(w, r)
	if !ok {
		return
	}
	savedAt, err := c.publications.SaveDraftThumbnail(r.Context(), ouID, portal, agent, fileName, data, match)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to save the draft thumbnail")
		return
	}
	writeRevision(w, savedAt)
	w.WriteHeader(http.StatusNoContent)
}

func (c *agentController) SaveAgentDraftLandingPage(w http.ResponseWriter, r *http.Request) {
	ouID, portal, agent, ok := agentPath(w, r)
	if !ok {
		return
	}
	body, ok := readBody(w, r, MaxLandingPageBytes, errLandingPageTooLarge)
	if !ok {
		return
	}
	match, ok := c.match(w, r)
	if !ok {
		return
	}
	savedAt, err := c.publications.SaveDraftLandingPage(r.Context(), ouID, portal, agent, body, match)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to save the draft landing page")
		return
	}
	writeRevision(w, savedAt)
	w.WriteHeader(http.StatusNoContent)
}

func (c *agentController) DeleteAgentDraftThumbnail(w http.ResponseWriter, r *http.Request) {
	c.deleteContent(w, r, ContentImage)
}

func (c *agentController) DeleteAgentDraftLandingPage(w http.ResponseWriter, r *http.Request) {
	c.deleteContent(w, r, ContentMarketing)
}

func (c *agentController) deleteContent(w http.ResponseWriter, r *http.Request, kind string) {
	ouID, portal, agent, ok := agentPath(w, r)
	if !ok {
		return
	}
	match, ok := c.match(w, r)
	if !ok {
		return
	}
	savedAt, err := c.publications.DeleteDraftContent(r.Context(), ouID, portal, agent, kind, match)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to remove the draft's content")
		return
	}
	writeRevision(w, savedAt)
	w.WriteHeader(http.StatusNoContent)
}

// readBody reads a request body of at most limit bytes, answering tooLarge (413) over it.
func readBody(w http.ResponseWriter, r *http.Request, limit int64, tooLarge error) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeAPIPortalError(w, r, tooLarge, "")
			return nil, false
		}
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return nil, false
	}
	return body, true
}

// readThumbnail reads a thumbnail upload: the multipart part "file", the whole request under
// MaxThumbnailBytes, as on Platform API.
func readThumbnail(w http.ResponseWriter, r *http.Request) (string, []byte, bool) {
	limit := int64(MaxThumbnailBytes)
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := r.ParseMultipartForm(limit); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeAPIPortalError(w, r, errThumbnailTooLarge, "")
			return "", nil, false
		}
		writeAPIPortalError(w, r, fmt.Errorf("%w: the thumbnail must be sent as a multipart form", ErrContentInvalid), "")
		return "", nil, false
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	file, header, err := r.FormFile("file")
	if err != nil {
		writeAPIPortalError(w, r, fmt.Errorf("%w: the multipart part \"file\" is required", ErrContentInvalid), "")
		return "", nil, false
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, MaxThumbnailBytes+1))
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return "", nil, false
	}
	return header.Filename, data, true
}

// writeStoredContent answers with a listing's thumbnail or landing page as stored, under its
// stored type (PNG, JPEG or Markdown, never what an upload claimed).
func writeStoredContent(w http.ResponseWriter, kind string, content *Content) {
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

func toAgentCardSummary(c AgentCardInfo) apiv1.AgentCardSummary {
	skills := make([]apiv1.AgentCardSkill, 0, len(c.Skills))
	for _, s := range c.Skills {
		skills = append(skills, apiv1.AgentCardSkill{Id: s.ID, Name: s.Name, Description: s.Description})
	}
	return apiv1.AgentCardSummary{Name: c.Name, Version: c.Version, Description: c.Description, Skills: skills}
}

// knownAgentFlag is a content flag of an agent listing, nil when its content couldn't be read.
func knownAgentFlag(pub *AgentListing, v bool) *bool {
	if pub.Partial {
		return nil
	}
	return &v
}

func toAgentDraftResponse(pub *AgentListing) apiv1.AgentPublicationDraftResponse {
	p := pub.Publication
	return apiv1.AgentPublicationDraftResponse{
		PortalHandle:    pub.Portal.Handle,
		AgentName:       pub.Agent.Name,
		ProjectName:     pub.Agent.Project,
		DisplayName:     p.DisplayName,
		Version:         p.Version,
		Description:     valueOrEmpty(p.Description),
		AgentVisibility: agentVisibility(p),
		Tags:            nonNilList(p.Tags),
		Labels:          nonNilList(p.Labels),
		Owners:          toOwners(p),
		ProductionUrl:   productionURL(p),
		SandboxUrl:      valueOrEmpty(p.SandboxURL),
		CardUrl:         valueOrEmpty(p.CardURL),
		AgentCard:       toAgentCardSummary(pub.Card),
		HasThumbnail:    knownAgentFlag(pub, pub.HasThumbnail),
		HasLandingPage:  knownAgentFlag(pub, pub.HasLandingPage),
		UpdatedBy:       valueOrEmpty(p.UpdatedBy),
		UpdatedAt:       p.UpdatedAt,
	}
}

func toAgentPublicationResponse(pub *AgentListing) apiv1.AgentPublicationResponse {
	p := pub.Publication
	return apiv1.AgentPublicationResponse{
		PortalHandle:    pub.Portal.Handle,
		PortalName:      pub.Portal.DisplayName,
		AgentName:       pub.Agent.Name,
		ProjectName:     pub.Agent.Project,
		DisplayName:     p.DisplayName,
		Version:         p.Version,
		Description:     valueOrEmpty(p.Description),
		AgentVisibility: agentVisibility(p),
		Tags:            nonNilList(p.Tags),
		Labels:          nonNilList(p.Labels),
		Owners:          toOwners(p),
		ProductionUrl:   productionURL(p),
		SandboxUrl:      valueOrEmpty(p.SandboxURL),
		CardUrl:         valueOrEmpty(p.CardURL),
		Status:          valueOrEmpty(p.Status),
		AgentCard:       toAgentCardSummary(pub.Card),
		HasThumbnail:    knownAgentFlag(pub, pub.HasThumbnail),
		HasLandingPage:  knownAgentFlag(pub, pub.HasLandingPage),
		ViewUrl:         pub.ViewURL,
		UpdatedBy:       valueOrEmpty(p.UpdatedBy),
		UpdatedAt:       p.UpdatedAt,
	}
}

func toAgentPublicationSummary(s *ListingSummary) apiv1.AgentPublicationSummary {
	return apiv1.AgentPublicationSummary(toPublicationSummary(s))
}

// jsonUnmarshalNumbers decodes JSON keeping numbers as written: as float64, a large one in a card
// would change.
func jsonUnmarshalNumbers(data []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(out)
}
