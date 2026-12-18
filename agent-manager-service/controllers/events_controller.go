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

package controllers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// Path parameters of the events routes.
const (
	PathParamEventDestinationID  = "destinationId"
	PathParamEventSubscriptionID = "subscriptionId"
)

// EventsController serves event destinations, which only the org manages,
// and the event subscriptions and delivery log of the org, a project or an
// agent. The scope of the latter is fixed per route through ForScope.
type EventsController interface {
	ListEventTypes(w http.ResponseWriter, r *http.Request)
	ListDestinationKinds(w http.ResponseWriter, r *http.Request)
	ListDestinations(w http.ResponseWriter, r *http.Request)
	CreateDestination(w http.ResponseWriter, r *http.Request)
	GetDestination(w http.ResponseWriter, r *http.Request)
	UpdateDestination(w http.ResponseWriter, r *http.Request)
	DeleteDestination(w http.ResponseWriter, r *http.Request)
	RotateDestinationSecret(w http.ResponseWriter, r *http.Request)
	TestDestination(w http.ResponseWriter, r *http.Request)
	ForScope(scope string) EventScopeHandlers
}

// EventScopeHandlers are the handlers of one scope.
type EventScopeHandlers struct {
	// AvailableDestinations lists, without their settings, the destinations
	// the scope's subscriptions can use. Below the org only.
	AvailableDestinations http.HandlerFunc
	ListSubscriptions     http.HandlerFunc
	CreateSubscription    http.HandlerFunc
	GetSubscription       http.HandlerFunc
	UpdateSubscription    http.HandlerFunc
	DeleteSubscription    http.HandlerFunc
	ListDeliveries        http.HandlerFunc
}

type eventsController struct {
	destinations  services.EventDestinationService
	subscriptions services.EventSubscriptionService
}

// NewEventsController creates an EventsController.
func NewEventsController(
	destinations services.EventDestinationService, subscriptions services.EventSubscriptionService,
) EventsController {
	return &eventsController{destinations: destinations, subscriptions: subscriptions}
}

