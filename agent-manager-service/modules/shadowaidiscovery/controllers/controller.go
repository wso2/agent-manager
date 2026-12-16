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

// Package controllers serves Shadow AI Discovery's routes, under /api/v1/shadow-ai-discovery. It is main's
// controllers/shadow_agent_controller.go, ported to the module: the organization is the caller's (modkit.OrgID), and
// the types are the API spec's (pkg/apiv1).
package controllers

import (
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/models"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/services"
	sa "github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/shadowagents"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// Path parameters of the Shadow AI Discovery routes.
const (
	PathParamShadowConnectionID = "connectionId"
	PathParamShadowScanID       = "scanId"
	PathParamShadowFindingID    = "findingId"
)

// ShadowAgentController serves Shadow AI Discovery: platform connections,
// scans, and the unmanaged agents they found.
type ShadowAgentController interface {
	ListProviders(w http.ResponseWriter, r *http.Request)
	GetSummary(w http.ResponseWriter, r *http.Request)
	ListConnections(w http.ResponseWriter, r *http.Request)
	CreateConnection(w http.ResponseWriter, r *http.Request)
	GetConnection(w http.ResponseWriter, r *http.Request)
	UpdateConnection(w http.ResponseWriter, r *http.Request)
	DeleteConnection(w http.ResponseWriter, r *http.Request)
	TestConnection(w http.ResponseWriter, r *http.Request)
	CancelScan(w http.ResponseWriter, r *http.Request)
	ListScans(w http.ResponseWriter, r *http.Request)
	CreateScan(w http.ResponseWriter, r *http.Request)
	GetScan(w http.ResponseWriter, r *http.Request)
	ClearScans(w http.ResponseWriter, r *http.Request)
	DeleteScan(w http.ResponseWriter, r *http.Request)
	ListFindings(w http.ResponseWriter, r *http.Request)
	GetFinding(w http.ResponseWriter, r *http.Request)
	DeleteFinding(w http.ResponseWriter, r *http.Request)
	DeleteFindings(w http.ResponseWriter, r *http.Request)
}

type shadowAgentController struct {
	svc services.ShadowAgentService
	// ensureOrg creates the caller's organization in the core, if no core
	// route has yet, before its first connection is stored.
	ensureOrg func(r *http.Request, orgID string) error
	log       *slog.Logger
}

// NewShadowAgentController creates a ShadowAgentController.
func NewShadowAgentController(
	svc services.ShadowAgentService, ensureOrg func(r *http.Request, orgID string) error, log *slog.Logger,
) ShadowAgentController {
	return &shadowAgentController{svc: svc, ensureOrg: ensureOrg, log: log}
}

func (c *shadowAgentController) ListProviders(w http.ResponseWriter, _ *http.Request) {
	providers := sa.Providers()
	resp := apiv1.ShadowProviderListResponse{
		Providers: make([]apiv1.ShadowProviderSpec, 0, len(providers)),
		Signals:   []apiv1.ShadowSignalDefinition{},
	}
	for _, p := range providers {
		ps := apiv1.ShadowProviderSpec{
			Provider: p.Provider, DisplayName: p.DisplayName, Description: p.Description,
			Endpoints: []apiv1.ShadowEndpointSpec{}, Fields: []apiv1.ShadowFieldSpec{},
			Permissions: []apiv1.ShadowPermissionSpec{}, Docs: append([]string{}, p.Docs...),
			Capabilities: []apiv1.ShadowCapabilitySpec{},
		}
		if len(p.NotListed) > 0 {
			ps.NotListed = append([]string{}, p.NotListed...)
		}
		if len(p.SetupSteps) > 0 {
			ps.SetupSteps = append([]string{}, p.SetupSteps...)
		}
		if p.FileUpload {
			upload := true
			ps.FileUpload = &upload
		}
		for _, f := range p.InventoryFields {
			ps.InventoryFields = append(ps.InventoryFields, apiv1.ShadowInventoryField{
				Name: f.Name, Required: f.Required, Description: f.Description, Example: f.Example,
			})
		}
		if p.SourceHost {
			src := true
			ps.SourceHost = &src
		}
		if choice, ok := sa.CredentialChoiceOf(p.Provider); ok {
			ps.CredentialChoice = &apiv1.ShadowCredentialChoice{Fields: append([]string{}, choice.Fields...), Message: choice.Message}
		}
		for _, c := range sa.Capabilities(p.Provider) {
			ps.Capabilities = append(ps.Capabilities, apiv1.ShadowCapabilitySpec{
				Key: c.Key, Title: c.Title, Description: c.Description,
				Signals: append([]string{}, c.Signals...), Needs: append([]string{}, c.Needs...),
			})
		}
		for _, e := range p.Endpoints {
			es := apiv1.ShadowEndpointSpec{
				Key: e.Key, Label: e.Label, Default: e.Default,
				Placeholders: append([]string{}, e.Placeholders...), Option: optionalString(e.Option),
				FillFrom: optionalString(e.FillFrom), Help: optionalString(e.Help),
			}
			if len(e.FillExclude) > 0 {
				es.FillExclude = append([]string{}, e.FillExclude...)
			}
			if len(e.FillValues) > 0 {
				es.FillValues = append([]string{}, e.FillValues...)
			}
			if e.Advanced {
				adv := true
				es.Advanced = &adv
			}
			ps.Endpoints = append(ps.Endpoints, es)
		}
		for _, f := range p.Fields {
			fs := apiv1.ShadowFieldSpec{
				Key: f.Key, Label: f.Label, Kind: f.Kind, Required: f.Required,
				Placeholder: optionalString(f.Placeholder), Help: optionalString(f.Help), Option: optionalString(f.Option),
			}
			if f.Recommended {
				rec := true
				fs.Recommended = &rec
			}
			fs.Section = optionalString(f.Section)
			if f.Advanced {
				adv := true
				fs.Advanced = &adv
			}
			if f.Kind == sa.FieldCheckbox {
				b := f.DefaultBool
				fs.DefaultBool = &b
			}
			ps.Fields = append(ps.Fields, fs)
		}
		for _, perm := range p.Permissions {
			pp := apiv1.ShadowPermissionSpec{
				Title: perm.Title, Items: append([]string{}, perm.Items...),
				Policy: optionalString(perm.Policy), Note: optionalString(perm.Note),
				Summary: optionalString(perm.Summary),
			}
			if len(perm.Reads) > 0 {
				pp.Reads = append([]string{}, perm.Reads...)
			}
			ps.Permissions = append(ps.Permissions, pp)
		}
		resp.Providers = append(resp.Providers, ps)
	}
	for _, d := range sa.Defs() {
		resp.Signals = append(resp.Signals, apiv1.ShadowSignalDefinition{
			Code: d.Code, Provider: d.Provider, Name: d.Name, Condition: d.Condition,
		})
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

func (c *shadowAgentController) GetSummary(w http.ResponseWriter, r *http.Request) {
	sum, latest, err := c.svc.Summary(r.Context(), modkit.OrgID(r.Context()))
	if err != nil {
		c.writeShadowError(w, r, err, "Failed to summarize shadow agents")
		return
	}
	resp := apiv1.ShadowAgentSummary{
		TotalFindings: int32(sum.Total), //nolint:gosec // bounded by row counts
		ByProvider:    toInt32Map(sum.ByProvider),
		Onboarded:     int32(sum.Onboarded),   //nolint:gosec // bounded by row counts
		Connections:   int32(sum.Connections), //nolint:gosec // bounded by the per-org limit
	}
	if latest != nil {
		s := toShadowScanResponse(latest, false)
		resp.LatestScan = &s
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// ---- connections ----

func shadowConnectionID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue(PathParamShadowConnectionID))
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Connection not found")
		return uuid.Nil, false
	}
	return id, true
}

func (c *shadowAgentController) ListConnections(w http.ResponseWriter, r *http.Request) {
	list, err := c.svc.ListConnections(r.Context(), modkit.OrgID(r.Context()))
	if err != nil {
		c.writeShadowError(w, r, err, "Failed to list connections")
		return
	}
	resp := apiv1.ShadowConnectionListResponse{Connections: make([]apiv1.ShadowConnectionResponse, 0, len(list))}
	for i := range list {
		resp.Connections = append(resp.Connections, toShadowConnectionResponse(&list[i]))
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

func decodeShadowConnectionRequest(w http.ResponseWriter, r *http.Request) (services.ShadowConnectionInput, bool) {
	var req apiv1.ShadowConnectionRequest
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return services.ShadowConnectionInput{}, false
	}
	in := services.ShadowConnectionInput{
		Name: req.Name, Provider: req.Provider, Settings: req.Settings, RemoveSecrets: req.RemoveSecrets,
	}
	if req.Endpoints != nil {
		in.Endpoints = *req.Endpoints
	}
	if in.Settings == nil {
		in.Settings = map[string]interface{}{}
	}
	return in, true
}

func (c *shadowAgentController) CreateConnection(w http.ResponseWriter, r *http.Request) {
	in, ok := decodeShadowConnectionRequest(w, r)
	if !ok {
		return
	}
	orgID := modkit.OrgID(r.Context())
	if err := c.ensureOrg(r, orgID); err != nil {
		c.writeShadowError(w, r, err, "Failed to add the connection")
		return
	}
	v, err := c.svc.CreateConnection(r.Context(), orgID, in)
	if err != nil {
		c.writeShadowError(w, r, err, "Failed to add the connection")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusCreated, toShadowConnectionResponse(v))
}

func (c *shadowAgentController) GetConnection(w http.ResponseWriter, r *http.Request) {
	id, ok := shadowConnectionID(w, r)
	if !ok {
		return
	}
	v, err := c.svc.GetConnection(r.Context(), modkit.OrgID(r.Context()), id)
	if err != nil {
		c.writeShadowError(w, r, err, "Failed to get the connection")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, toShadowConnectionResponse(v))
}

func (c *shadowAgentController) UpdateConnection(w http.ResponseWriter, r *http.Request) {
	id, ok := shadowConnectionID(w, r)
	if !ok {
		return
	}
	in, ok := decodeShadowConnectionRequest(w, r)
	if !ok {
		return
	}
	v, err := c.svc.UpdateConnection(r.Context(), modkit.OrgID(r.Context()), id, in)
	if err != nil {
		c.writeShadowError(w, r, err, "Failed to update the connection")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, toShadowConnectionResponse(v))
}

func (c *shadowAgentController) DeleteConnection(w http.ResponseWriter, r *http.Request) {
	id, ok := shadowConnectionID(w, r)
	if !ok {
		return
	}
	if err := c.svc.DeleteConnection(r.Context(), modkit.OrgID(r.Context()), id); err != nil {
		c.writeShadowError(w, r, err, "Failed to delete the connection")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *shadowAgentController) TestConnection(w http.ResponseWriter, r *http.Request) {
	id, ok := shadowConnectionID(w, r)
	if !ok {
		return
	}
	res, err := c.svc.TestConnection(r.Context(), modkit.OrgID(r.Context()), id)
	if err != nil {
		c.writeShadowError(w, r, err, "Failed to test the connection")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, toShadowConnectionTest(*res))
}

// ---- scans ----

func (c *shadowAgentController) ListScans(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, offset := 20, 0
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "limit must be between 1 and 100")
			return
		}
		limit = n
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > math.MaxInt32 {
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "offset is out of range")
			return
		}
		offset = n
	}
	list, total, err := c.svc.ListScans(r.Context(), modkit.OrgID(r.Context()), limit, offset)
	if err != nil {
		c.writeShadowError(w, r, err, "Failed to list scans")
		return
	}
	resp := apiv1.ShadowScanListResponse{
		Scans:  make([]apiv1.ShadowScanResponse, 0, len(list)),
		Total:  int32(total),  //nolint:gosec // bounded by row counts
		Limit:  int32(limit),  //nolint:gosec // validated above
		Offset: int32(offset), //nolint:gosec // validated above
	}
	for i := range list {
		resp.Scans = append(resp.Scans, toShadowScanResponse(&list[i], false))
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

func (c *shadowAgentController) CreateScan(w http.ResponseWriter, r *http.Request) {
	var req apiv1.ShadowScanRequest
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
			return
		}
	}
	ids := make([]uuid.UUID, 0, len(req.ConnectionIds))
	for _, s := range req.ConnectionIds {
		id, err := uuid.Parse(s)
		if err != nil {
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "connectionIds must be connection IDs")
			return
		}
		ids = append(ids, id)
	}
	scan, err := c.svc.CreateScan(r.Context(), modkit.OrgID(r.Context()), ids)
	if err != nil {
		c.writeShadowError(w, r, err, "Failed to start the scan")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusAccepted, toShadowScanResponse(scan, false))
}

func (c *shadowAgentController) GetScan(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue(PathParamShadowScanID))
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Scan not found")
		return
	}
	scan, err := c.svc.GetScan(r.Context(), modkit.OrgID(r.Context()), id)
	if err != nil {
		c.writeShadowError(w, r, err, "Failed to get the scan")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, toShadowScanResponse(scan, true))
}

// CancelScan cancels a pending, queued or running scan.
func (c *shadowAgentController) CancelScan(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue(PathParamShadowScanID))
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Scan not found")
		return
	}
	scan, err := c.svc.CancelScan(r.Context(), modkit.OrgID(r.Context()), id)
	if err != nil {
		c.writeShadowError(w, r, err, "Failed to cancel the scan")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, toShadowScanResponse(scan, false))
}

// ClearScans deletes the org's finished scans. A queued or running scan is
// kept, and findings are not changed.
func (c *shadowAgentController) ClearScans(w http.ResponseWriter, r *http.Request) {
	n, err := c.svc.ClearScans(r.Context(), modkit.OrgID(r.Context()))
	if err != nil {
		c.writeShadowError(w, r, err, "Failed to clear the scans")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, apiv1.ShadowScanClearResponse{Deleted: int32(n)}) //nolint:gosec // bounded by row counts
}

// DeleteScan deletes one finished scan. A pending, queued or running scan
// must be cancelled first, and findings are not changed.
func (c *shadowAgentController) DeleteScan(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue(PathParamShadowScanID))
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Scan not found")
		return
	}
	if err := c.svc.DeleteScan(r.Context(), modkit.OrgID(r.Context()), id); err != nil {
		c.writeShadowError(w, r, err, "Failed to delete the scan")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- findings ----

func shadowFindingID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue(PathParamShadowFindingID))
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Agent not found")
		return uuid.Nil, false
	}
	return id, true
}