func (c *eventsController) ListEventTypes(w http.ResponseWriter, r *http.Request) {
	types, err := c.subscriptions.EventTypes(r.URL.Query().Get("scope"))
	if err != nil {
		writeEventsError(w, r, err, "Failed to list event types")
		return
	}
	resp := apiv2.EventTypeListResponse{EventTypes: make([]apiv2.EventType, 0, len(types))}
	for _, t := range types {
		et := apiv2.EventType{
			Type: t.Name, Scope: string(t.Scope), Category: t.Category, Description: t.Description,
			Available: t.Available,
		}
		if t.Module != "" {
			et.Module = &t.Module
		}
		resp.EventTypes = append(resp.EventTypes, et)
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

func (c *eventsController) ListDestinationKinds(w http.ResponseWriter, _ *http.Request) {
	kinds := c.destinations.Kinds()
	resp := apiv2.EventDestinationKindListResponse{Kinds: make([]apiv2.EventDestinationKind, 0, len(kinds))}
	for _, k := range kinds {
		kind := apiv2.EventDestinationKind{
			Kind:               k.Kind,
			GeneratedSecret:    k.GeneratedSecret,
			SuppliedCredential: k.SuppliedCredential,
			Services:           make([]apiv2.EventDestinationKindService, 0, len(k.Services)),
		}
		for _, s := range k.Services {
			kind.Services = append(kind.Services, apiv2.EventDestinationKindService{
				Id: s.ID, Label: s.Label, Category: s.Category, UrlFormat: s.URLFormat, DocsPath: s.DocsPath,
			})
		}
		resp.Kinds = append(resp.Kinds, kind)
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// canManageDestinations reports whether the caller may change destinations,
// and so see their settings: a destination's settings may carry a
// credential (a webhook URL path, say).
func canManageDestinations(r *http.Request) bool {
	return jwtassertion.HoldsAnyScope(r.Context(), rbac.EventsManage)
}

func (c *eventsController) ListDestinations(w http.ResponseWriter, r *http.Request) {
	list, stats, err := c.destinations.List(r.Context(), middleware.OUIDFromRequest(r))
	if err != nil {
		writeEventsError(w, r, err, "Failed to list event destinations")
		return
	}
	full := canManageDestinations(r)
	resp := apiv2.EventDestinationListResponse{Destinations: make([]apiv2.EventDestinationResponse, 0, len(list))}
	for i := range list {
		resp.Destinations = append(resp.Destinations, c.toDestinationResponse(&list[i], stats[list[i].ID], full))
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

func (c *eventsController) CreateDestination(w http.ResponseWriter, r *http.Request) {
	in, ok := decodeDestinationRequest(w, r)
	if !ok {
		return
	}
	d, secret, err := c.destinations.Create(r.Context(), middleware.OUIDFromRequest(r), in)
	if err != nil {
		writeEventsError(w, r, err, "Failed to add event destination")
		return
	}
	resp := c.toDestinationResponse(d, repositories.DestinationStats{}, true)
	if secret != "" {
		resp.Secret = &secret
	}
	httpx.WriteSuccessResponse(w, http.StatusCreated, resp)
}

// destinationID parses the destination path parameter, answering 404 when
// it is not an ID.
func destinationID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue(PathParamEventDestinationID))
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Event destination not found")
		return uuid.Nil, false
	}
	return id, true
}

func (c *eventsController) GetDestination(w http.ResponseWriter, r *http.Request) {
	id, ok := destinationID(w, r)
	if !ok {
		return
	}
	ouID := middleware.OUIDFromRequest(r)
	d, err := c.destinations.Get(r.Context(), ouID, id)
	if err != nil {
		writeEventsError(w, r, err, "Failed to get event destination")
		return
	}
	using, err := c.destinations.Usage(r.Context(), ouID, id)
	if err != nil {
		writeEventsError(w, r, err, "Failed to get event destination")
		return
	}
	stats, err := c.destinations.Stats(r.Context(), ouID, d.ID)
	if err != nil {
		writeEventsError(w, r, err, "Failed to get event destination")
		return
	}
	resp := c.toDestinationResponse(d, stats, canManageDestinations(r))
	resp.Subscriptions = make([]apiv2.EventSubscriptionRef, 0, len(using))
	for i := range using {
		resp.Subscriptions = append(resp.Subscriptions, toSubscriptionRef(&using[i]))
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

func (c *eventsController) UpdateDestination(w http.ResponseWriter, r *http.Request) {
	id, ok := destinationID(w, r)
	if !ok {
		return
	}
	in, ok := decodeDestinationRequest(w, r)
	if !ok {
		return
	}
	ouID := middleware.OUIDFromRequest(r)
	d, err := c.destinations.Update(r.Context(), ouID, id, in)
	if err != nil {
		writeEventsError(w, r, err, "Failed to update event destination")
		return
	}
	stats, err := c.destinations.Stats(r.Context(), ouID, d.ID)
	if err != nil {
		writeEventsError(w, r, err, "Failed to update event destination")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, c.toDestinationResponse(d, stats, true))
}

func (c *eventsController) DeleteDestination(w http.ResponseWriter, r *http.Request) {
	id, ok := destinationID(w, r)
	if !ok {
		return
	}
	if err := c.destinations.Delete(r.Context(), middleware.OUIDFromRequest(r), id); err != nil {
		writeEventsError(w, r, err, "Failed to delete event destination")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *eventsController) RotateDestinationSecret(w http.ResponseWriter, r *http.Request) {
	id, ok := destinationID(w, r)
	if !ok {
		return
	}
	secret, err := c.destinations.RotateSecret(r.Context(), middleware.OUIDFromRequest(r), id)
	if err != nil {
		writeEventsError(w, r, err, "Failed to rotate event destination secret")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, apiv2.EventDestinationSecretResponse{Secret: secret})
}

func (c *eventsController) TestDestination(w http.ResponseWriter, r *http.Request) {
	id, ok := destinationID(w, r)
	if !ok {
		return
	}
	result, err := c.destinations.Test(r.Context(), middleware.OUIDFromRequest(r), id)
	if err != nil {
		writeEventsError(w, r, err, "Failed to send test event")
		return
	}
	resp := apiv2.EventDestinationTestResponse{Delivered: result.Delivered}
	if result.StatusCode != 0 {
		code := int32(result.StatusCode)
		resp.StatusCode = &code
	}
	if result.Error != "" {
		resp.Error = &result.Error
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

func (c *eventsController) ForScope(scope string) EventScopeHandlers {
	target := func(r *http.Request) repositories.EventTarget {
		t := repositories.EventTarget{OUID: middleware.OUIDFromRequest(r), Scope: scope}
		if scope != models.EventScopeOrg {
			t.ProjectName = r.PathValue(utils.PathParamProjName)
		}
		if scope == models.EventScopeAgent {
			t.AgentName = r.PathValue(utils.PathParamAgentName)
		}
		return t
	}
	withID := func(fn func(w http.ResponseWriter, r *http.Request, t repositories.EventTarget, id uuid.UUID)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			id, err := uuid.Parse(r.PathValue(PathParamEventSubscriptionID))
			if err != nil {
				httpx.WriteErrorResponse(w, http.StatusNotFound, "Event subscription not found")
				return
			}
			fn(w, r, target(r), id)
		}
	}
	// respond writes one subscription with its destination and counts. After
	// a create or update (saved) the change is already committed, so failing
	// to load the rest only logs: a client retrying a 500 would create the
	// subscription twice.
	respond := func(
		w http.ResponseWriter, r *http.Request, t repositories.EventTarget, status int, sub *models.EventSubscription, saved bool,
	) {
		detail, err := c.subscriptions.Describe(r.Context(), t, sub)
		if err != nil {
			if !saved {
				writeEventsError(w, r, err, "Failed to load event subscription")
				return
			}
			logger.GetLogger(r.Context()).Error("Failed to load a saved event subscription's destination and counts",
				"subscription", sub.ID, "error", err)
			detail = &services.SubscriptionDetail{}
		}
		stats := map[uuid.UUID]repositories.DestinationStats{}
		if detail.Destination != nil {
			stats[detail.Destination.ID] = detail.DestinationStats
		}
		httpx.WriteSuccessResponse(w, status, c.toSubscriptionResponse(sub, detail.Destination, stats, detail.Counts))
	}

	h := EventScopeHandlers{
		ListSubscriptions: func(w http.ResponseWriter, r *http.Request) {
			list, err := c.subscriptions.List(r.Context(), target(r))
			if err != nil {
				writeEventsError(w, r, err, "Failed to list event subscriptions")
				return
			}
			resp := apiv2.EventSubscriptionListResponse{
				Subscriptions: make([]apiv2.EventSubscriptionResponse, 0, len(list.Own)),
				Inherited:     make([]apiv2.EventSubscriptionResponse, 0, len(list.Inherited)),
			}
			for i := range list.Own {
				s := &list.Own[i]
				resp.Subscriptions = append(resp.Subscriptions, c.toSubscriptionResponse(
					s, list.Destinations[s.DestinationID], list.DestinationStats, list.Counts[s.ID],
				))
			}
			for i := range list.Inherited {
				s := &list.Inherited[i]
				resp.Inherited = append(resp.Inherited, c.toSubscriptionResponse(
					s, list.Destinations[s.DestinationID], list.DestinationStats, list.Counts[s.ID],
				))
			}
			httpx.WriteSuccessResponse(w, http.StatusOK, resp)
		},
		CreateSubscription: func(w http.ResponseWriter, r *http.Request) {
			in, ok := decodeSubscriptionRequest(w, r)
			if !ok {
				return
			}
			t := target(r)
			sub, err := c.subscriptions.Create(r.Context(), t, in)
			if err != nil {
				writeEventsError(w, r, err, "Failed to create event subscription")
				return
			}
			respond(w, r, t, http.StatusCreated, sub, true)
		},
		GetSubscription: withID(func(w http.ResponseWriter, r *http.Request, t repositories.EventTarget, id uuid.UUID) {
			sub, err := c.subscriptions.Get(r.Context(), t, id)
			if err != nil {
				writeEventsError(w, r, err, "Failed to get event subscription")
				return
			}
			respond(w, r, t, http.StatusOK, sub, false)
		}),
		UpdateSubscription: withID(func(w http.ResponseWriter, r *http.Request, t repositories.EventTarget, id uuid.UUID) {
			in, ok := decodeSubscriptionRequest(w, r)
			if !ok {
				return
			}
			sub, err := c.subscriptions.Update(r.Context(), t, id, in)
			if err != nil {
				writeEventsError(w, r, err, "Failed to update event subscription")
				return
			}
			respond(w, r, t, http.StatusOK, sub, true)
		}),
		DeleteSubscription: withID(func(w http.ResponseWriter, r *http.Request, t repositories.EventTarget, id uuid.UUID) {
			if err := c.subscriptions.Delete(r.Context(), t, id); err != nil {
				writeEventsError(w, r, err, "Failed to delete event subscription")
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}),
		ListDeliveries: func(w http.ResponseWriter, r *http.Request) {
			q, ok := parseDeliveryQuery(w, r)
			if !ok {
				return
			}
			log, err := c.subscriptions.Deliveries(r.Context(), target(r), q)
			if err != nil {
				writeEventsError(w, r, err, "Failed to list event deliveries")
				return
			}
			resp := apiv2.EventDeliveryListResponse{
				Deliveries: make([]apiv2.EventDeliveryResponse, 0, len(log.Deliveries)),
				Total:      int32(log.Total),
			}
			for i := range log.Deliveries {
				resp.Deliveries = append(resp.Deliveries, c.toDeliveryResponse(&log.Deliveries[i], log))
			}
			httpx.WriteSuccessResponse(w, http.StatusOK, resp)
		},
	}
	if scope != models.EventScopeOrg {
		h.AvailableDestinations = func(w http.ResponseWriter, r *http.Request) {
			t := target(r)
			if err := c.subscriptions.CheckTarget(r.Context(), t); err != nil {
				writeEventsError(w, r, err, "Failed to list event destinations")
				return
			}
			list, stats, err := c.destinations.Available(r.Context(), t.OUID, t.ProjectName)
			if err != nil {
				writeEventsError(w, r, err, "Failed to list event destinations")
				return
			}
			resp := apiv2.EventDestinationSummaryListResponse{
				Destinations: make([]apiv2.EventDestinationSummary, 0, len(list)),
			}
			for i := range list {
				resp.Destinations = append(resp.Destinations, c.toDestinationSummary(&list[i], stats[list[i].ID]))
			}
			httpx.WriteSuccessResponse(w, http.StatusOK, resp)
		}
	}
	return h
}

func decodeDestinationRequest(w http.ResponseWriter, r *http.Request) (services.EventDestinationInput, bool) {
	var req apiv2.EventDestinationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return services.EventDestinationInput{}, false
	}
	cfg, err := json.Marshal(req.Config)
	if err != nil || req.Config == nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "config must be an object")
		return services.EventDestinationInput{}, false
	}
	in := services.EventDestinationInput{
		Name:         req.Name,
		Kind:         req.Kind,
		Config:       cfg,
		Availability: req.Availability,
		Projects:     req.Projects,
	}
	if req.Description != nil {
		in.Description = *req.Description
	}
	if req.Handle != nil {
		in.Handle = *req.Handle
	}
	if in.Projects == nil {
		in.Projects = []string{}
	}
	return in, true
}

func decodeSubscriptionRequest(w http.ResponseWriter, r *http.Request) (services.EventSubscriptionInput, bool) {
	var req apiv2.EventSubscriptionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return services.EventSubscriptionInput{}, false
	}
	destination, err := uuid.Parse(req.DestinationId)
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "destinationId must be the ID of an event destination")
		return services.EventSubscriptionInput{}, false
	}
	in := services.EventSubscriptionInput{
		Name:          req.Name,
		DestinationID: destination,
		EventTypes:    req.EventTypes,
		Environments:  req.Environments,
		Enabled:       req.Enabled == nil || *req.Enabled,
	}
	if req.Description != nil {
		in.Description = *req.Description
	}
	if in.EventTypes == nil {
		in.EventTypes = []string{}
	}
	if in.Environments == nil {
		in.Environments = []string{}
	}
	return in, true
}

// parseDeliveryQuery reads a delivery log's filters and paging.
func parseDeliveryQuery(w http.ResponseWriter, r *http.Request) (services.DeliveryQuery, bool) {
	query := r.URL.Query()
	q := services.DeliveryQuery{Status: query.Get("status")}
	for name, dst := range map[string]*int{"limit": &q.Limit, "offset": &q.Offset} {
		raw := query.Get(name)
		if raw == "" {
			continue
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || (name == "limit" && n < 1) {
			httpx.WriteErrorResponse(w, http.StatusBadRequest, name+" must be a non-negative integer, and limit at least 1")
			return q, false
		}
		*dst = n
	}
	for name, dst := range map[string]**uuid.UUID{"destinationId": &q.DestinationID, "subscriptionId": &q.SubscriptionID} {
		raw := query.Get(name)
		if raw == "" {
			continue
		}
		id, err := uuid.Parse(raw)
		if err != nil {
			httpx.WriteErrorResponse(w, http.StatusBadRequest, name+" must be an ID")
			return q, false
		}
		*dst = &id
	}
	return q, true
}

func writeEventsError(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	// A module hook refused the change, with a status and message for the caller.
	var rejected *modkit.Error
	switch {
	case errors.As(err, &rejected):
		httpx.WriteErrorResponse(w, rejected.Status, rejected.Message)
	case errors.Is(err, utils.ErrEventDestinationNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Event destination not found")
	case errors.Is(err, utils.ErrEventSubscriptionNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Event subscription not found")
	case errors.Is(err, utils.ErrProjectNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Project not found")
	case errors.Is(err, utils.ErrAgentNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Agent not found")
	case errors.Is(err, httpx.ErrConflict):
		httpx.WriteErrorResponse(w, http.StatusConflict, "Destination changed concurrently; reload and retry")
	case errors.Is(err, utils.ErrEventDestinationInUse):
		httpx.WriteErrorResponse(w, http.StatusConflict, err.Error())
	case errors.Is(err, utils.ErrEventDestinationNameTaken):
		httpx.WriteErrorResponse(w, http.StatusConflict, "An event destination with this name already exists")
	case errors.Is(err, utils.ErrEventDestinationHandleTaken):
		httpx.WriteErrorResponse(w, http.StatusConflict, "An event destination with this handle already exists")
	case errors.Is(err, httpx.ErrInvalidInput):
		httpx.WriteErrorResponse(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, audit.ErrRecorderUnavailable):
		logger.GetLogger(r.Context()).Error(fallback, "error", err)
		httpx.WriteErrorResponse(w, http.StatusServiceUnavailable, "Audit trail unavailable; the change was not applied")
	default:
		logger.GetLogger(r.Context()).Error(fallback, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, fallback)
	}
}

func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (c *eventsController) toDestinationResponse(
	d *models.EventDestination, stats repositories.DestinationStats, fullConfig bool,
) apiv2.EventDestinationResponse {
	raw := d.Config
	if !fullConfig {
		raw = c.destinations.RedactedConfig(d)
	}
	cfg := map[string]interface{}{}
	_ = json.Unmarshal(raw, &cfg)
	resp := apiv2.EventDestinationResponse{
		Id:                  d.ID.String(),
		Handle:              d.Handle,
		Name:                d.Name,
		Description:         d.Description,
		Kind:                d.Kind,
		Service:             optionalString(c.destinations.Service(d)),
		Config:              cfg,
		Availability:        d.Availability,
		Projects:            d.Projects,
		UsedBy:              int32(stats.UsedBy),
		LastDeliveryAt:      stats.LastDeliveryAt,
		Health:              services.DestinationHealthOf(stats),
		ConsecutiveFailures: int32(stats.ConsecutiveFailures),
		CreatedBy:           d.CreatedBy,
		CreatedAt:           d.CreatedAt,
		UpdatedAt:           d.UpdatedAt,
	}
	if resp.Projects == nil {
		resp.Projects = []string{}
	}
	return resp
}

func (c *eventsController) toDestinationSummary(
	d *models.EventDestination, stats repositories.DestinationStats,
) apiv2.EventDestinationSummary {
	return apiv2.EventDestinationSummary{
		Id:      d.ID.String(),
		Handle:  d.Handle,
		Name:    d.Name,
		Kind:    d.Kind,
		Service: optionalString(c.destinations.Service(d)),
		Health:  services.DestinationHealthOf(stats),
	}
}

func toSubscriptionRef(s *models.EventSubscription) apiv2.EventSubscriptionRef {
	return apiv2.EventSubscriptionRef{
		Id:          s.ID.String(),
		Name:        s.Name,
		Scope:       s.Scope,
		ProjectName: optionalString(s.ProjectName),
		AgentName:   optionalString(s.AgentName),
	}
}

func toDeliveryCounts(byStatus map[string]int) apiv2.EventDeliveryCounts {
	return apiv2.EventDeliveryCounts{
		Delivered: int32(byStatus[models.EventDeliveryDelivered]),
		Failed:    int32(byStatus[models.EventDeliveryFailed]),
		Pending:   int32(byStatus[models.EventDeliveryPending]),
		Skipped:   int32(byStatus[models.EventDeliverySkipped]),
	}
}

func (c *eventsController) toSubscriptionResponse(
	s *models.EventSubscription, d *models.EventDestination,
	stats map[uuid.UUID]repositories.DestinationStats, counts map[string]int,
) apiv2.EventSubscriptionResponse {
	resp := apiv2.EventSubscriptionResponse{
		Id:           s.ID.String(),
		Scope:        s.Scope,
		ProjectName:  s.ProjectName,
		AgentName:    s.AgentName,
		Name:         s.Name,
		Description:  s.Description,
		EventTypes:   s.EventTypes,
		Environments: s.Environments,
		Enabled:      s.Enabled,
		CreatedBy:    s.CreatedBy,
		CreatedAt:    s.CreatedAt,
		UpdatedAt:    s.UpdatedAt,
		Last24h:      toDeliveryCounts(counts),
	}
	if d != nil {
		resp.Destination = c.toDestinationSummary(d, stats[d.ID])
	} else {
		resp.Destination = apiv2.EventDestinationSummary{
			Id: s.DestinationID.String(), Name: "Unknown destination", Health: services.DestinationIdle,
		}
	}
	if resp.EventTypes == nil {
		resp.EventTypes = []string{}
	}
	if resp.Environments == nil {
		resp.Environments = []string{}
	}
	return resp
}

func (c *eventsController) toDeliveryResponse(d *models.EventDelivery, log *services.DeliveryLog) apiv2.EventDeliveryResponse {
	resp := apiv2.EventDeliveryResponse{
		Id:            d.ID.String(),
		EventId:       d.EventID,
		EventType:     d.EventType,
		EventScope:    d.EventScope,
		ProjectName:   optionalString(d.ProjectName),
		AgentName:     optionalString(d.AgentName),
		Environment:   optionalString(d.Environment),
		Subscriptions: make([]apiv2.EventSubscriptionRef, 0, len(d.SubscriptionIDs)),
		Status:        d.Status,
		Attempts:      int32(d.Attempts),
		LastError:     optionalString(d.LastError),
		DeliveredAt:   d.DeliveredAt,
		CreatedAt:     d.CreatedAt,
		UpdatedAt:     d.UpdatedAt,
	}
	if dest, ok := log.Destinations[d.DestinationID]; ok {
		summary := c.toDestinationSummary(dest, log.DestinationStats[dest.ID])
		resp.Destination = &summary
	}
	for _, raw := range d.SubscriptionIDs {
		id, err := uuid.Parse(raw)
		if err != nil {
			continue
		}
		// A subscription deleted since is left out.
		if s, ok := log.Subscriptions[id]; ok {
			resp.Subscriptions = append(resp.Subscriptions, toSubscriptionRef(s))
		}
	}
	if d.ResponseCode != nil {
		code := int32(*d.ResponseCode)
		resp.ResponseCode = &code
	}
	return resp
}