func (c *shadowAgentController) ListFindings(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := repositories.ShadowFindingFilter{
		Provider: q.Get("provider"), Search: q.Get("search"), Limit: 50,
	}
	switch v := q.Get("onboarded"); v {
	case "":
	case "true", "false":
		on := v == "true"
		f.Onboarded = &on
	default:
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "onboarded must be true or false")
		return
	}
	if v := q.Get("connectionId"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "connectionId must be a connection ID")
			return
		}
		f.ConnectionID = &id
	}
	if v := q.Get("scanId"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "scanId must be a scan ID")
			return
		}
		f.ScanID = &id
	}
	for name, dst := range map[string]*int{"limit": &f.Limit, "offset": &f.Offset} {
		if v := q.Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || (name == "limit" && (n < 1 || n > 200)) {
				httpx.WriteErrorResponse(w, http.StatusBadRequest, name+" is out of range")
				return
			}
			*dst = n
		}
	}
	rows, total, err := c.svc.ListFindings(r.Context(), modkit.OrgID(r.Context()), f)
	if err != nil {
		c.writeShadowError(w, r, err, "Failed to list the agents")
		return
	}
	resp := apiv1.ShadowFindingListResponse{
		Findings: make([]apiv1.ShadowFindingSummary, 0, len(rows)),
		Total:    int32(total),    //nolint:gosec // bounded by row counts
		Limit:    int32(f.Limit),  //nolint:gosec // validated above
		Offset:   int32(f.Offset), //nolint:gosec // validated above
	}
	for i := range rows {
		resp.Findings = append(resp.Findings, toShadowFindingSummary(&rows[i]))
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

func (c *shadowAgentController) GetFinding(w http.ResponseWriter, r *http.Request) {
	id, ok := shadowFindingID(w, r)
	if !ok {
		return
	}
	v, err := c.svc.GetFinding(r.Context(), modkit.OrgID(r.Context()), id)
	if err != nil {
		c.writeShadowError(w, r, err, "Failed to get the agent")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, toShadowFindingDetail(v))
}

// DeleteFinding deletes an agent on every connection that found it.
func (c *shadowAgentController) DeleteFinding(w http.ResponseWriter, r *http.Request) {
	id, ok := shadowFindingID(w, r)
	if !ok {
		return
	}
	if err := c.svc.DeleteFinding(r.Context(), modkit.OrgID(r.Context()), id); err != nil {
		c.writeShadowError(w, r, err, "Failed to delete the agent")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DeleteFindings deletes every agent of the org. Platforms and scans are kept.
func (c *shadowAgentController) DeleteFindings(w http.ResponseWriter, r *http.Request) {
	n, err := c.svc.DeleteFindings(r.Context(), modkit.OrgID(r.Context()))
	if err != nil {
		c.writeShadowError(w, r, err, "Failed to delete the agents")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, apiv1.ShadowFindingClearResponse{Deleted: int32(n)}) //nolint:gosec // bounded by row counts
}

// ---- errors ----

func (c *shadowAgentController) writeShadowError(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	switch {
	case errors.Is(err, models.ErrShadowConnectionNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Connection not found")
	case errors.Is(err, models.ErrShadowScanNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Scan not found")
	case errors.Is(err, models.ErrShadowFindingNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Agent not found")
	case errors.Is(err, models.ErrShadowConnectionNameTaken):
		httpx.WriteErrorResponse(w, http.StatusConflict, "A connection with this name already exists")
	case errors.Is(err, models.ErrShadowScanInProgress):
		httpx.WriteErrorResponse(w, http.StatusConflict, "A scan is already queued or running")
	case errors.Is(err, models.ErrShadowScanNotPending), errors.Is(err, models.ErrShadowScanSuperseded),
		errors.Is(err, models.ErrShadowScanTokenExpired), errors.Is(err, models.ErrShadowScanFinished),
		errors.Is(err, models.ErrShadowScanActive):
		httpx.WriteErrorResponse(w, http.StatusConflict, err.Error())
	case errors.Is(err, models.ErrShadowNoConnections):
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Add a platform before running a scan")
	case errors.Is(err, models.ErrInvalidInput):
		httpx.WriteErrorResponse(w, http.StatusBadRequest, err.Error())
	default:
		c.log.Error(fallback, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, fallback)
	}
}

// ---- mapping ----

func toInt32Map(m map[string]int) map[string]int32 {
	out := make(map[string]int32, len(m))
	for k, v := range m {
		out[k] = int32(v) //nolint:gosec // bounded by row counts
	}
	return out
}

func toShadowConnectionResponse(v *services.ShadowConnectionView) apiv1.ShadowConnectionResponse {
	c := v.Connection
	resp := apiv1.ShadowConnectionResponse{
		Id: c.ID.String(), Name: c.Name, Provider: c.Provider,
		Endpoints: c.Config.Endpoints, Settings: v.Settings, SecretHints: c.SecretHints,
		EndpointWarnings: v.EndpointWarnings, LastTestedAt: c.LastTestedAt, LastUploadAt: c.LastUploadAt,
		CreatedBy: deref(c.CreatedBy), CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
	if resp.Endpoints == nil {
		resp.Endpoints = map[string]string{}
	}
	if resp.EndpointWarnings == nil {
		resp.EndpointWarnings = []string{}
	}
	if c.LastTestResult != nil {
		t := toShadowConnectionTest(*c.LastTestResult)
		resp.LastTest = &t
	}
	return resp
}

func toShadowConnectionTest(t models.ShadowConnectionTestInfo) apiv1.ShadowConnectionTest {
	out := apiv1.ShadowConnectionTest{Ok: t.OK, Checks: make([]apiv1.ShadowConnectionCheck, 0, len(t.Checks))}
	for _, ch := range t.Checks {
		out.Checks = append(out.Checks, apiv1.ShadowConnectionCheck{
			Name: ch.Name, Outcome: ch.Outcome, Message: optionalString(ch.Message), Unlocks: ch.Unlocks,
		})
	}
	return out
}

// toShadowScanResponse maps a scan. withRepositories adds the repositories a
// source code scan scanned and could not scan, which can run to thousands of
// names: only the scan detail includes them, never a list.
func toShadowScanResponse(s *models.ShadowScan, withRepositories bool) apiv1.ShadowScanResponse {
	resp := apiv1.ShadowScanResponse{
		Id: s.ID.String(), Status: s.Status,
		ConnectionIds: s.ConnectionIDs, Results: make([]apiv1.ShadowScanConnectionResult, 0, len(s.Results)),
		FindingsCount: int32(s.FindingsCount), //nolint:gosec // bounded by row counts
		RequestedBy:   deref(s.RequestedBy), StartedAt: s.StartedAt, FinishedAt: s.FinishedAt, CreatedAt: s.CreatedAt,
		InventoryUpload: s.InventoryUpload,
		Options: &apiv1.ShadowScanOptions{
			AiReview: &s.Options.AIReview, DirectUpload: &s.Options.DirectUpload,
		},
	}
	if resp.ConnectionIds == nil {
		resp.ConnectionIds = []string{}
	}
	for _, r := range s.Results {
		cr := apiv1.ShadowScanConnectionResult{
			ConnectionId: r.ConnectionID, ConnectionName: r.ConnectionName, Provider: r.Provider,
			Outcome: r.Outcome, Message: optionalString(r.Message),
			FindingsCount: int32(r.FindingsCount), //nolint:gosec // bounded by row counts
			Calls:         make([]apiv1.ShadowScanCallResult, 0, len(r.Calls)),
			StartedAt:     r.StartedAt, FinishedAt: r.FinishedAt,
		}
		if withRepositories {
			if len(r.ScannedRepositories) > 0 {
				cr.ScannedRepositories = append([]string{}, r.ScannedRepositories...)
			}
			for _, f := range r.FailedRepositories {
				cr.FailedRepositories = append(cr.FailedRepositories, apiv1.ShadowScanFailedRepository{Name: f.Name, Message: f.Message})
			}
		}
		for _, call := range r.Calls {
			cr.Calls = append(cr.Calls, apiv1.ShadowScanCallResult{
				Call: call.Call, Outcome: call.Outcome, Message: optionalString(call.Message),
				Items: int32(call.Items), //nolint:gosec // bounded by provider page counts
			})
		}
		resp.Results = append(resp.Results, cr)
	}
	return resp
}

func toShadowOwnerHint(h models.ShadowOwnerHint) apiv1.ShadowOwnerHint {
	return apiv1.ShadowOwnerHint{
		Name: optionalString(h.Name), Email: optionalString(h.Email), Username: optionalString(h.Username),
		Type: optionalString(h.Type), Source: optionalString(h.Source), CreatedAt: h.CreatedAt,
	}
}

func toShadowFindingSummary(row *repositories.ShadowFindingRow) apiv1.ShadowFindingSummary {
	f := row.ShadowFinding
	foundBy := make([]apiv1.ShadowFindingSource, 0, len(row.FoundBy))
	for _, src := range row.FoundBy {
		foundBy = append(foundBy, apiv1.ShadowFindingSource{
			FindingId: src.FindingID, ConnectionId: src.ConnectionID, ConnectionName: src.ConnectionName, Present: src.Present,
		})
	}
	return apiv1.ShadowFindingSummary{
		Id: f.ID.String(), ConnectionId: f.ConnectionID.String(), ConnectionName: row.ConnectionName,
		Provider: f.Provider, Kind: f.Kind, ExternalId: f.ExternalID, DisplayName: deref(f.DisplayName),
		Scope: deref(f.Scope), State: deref(f.State),
		OwnerHint: toShadowOwnerHint(f.OwnerHint), ProviderCreatedAt: f.ProviderCreatedAt,
		FirstSeenAt: f.FirstSeenAt, LastSeenAt: f.LastSeenAt, Present: f.Present, FoundBy: foundBy,
		Onboarded: f.LinkedAgentID != nil, LinkedAgentId: linkedAgentID(f.LinkedAgentID),
		OnboardedAt: f.OnboardedAt, ReviewedBy: shadowReviewedBy(&f),
	}
}

// shadowReviewedBy says who confirmed a code agent, so lists can tell agents
// confirmed by AI review apart. Other kinds have no reviewer.
func shadowReviewedBy(f *models.ShadowFinding) *string {
	if f.Kind != models.ShadowKindCodeAgent {
		return nil
	}
	v, _ := f.Attributes["reviewedBy"].(string)
	return optionalString(v)
}

func toShadowFindingDetail(v *services.ShadowFindingView) apiv1.ShadowFindingDetail {
	sum := toShadowFindingSummary(&v.Row)
	f := v.Row.ShadowFinding
	out := apiv1.ShadowFindingDetail{
		Id: sum.Id, ConnectionId: sum.ConnectionId, ConnectionName: sum.ConnectionName, Provider: sum.Provider,
		Kind: sum.Kind, ExternalId: sum.ExternalId, DisplayName: sum.DisplayName, Scope: sum.Scope, State: sum.State,
		OwnerHint: sum.OwnerHint, ProviderCreatedAt: sum.ProviderCreatedAt,
		FirstSeenAt: sum.FirstSeenAt, LastSeenAt: sum.LastSeenAt, Present: sum.Present, FoundBy: sum.FoundBy,
		Onboarded: sum.Onboarded, LinkedAgentId: sum.LinkedAgentId,
		OnboardedAt: sum.OnboardedAt, OnboardedBy: f.OnboardedBy, ReviewedBy: sum.ReviewedBy,
		Attributes: sa.AllowedFindingAttributes(f.Kind, f.Attributes), Related: make([]apiv1.ShadowFindingRelation, 0, len(v.Related)),
		Signals: make([]apiv1.ShadowFindingSignal, 0, len(v.Signals)),
	}
	for _, rel := range v.Related {
		out.Related = append(out.Related, apiv1.ShadowFindingRelation{
			FindingId: rel.FindingID, Relation: rel.Relation, Reason: optionalString(rel.Reason),
			DisplayName: optionalString(rel.DisplayName), Provider: optionalString(rel.Provider),
		})
	}
	for _, sig := range v.Signals {
		// The name and condition come from the catalog, so they always say
		// what this version of Agent Manager checks.
		d, ok := sa.Def(sig.Code)
		if !ok {
			continue
		}
		observed := sig.Observed
		if observed == nil {
			observed = map[string]any{}
		}
		out.Signals = append(out.Signals, apiv1.ShadowFindingSignal{
			Code: sig.Code, Name: d.Name, Source: sig.Source, Condition: d.Condition, Observed: observed, DetectedAt: sig.DetectedAt,
		})
	}
	return out
}

// optionalString is s, or nil when s is empty.
func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// deref is *p, or "" when p is nil.
func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// linkedAgentID is the ID of the agent a finding was onboarded as, or nil.
func linkedAgentID(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	v := id.String()
	return &v
}
