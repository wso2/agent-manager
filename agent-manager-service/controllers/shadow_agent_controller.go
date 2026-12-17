// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/logger"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	sa "github.com/wso2/agent-manager/agent-manager-service/services/shadowagents"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// Path parameters of the Shadow Agent Discovery routes.
const (
	PathParamShadowConnectionID = "connectionId"
	PathParamShadowScanID       = "scanId"
	PathParamShadowFindingID    = "findingId"
)

// ShadowAgentController serves Shadow Agent Discovery: platform connections,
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
	TestConnectionDraft(w http.ResponseWriter, r *http.Request)
	CreateRunnerScan(w http.ResponseWriter, r *http.Request)
	// GetInventoryTemplate downloads a Bring your own inventory file
	// template; UploadInventory saves an inventory file's agents.
	GetInventoryTemplate(w http.ResponseWriter, r *http.Request)
	UploadInventory(w http.ResponseWriter, r *http.Request)
	// PublishScanResults is the scan publisher endpoint a source code scan
	// command calls with its scan token.
	PublishScanResults(w http.ResponseWriter, r *http.Request)
	// PublishScanResultParts is the same publish for one part of results
	// split into parts.
	PublishScanResultParts(w http.ResponseWriter, r *http.Request)
	// UploadScanResults is the same publish, uploaded from the console by a
	// signed-in user.
	UploadScanResults(w http.ResponseWriter, r *http.Request)
	CancelScan(w http.ResponseWriter, r *http.Request)
	ListScans(w http.ResponseWriter, r *http.Request)
	CreateScan(w http.ResponseWriter, r *http.Request)
	GetScan(w http.ResponseWriter, r *http.Request)
	ClearScans(w http.ResponseWriter, r *http.Request)
	DeleteScan(w http.ResponseWriter, r *http.Request)
	ListFindings(w http.ResponseWriter, r *http.Request)
	GetFinding(w http.ResponseWriter, r *http.Request)
	OnboardFinding(w http.ResponseWriter, r *http.Request)
	DeleteFinding(w http.ResponseWriter, r *http.Request)
	DeleteFindings(w http.ResponseWriter, r *http.Request)
}

type shadowAgentController struct {
	svc services.ShadowAgentService
	// uploads holds a slot for each publish, results upload and inventory
	// upload being read and saved.
	uploads chan struct{}
	// orgUploads holds the organizations with one of those uploads in
	// flight: each organization has at most one at a time.
	orgUploads *shadowOrgUploads
}

// NewShadowAgentController creates a ShadowAgentController.
func NewShadowAgentController(svc services.ShadowAgentService) ShadowAgentController {
	return &shadowAgentController{svc: svc, uploads: shadowUploadSlots(), orgUploads: shadowOrgUploadHolds()}
}

// shadowUploadSlots are the slots of this server process: every controller
// shares them. A source code scan publish, a results upload and an
// inventory upload hold their agents in memory until they are saved, so at
// most SHADOW_AGENTS_MAX_CONCURRENT_UPLOADS of them run at once.
var shadowUploadSlots = sync.OnceValue(func() chan struct{} {
	return make(chan struct{}, max(config.GetConfig().ShadowAgentsMaxConcurrentUploads, 1))
})

// shadowOrgUploadHolds are the organization holds of this server process,
// shared by every controller as the slots are. Each organization has at most
// one upload in flight, so the slots are shared between organizations.
var shadowOrgUploadHolds = sync.OnceValue(newShadowOrgUploads)

// shadowOrgUploads is the set of organizations with an upload in flight.
type shadowOrgUploads struct {
	mu   sync.Mutex
	orgs map[string]*shadowOrgHold
}

// shadowOrgHold is an organization's upload in flight.
type shadowOrgHold struct {
	// scanID is the scan a publish or part publishes to, or "" for a
	// console results upload or an inventory upload.
	scanID string
	// released is closed when the hold is given back.
	released chan struct{}
	// waiting reports whether a publish to the same scan waits for this
	// hold. At most one does.
	waiting bool
}

func newShadowOrgUploads() *shadowOrgUploads {
	return &shadowOrgUploads{orgs: map[string]*shadowOrgHold{}}
}

// take holds the organization for an upload to scanID ("" for no scan). When
// the organization already has an upload in flight it returns no hold, and,
// when that upload publishes to the same scan and no other request waits for
// it, that upload's hold: the caller is now its one waiter.
func (u *shadowOrgUploads) take(ouID, scanID string) (*shadowOrgHold, *shadowOrgHold) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if h, held := u.orgs[ouID]; held {
		if scanID != "" && h.scanID == scanID && !h.waiting {
			h.waiting = true
			return nil, h
		}
		return nil, nil
	}
	h := &shadowOrgHold{scanID: scanID, released: make(chan struct{})}
	u.orgs[ouID] = h
	return h, nil
}

// stopWaiting lets another request wait for h, once its waiter gives up.
func (u *shadowOrgUploads) stopWaiting(h *shadowOrgHold) {
	u.mu.Lock()
	defer u.mu.Unlock()
	h.waiting = false
}

// release gives the hold back and wakes the request waiting for it.
func (u *shadowOrgUploads) release(ouID string, h *shadowOrgHold) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.orgs[ouID] == h {
		delete(u.orgs, ouID)
	}
	close(h.released)
}

// hold holds the organization for an upload to scanID, or returns no hold
// when it has another upload in flight. A publish to the scan of the upload in
// flight waits for it to end, at most until ctx is done or wait has passed:
// it is a scan command trying again while its first publish is still being
// saved, and gets the saved outcome. One request at a time waits for a hold;
// another publish to the same scan meanwhile, and any other upload, does not
// wait. The second result reports whether it waited.
func (u *shadowOrgUploads) hold(
	ctx context.Context, ouID, scanID string, wait time.Duration,
) (*shadowOrgHold, bool) {
	h, inFlight := u.take(ouID, scanID)
	if h != nil || inFlight == nil {
		return h, false
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case <-inFlight.released:
		case <-ctx.Done():
			u.stopWaiting(inFlight)
			return nil, true
		case <-timer.C:
			u.stopWaiting(inFlight)
			return nil, true
		}
		// Another request of the same scan, or another upload, can take the
		// hold first.
		if h, inFlight = u.take(ouID, scanID); h != nil || inFlight == nil {
			return h, true
		}
	}
}

const msgShadowBusy = "Agent Manager is busy saving other uploads. Try again in a few seconds."

const msgShadowOrgBusy = "Another upload in this organization is being saved. Try again in a few seconds."

// Error codes of the two busy answers, so the console can tell them apart.
const (
	errCodeShadowUploadOrgBusy = "SHADOW_UPLOAD_ORG_BUSY"
	errCodeShadowUploadBusy    = "SHADOW_UPLOAD_BUSY"
)

// shadowBusyRetryAfter is the Retry-After of a 503 answered while every
// upload slot is taken, in seconds. One save can hold a slot for minutes;
// the scan command waits as long as Retry-After asks, up to 60 seconds.
const shadowBusyRetryAfter = "30"

// shadowSourceTestBusyRetryAfter is the Retry-After, in seconds, of a 503
// answered while the server runs as many source tests as it may at once.
const shadowSourceTestBusyRetryAfter = "10"

// shadowSameScanWait is the longest a publish waits for another publish to
// the same scan to end.
const shadowSameScanWait = 2 * time.Minute

// takeUploadSlot holds the organization, then takes an upload slot, before
// the request body is read. It answers 503 with Retry-After when the
// organization already has an upload in flight or every slot is taken. A
// publish to scanID waits first when the upload in flight publishes to the
// same scan (see shadowOrgUploads.hold). The caller defers the release it
// returns. A refusal gives back what it took, then reads past the body, up
// to limit bytes and without keeping it: the server would otherwise close
// the connection under a large body, and the client would not see the
// answer. After a wait it extends the deadlines again, and sets *readBy to
// the new read deadline.
func (c *shadowAgentController) takeUploadSlot(
	w http.ResponseWriter, r *http.Request, ouID, scanID string, limit int64, readBy *time.Time,
) (func(), bool) {
	refuse := func(status int, msg, code string) (func(), bool) {
		_, _ = io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, limit))
		if status == http.StatusServiceUnavailable {
			w.Header().Set("Retry-After", shadowBusyRetryAfter)
		}
		utils.WriteErrorResponseWithReason(w, status, msg, "", code)
		return nil, false
	}
	if ouID == "" {
		// Every upload without an organization would share one hold.
		logger.GetLogger(r.Context()).Error("Shadow agent upload has no organization")
		return refuse(http.StatusInternalServerError, "Failed to start the upload", "")
	}
	h, waited := c.orgUploads.hold(r.Context(), ouID, scanID, shadowSameScanWait)
	if h == nil {
		return refuse(http.StatusServiceUnavailable, msgShadowOrgBusy, errCodeShadowUploadOrgBusy)
	}
	if waited {
		// The wait used up part of the time to read the body.
		*readBy = extendShadowUploadDeadlines(w, r)
	}
	select {
	case c.uploads <- struct{}{}:
		return func() {
			<-c.uploads
			c.orgUploads.release(ouID, h)
		}, true
	default:
		c.orgUploads.release(ouID, h)
		return refuse(http.StatusServiceUnavailable, msgShadowBusy, errCodeShadowUploadBusy)
	}
}

// startUpload holds the organization and takes an upload slot (answering
// 503 when the organization already has an upload in flight or every slot is
// taken, which counts nothing), then counts the upload against its
// organization's hourly limit, before the body is read. Over the limit it
// gives the slot back at once and answers 429, after reading past the body,
// up to limit bytes and without keeping it, as a busy answer does. Every
// attempt that gets a slot counts, even one refused later. scanID is the scan
// a publish publishes to, "" for other uploads. readBy is the read deadline
// extendShadowUploadDeadlines set. Once counted, the body must arrive at
// shadowUploadMinRate (see shadowRateBody), and by readBy at the latest. The
// caller defers the release it returns.
func (c *shadowAgentController) startUpload(
	w http.ResponseWriter, r *http.Request, ouID, scanID string, limit int64, readBy time.Time, count func() error,
) (func(), bool) {
	release, ok := c.takeUploadSlot(w, r, ouID, scanID, limit, &readBy)
	if !ok {
		return nil, false
	}
	// Give the slot and the hold back should count panic.
	counted := false
	defer func() {
		if !counted {
			release()
		}
	}()
	err := count()
	counted = true
	if err != nil {
		release()
		_, _ = io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, limit))
		writeShadowError(w, r, err, "Failed to count the upload")
		return nil, false
	}
	r.Body = newShadowRateBody(w, r.Body, time.Now(), readBy)
	return release, true
}

// An upload that holds an upload slot must send its body at an average of at
// least shadowUploadMinRate bytes a second, after the first
// shadowUploadRateGrace. A slower one is stopped and gives its slot back.
// 8 MiB at that rate takes about 128 seconds.
const (
	shadowUploadMinRate   = 64 << 10
	shadowUploadRateGrace = 10 * time.Second
)

const msgShadowUploadTooSlow = "The upload was sent too slowly; try again on a faster connection, " +
	"or upload the file in the console"

// errShadowUploadTooSlow is a body read that failed because the upload did
// not keep shadowUploadMinRate.
var errShadowUploadTooSlow = errors.New("the upload was sent more slowly than the server accepts")

// shadowUploadReadDeadline is when an upload that took its slot at start must
// have sent more than its first read bytes: start, plus the grace, plus the
// time read bytes take at shadowUploadMinRate. It is never later than limit.
func shadowUploadReadDeadline(start time.Time, read int64, limit time.Time) time.Time {
	at := start.Add(shadowUploadRateGrace + time.Duration(read*int64(time.Second)/shadowUploadMinRate))
	if at.After(limit) {
		return limit
	}
	return at
}

// shadowRateBody is an upload's body that moves the connection's read
// deadline as bytes arrive (see shadowUploadReadDeadline). A read that fails
// at a deadline the rate set, before limit, fails with
// errShadowUploadTooSlow. At the end of the body the read deadline goes back
// to limit: the server keeps reading the connection while the upload is
// saved, and a deadline that passes then would end the request.
type shadowRateBody struct {
	io.ReadCloser
	setReadDeadline func(time.Time) error
	start, limit    time.Time
	read            int64
	deadline        time.Time
	ended           bool
}

func newShadowRateBody(w http.ResponseWriter, body io.ReadCloser, start, limit time.Time) *shadowRateBody {
	b := &shadowRateBody{
		ReadCloser: body, setReadDeadline: http.NewResponseController(w).SetReadDeadline,
		start: start, limit: limit, deadline: limit,
	}
	b.moveDeadline()
	return b
}

// moveDeadline sets the read deadline for the bytes read so far, and records
// it only when it was set. A writer that cannot set deadlines keeps the
// server's (see extendShadowUploadDeadlines), and a read that fails at that
// deadline keeps its error.
func (b *shadowRateBody) moveDeadline() {
	at := shadowUploadReadDeadline(b.start, b.read, b.limit)
	if b.setReadDeadline(at) == nil {
		b.deadline = at
	}
}

func (b *shadowRateBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if b.ended {
		return n, err
	}
	if n > 0 {
		b.read += int64(n)
		b.moveDeadline()
	}
	switch {
	case errors.Is(err, io.EOF):
		b.ended = true
		b.deadline = b.limit
		_ = b.setReadDeadline(b.limit)
	case errors.Is(err, os.ErrDeadlineExceeded) && b.deadline.Before(b.limit):
		err = fmt.Errorf("%w: %w", errShadowUploadTooSlow, err)
	}
	return n, err
}

// maxShadowRequestBodyBytes bounds the body of every other Shadow Agent
// Discovery request. The largest is a GitHub platform naming its
// repositories: 5000 names, as many as one scan can publish, take under
// 800 KiB even at GitHub's longest names.
const maxShadowRequestBodyBytes = 1 << 20

// decodeShadowJSON decodes a request body of at most
// maxShadowRequestBodyBytes into v, and writes the error response (413 over
// the limit, 400 otherwise) when it cannot.
func decodeShadowJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	body := http.MaxBytesReader(w, r.Body, maxShadowRequestBodyBytes)
	err := json.NewDecoder(body).Decode(v)
	if err == nil {
		// Decode stops after one value: read the rest, so a body over the
		// limit is refused however much of it comes after that value.
		_, err = io.Copy(io.Discard, body)
	}
	if err == nil {
		return true
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		utils.WriteErrorResponse(w, http.StatusRequestEntityTooLarge, "Request body is too large")
	} else {
		utils.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
	}
	return false
}

func (c *shadowAgentController) ListProviders(w http.ResponseWriter, _ *http.Request) {
	providers := sa.Providers()
	resp := spec.ShadowProviderListResponse{
		Providers: make([]spec.ShadowProviderSpec, 0, len(providers)),
		Signals:   []spec.ShadowSignalDefinition{},
	}
	for _, p := range providers {
		ps := spec.ShadowProviderSpec{
			Provider: p.Provider, DisplayName: p.DisplayName, Description: p.Description,
			Endpoints: []spec.ShadowEndpointSpec{}, Fields: []spec.ShadowFieldSpec{},
			Permissions: []spec.ShadowPermissionSpec{}, Docs: append([]string{}, p.Docs...),
			Capabilities: []spec.ShadowCapabilitySpec{},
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
			ps.InventoryFields = append(ps.InventoryFields, spec.ShadowInventoryField{
				Name: f.Name, Required: f.Required, Description: f.Description, Example: f.Example,
			})
		}
		if p.SourceHost {
			src := true
			ps.SourceHost = &src
		}
		if choice, ok := sa.CredentialChoiceOf(p.Provider); ok {
			ps.CredentialChoice = &spec.ShadowCredentialChoice{Fields: append([]string{}, choice.Fields...), Message: choice.Message}
		}
		for _, c := range sa.Capabilities(p.Provider) {
			ps.Capabilities = append(ps.Capabilities, spec.ShadowCapabilitySpec{
				Key: c.Key, Title: c.Title, Description: c.Description,
				Signals: append([]string{}, c.Signals...), Needs: append([]string{}, c.Needs...),
			})
		}
		for _, e := range p.Endpoints {
			es := spec.ShadowEndpointSpec{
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
			fs := spec.ShadowFieldSpec{
				Key: f.Key, Label: f.Label, Kind: f.Kind, Required: f.Required,
				Placeholder: optionalString(f.Placeholder), Help: optionalString(f.Help), Option: optionalString(f.Option),
				DocsPath: optionalString(f.DocsPath),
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
			pp := spec.ShadowPermissionSpec{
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
		resp.Signals = append(resp.Signals, spec.ShadowSignalDefinition{
			Code: d.Code, Provider: d.Provider, Name: d.Name, Condition: d.Condition,
		})
	}
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}

func (c *shadowAgentController) GetSummary(w http.ResponseWriter, r *http.Request) {
	sum, latest, err := c.svc.Summary(r.Context(), middleware.OUIDFromRequest(r))
	if err != nil {
		writeShadowError(w, r, err, "Failed to summarize shadow agents")
		return
	}
	resp := spec.ShadowAgentSummary{
		TotalFindings: int32(sum.Total), //nolint:gosec // bounded by row counts
		ByProvider:    toInt32Map(sum.ByProvider),
		Onboarded:     int32(sum.Onboarded),   //nolint:gosec // bounded by row counts
		Connections:   int32(sum.Connections), //nolint:gosec // bounded by the per-org limit
	}
	if latest != nil {
		s := toShadowScanResponse(latest, false)
		resp.LatestScan = &s
	}
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}

// ---- connections ----

func shadowConnectionID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue(PathParamShadowConnectionID))
	if err != nil {
		utils.WriteErrorResponse(w, http.StatusNotFound, "Connection not found")
		return uuid.Nil, false
	}
	return id, true
}

func (c *shadowAgentController) ListConnections(w http.ResponseWriter, r *http.Request) {
	list, err := c.svc.ListConnections(r.Context(), middleware.OUIDFromRequest(r))
	if err != nil {
		writeShadowError(w, r, err, "Failed to list connections")
		return
	}
	resp := spec.ShadowConnectionListResponse{Connections: make([]spec.ShadowConnectionResponse, 0, len(list))}
	for i := range list {
		resp.Connections = append(resp.Connections, toShadowConnectionResponse(&list[i]))
	}
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}

func decodeShadowConnectionRequest(w http.ResponseWriter, r *http.Request) (services.ShadowConnectionInput, bool) {
	var req spec.ShadowConnectionRequest
	if !decodeShadowJSON(w, r, &req) {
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
	v, err := c.svc.CreateConnection(r.Context(), middleware.OUIDFromRequest(r), in)
	if err != nil {
		writeShadowError(w, r, err, "Failed to add the connection")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusCreated, toShadowConnectionResponse(v))
}

func (c *shadowAgentController) GetConnection(w http.ResponseWriter, r *http.Request) {
	id, ok := shadowConnectionID(w, r)
	if !ok {
		return
	}
	v, err := c.svc.GetConnection(r.Context(), middleware.OUIDFromRequest(r), id)
	if err != nil {
		writeShadowError(w, r, err, "Failed to get the connection")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, toShadowConnectionResponse(v))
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
	v, err := c.svc.UpdateConnection(r.Context(), middleware.OUIDFromRequest(r), id, in)
	if err != nil {
		writeShadowError(w, r, err, "Failed to update the connection")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, toShadowConnectionResponse(v))
}

func (c *shadowAgentController) DeleteConnection(w http.ResponseWriter, r *http.Request) {
	id, ok := shadowConnectionID(w, r)
	if !ok {
		return
	}
	if err := c.svc.DeleteConnection(r.Context(), middleware.OUIDFromRequest(r), id); err != nil {
		writeShadowError(w, r, err, "Failed to delete the connection")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *shadowAgentController) TestConnection(w http.ResponseWriter, r *http.Request) {
	id, ok := shadowConnectionID(w, r)
	if !ok {
		return
	}
	res, err := c.svc.TestConnection(r.Context(), middleware.OUIDFromRequest(r), id)
	if err != nil {
		writeShadowError(w, r, err, "Failed to test the connection")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, toShadowConnectionTest(*res))
}

// TestConnectionDraft tests a connection form before it is saved: a new
// connection, or the unsaved changes to a saved one (connectionId). Nothing
// is stored, so the response says only how the checks went.
func (c *shadowAgentController) TestConnectionDraft(w http.ResponseWriter, r *http.Request) {
	var req spec.ShadowConnectionTestRequest
	if !decodeShadowJSON(w, r, &req) {
		return
	}
	in := services.ShadowConnectionInput{
		Provider: req.Provider, Settings: req.Settings, RemoveSecrets: req.RemoveSecrets,
	}
	if req.Name != nil {
		in.Name = *req.Name
	}
	if req.Endpoints != nil {
		in.Endpoints = *req.Endpoints
	}
	if in.Settings == nil {
		in.Settings = map[string]interface{}{}
	}
	var id *uuid.UUID
	if req.ConnectionId != nil {
		parsed, err := uuid.Parse(*req.ConnectionId)
		if err != nil {
			utils.WriteErrorResponse(w, http.StatusBadRequest, "Invalid connectionId")
			return
		}
		id = &parsed
	}
	res, err := c.svc.TestConnectionDraft(r.Context(), middleware.OUIDFromRequest(r), id, in)
	if err != nil {
		writeShadowError(w, r, err, "Failed to test the connection")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, toShadowConnectionTest(*res))
}

// CreateRunnerScan creates a pending source code scan and, with direct upload,
// its scan token. The response can carry the token, so it is never cached.
func (c *shadowAgentController) CreateRunnerScan(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, ok := shadowConnectionID(w, r)
	if !ok {
		return
	}
	var req spec.ShadowRunnerScanRequest
	if !decodeShadowJSON(w, r, &req) {
		return
	}
	opts := models.ShadowScanOptions{AIReview: req.AiReview, DirectUpload: req.GetDirectUpload()}
	res, err := c.svc.CreateRunnerScan(r.Context(), middleware.OUIDFromRequest(r), id, opts)
	if err != nil {
		writeShadowError(w, r, err, "Failed to create the scan command")
		return
	}
	resp := spec.ShadowRunnerScanResponse{
		ScanId: res.ScanID.String(),
		AmpUrl: res.AMPURL,
		Image:  res.Image,
	}
	if res.Token != "" {
		resp.Token, resp.ExpiresAt = &res.Token, &res.ExpiresAt
	}
	utils.WriteSuccessResponse(w, http.StatusCreated, resp)
}

// maxShadowInventoryRequestBytes bounds an inventory file upload: the file
// and the multipart framing around it.
const maxShadowInventoryRequestBytes = sa.MaxInventoryFileBytes + 64<<10

const msgShadowInventoryTooLarge = "The file is larger than 5 MB. Remove the columns that are not in the format, " +
	"then upload it again."

// Deadlines of an inventory upload and of a source code scan publish or
// results upload, longer than the server's defaults: a 5 MB file or an 8 MB
// publish can take a while to send on a slow link, and saving thousands of
// agents takes a while too. Without them the
// sender can time out on a save that later commits.
const (
	shadowUploadReadTimeout  = 2 * time.Minute
	shadowUploadWriteTimeout = 5 * time.Minute
)

// GetInventoryTemplate handles GET /orgs/{orgName}/shadow-agents/inventory/template:
// a template file in the format the format query parameter names (json,
// csv or xlsx), as an attachment.
func (c *shadowAgentController) GetInventoryTemplate(w http.ResponseWriter, r *http.Request) {
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if !sa.IsInventoryFormat(format) {
		utils.WriteErrorResponse(w, http.StatusBadRequest, "format must be json, csv or xlsx")
		return
	}
	body, err := sa.InventoryTemplate(format)
	if err != nil {
		logger.GetLogger(r.Context()).Error("Failed to write the inventory template", "format", format, "error", err)
		utils.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to create the template")
		return
	}
	w.Header().Set("Content-Type", sa.InventoryContentType(format))
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, sa.InventoryTemplateFileName(format)))
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(body); err != nil {
		logger.GetLogger(r.Context()).Warn("Failed to send the inventory template", "error", err)
	}
}

// UploadInventory handles POST /orgs/{orgName}/shadow-agents/connections/{connectionId}/inventory:
// a Bring your own inventory file in the multipart part named file.
func (c *shadowAgentController) UploadInventory(w http.ResponseWriter, r *http.Request) {
	readBy := extendShadowUploadDeadlines(w, r)
	ouID := middleware.OUIDFromRequest(r)
	release, ok := c.startUpload(w, r, ouID, "", maxShadowInventoryRequestBytes, readBy,
		func() error { return c.svc.CountInventoryUpload(ouID) })
	if !ok {
		return
	}
	defer release()
	id, ok := shadowConnectionID(w, r)
	if !ok {
		return
	}
	name, data, ok := readShadowInventoryFile(w, r)
	if !ok {
		return
	}
	res, err := c.svc.UploadInventory(r.Context(), ouID, id, name, data)
	var bad *sa.InventoryFileError
	if errors.As(err, &bad) {
		// A plain message the console shows as it is.
		utils.WriteErrorResponse(w, http.StatusBadRequest, bad.Message)
		return
	}
	if err != nil {
		writeShadowError(w, r, err, "Failed to save the inventory file")
		return
	}
	resp := spec.ShadowInventoryUploadResponse{
		Scan:           toShadowScanResponse(res.Scan, false),
		AgentsRead:     int32(res.AgentsRead),  //nolint:gosec // bounded by sa.MaxInventoryAgents
		AgentsSaved:    int32(res.AgentsSaved), //nolint:gosec // bounded by sa.MaxInventoryAgents
		LeftOut:        int32(res.LeftOut),     //nolint:gosec // bounded by sa.MaxInventoryAgents
		Problems:       make([]spec.ShadowInventoryProblem, 0, len(res.Problems)),
		ProblemCount:   int32(res.ProblemCount), //nolint:gosec // bounded by the rows of a 5 MB file
		IgnoredColumns: append([]string{}, res.IgnoredColumns...),
	}
	for _, p := range res.Problems {
		resp.Problems = append(resp.Problems, spec.ShadowInventoryProblem{
			Row: int32(p.Row), Message: p.Message, LeftOut: p.LeftOut, //nolint:gosec // a row number of a 5 MB file
		})
	}
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}

// shadowUploadDeadlinesUnsupported warns once that the response writer
// cannot set deadlines.
var shadowUploadDeadlinesUnsupported sync.Once

// extendShadowUploadDeadlines gives an inventory upload, or a source code
// scan publish or results upload, longer than the server's read and write
// timeouts, or the server's own when they are longer still. A writer that
// cannot set deadlines keeps the server's, logged once, as it means a
// wrapper of the writer has no Unwrap (test recorders cannot set deadlines
// either). It returns the read deadline.
func extendShadowUploadDeadlines(w http.ResponseWriter, r *http.Request) time.Time {
	read, write := shadowUploadReadTimeout, shadowUploadWriteTimeout
	if srv, ok := r.Context().Value(http.ServerContextKey).(*http.Server); ok && srv != nil {
		read, write = max(read, srv.ReadTimeout), max(write, srv.WriteTimeout)
	}
	rc := http.NewResponseController(w)
	now := time.Now()
	for _, d := range []struct {
		name string
		set  func(time.Time) error
		at   time.Time
	}{
		{"read", rc.SetReadDeadline, now.Add(read)},
		{"write", rc.SetWriteDeadline, now.Add(write)},
	} {
		err := d.set(d.at)
		switch {
		case err == nil:
		case errors.Is(err, http.ErrNotSupported):
			shadowUploadDeadlinesUnsupported.Do(func() {
				logger.GetLogger(r.Context()).Warn("The response writer cannot set deadlines; uploads and publishes "+
					"keep the server's read and write timeouts", "writer", fmt.Sprintf("%T", w))
			})
		default:
			logger.GetLogger(r.Context()).Warn("Failed to extend the upload's deadline", "deadline", d.name,
				"error", err)
		}
	}
	return now.Add(read)
}

// readShadowInventoryFile reads the part named file of a multipart request,
// with its file name, and writes the error response when there is none or it
// is too large. Other parts are skipped.
func readShadowInventoryFile(w http.ResponseWriter, r *http.Request) (string, []byte, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxShadowInventoryRequestBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		utils.WriteErrorResponse(w, http.StatusBadRequest, "Choose a file to upload. It must be sent as multipart/form-data in a part named file.")
		return "", nil, false
	}
	fail := func(err error) (string, []byte, bool) {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			utils.WriteErrorResponse(w, http.StatusBadRequest, msgShadowInventoryTooLarge)
		} else if errors.Is(err, errShadowUploadTooSlow) {
			utils.WriteErrorResponse(w, http.StatusRequestTimeout, msgShadowUploadTooSlow)
		} else {
			utils.WriteErrorResponse(w, http.StatusBadRequest, "The upload could not be read; try again")
		}
		return "", nil, false
	}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			utils.WriteErrorResponse(w, http.StatusBadRequest, "Choose a file to upload. It must be sent in a part named file.")
			return "", nil, false
		}
		if err != nil {
			return fail(err)
		}
		if part.FormName() != "file" {
			_, err := io.Copy(io.Discard, part)
			_ = part.Close()
			if err != nil {
				return fail(err)
			}
			continue
		}
		data, err := io.ReadAll(io.LimitReader(part, sa.MaxInventoryFileBytes+1))
		name := part.FileName()
		_ = part.Close()
		if err != nil {
			return fail(err)
		}
		if len(data) > sa.MaxInventoryFileBytes {
			utils.WriteErrorResponse(w, http.StatusBadRequest, msgShadowInventoryTooLarge)
			return "", nil, false
		}
		return name, data, true
	}
}

// maxShadowPublishBodyBytes bounds a source code scan publish: up to 5000
// agents with their evidence and two lists of up to 5000 repositories.
const maxShadowPublishBodyBytes = 8 << 20

// PublishScanResults handles POST /shadow-agent-publisher/scans/{scanId}/results.
func (c *shadowAgentController) PublishScanResults(w http.ResponseWriter, r *http.Request) {
	c.publishScanResults(w, r, false)
}

// PublishScanResultParts handles POST /shadow-agent-publisher/scans/{scanId}/result-parts:
// one part of results split into parts, which must say which part it is. A
// server without this route answers 404, so a scan command never sends a
// part where the part fields would be ignored and the first part would
// finish the scan.
func (c *shadowAgentController) PublishScanResultParts(w http.ResponseWriter, r *http.Request) {
	c.publishScanResults(w, r, true)
}

func (c *shadowAgentController) publishScanResults(w http.ResponseWriter, r *http.Request, partRequired bool) {
	readBy := extendShadowUploadDeadlines(w, r)
	// The organization comes only from the scan token, never from the
	// request: jwtassertion.ShadowPublisherAuthMiddleware admitted the caller
	// because its token is a scan token, issued for that organization.
	ouID := jwtassertion.ShadowPublisherOrg(r.Context())
	// The scan token must be the one issued for the scan before the publish
	// holds the organization, takes an upload slot or counts.
	// PublishRunnerScan checks it again. A refusal reads past the body
	// first, as a busy answer does.
	id, err := uuid.Parse(r.PathValue(PathParamShadowScanID))
	if err != nil {
		_, _ = io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, maxShadowPublishBodyBytes))
		utils.WriteErrorResponse(w, http.StatusNotFound, "Scan not found")
		return
	}
	if err = c.svc.CheckRunnerScanToken(r.Context(), ouID, id); err != nil {
		_, _ = io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, maxShadowPublishBodyBytes))
		writeShadowError(w, r, err, "Failed to check the scan token")
		return
	}
	// A scan command's retry of this publish waits for it rather than being
	// answered busy.
	release, ok := c.startUpload(w, r, ouID, id.String(), maxShadowPublishBodyBytes, readBy,
		func() error { return c.svc.CountResultUpload(ouID) })
	if !ok {
		return
	}
	defer release()
	id, req, sum, ok := decodeShadowScanResults(w, r)
	if !ok {
		return
	}
	if partRequired && (req.Part == nil || req.Parts == nil || req.ResultsID == nil) {
		utils.WriteErrorResponse(w, http.StatusBadRequest,
			"This route takes one part of a scan's results: part, parts and resultsId are required")
		return
	}
	res, err := c.svc.PublishRunnerScan(r.Context(), ouID, id, req, sum[:])
	if err != nil {
		writeShadowError(w, r, err, "Failed to save the scan results")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, res)
}

// UploadScanResults handles POST /orgs/{orgName}/shadow-agents/scans/{scanId}/results:
// the results object of a scan command's results file, uploaded from the
// console. The body and its checks are those of PublishScanResults.
func (c *shadowAgentController) UploadScanResults(w http.ResponseWriter, r *http.Request) {
	readBy := extendShadowUploadDeadlines(w, r)
	ouID := middleware.OUIDFromRequest(r)
	// The same count as a publish with a scan token.
	release, ok := c.startUpload(w, r, ouID, "", maxShadowPublishBodyBytes, readBy,
		func() error { return c.svc.CountResultUpload(ouID) })
	if !ok {
		return
	}
	defer release()
	id, req, _, ok := decodeShadowScanResults(w, r)
	if !ok {
		return
	}
	res, err := c.svc.UploadRunnerScanResults(r.Context(), ouID, id, req)
	if err != nil {
		writeShadowError(w, r, err, "Failed to save the scan results")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, res)
}

// decodeShadowScanResults reads the scan ID, the scan results and the
// SHA-256 of the raw body, and writes the error response when either is
// invalid. The hash tells a scan command's repeat of a publish from another
// publish.
func decodeShadowScanResults(
	w http.ResponseWriter, r *http.Request,
) (uuid.UUID, *models.PublishShadowScanRequest, [sha256.Size]byte, bool) {
	var sum [sha256.Size]byte
	id, err := uuid.Parse(r.PathValue(PathParamShadowScanID))
	if err != nil {
		utils.WriteErrorResponse(w, http.StatusNotFound, "Scan not found")
		return uuid.Nil, nil, sum, false
	}
	// Unknown fields are ignored, so a newer scan command that sends one more
	// field does not lose a long scan. The body is read one agent at a time,
	// and results over the publish limits are refused with their real count.
	body := http.MaxBytesReader(w, r.Body, maxShadowPublishBodyBytes)
	req, sum, err := services.DecodeShadowScanPublish(body)
	if err != nil {
		// A refusal can come before the end of the body. Read the rest (still
		// bounded), so a client that sends the whole body before reading the
		// answer gets the refusal, not a closed connection, and a body over
		// the size limit is refused as too large whatever else is wrong with it.
		var tooLarge *http.MaxBytesError
		if !errors.As(err, &tooLarge) {
			if _, drainErr := io.Copy(io.Discard, body); errors.As(drainErr, &tooLarge) {
				err = drainErr
			}
		}
		switch {
		case errors.As(err, &tooLarge):
			utils.WriteErrorResponse(w, http.StatusRequestEntityTooLarge, "Request body is too large")
		case errors.Is(err, errShadowUploadTooSlow):
			utils.WriteErrorResponse(w, http.StatusRequestTimeout, msgShadowUploadTooSlow)
		case utils.IsValidationError(err) != nil:
			utils.WriteErrorResponse(w, http.StatusBadRequest, utils.IsValidationError(err).Message)
		default:
			logger.GetLogger(r.Context()).Warn("Failed to parse scan results", "scanId", id, "error", err)
			utils.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		}
		return uuid.Nil, nil, sum, false
	}
	return id, req, sum, true
}

// ---- scans ----

func (c *shadowAgentController) ListScans(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, offset := 20, 0
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			utils.WriteErrorResponse(w, http.StatusBadRequest, "limit must be between 1 and 100")
			return
		}
		limit = n
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > math.MaxInt32 {
			utils.WriteErrorResponse(w, http.StatusBadRequest, "offset is out of range")
			return
		}
		offset = n
	}
	list, total, err := c.svc.ListScans(r.Context(), middleware.OUIDFromRequest(r), limit, offset)
	if err != nil {
		writeShadowError(w, r, err, "Failed to list scans")
		return
	}
	resp := spec.ShadowScanListResponse{
		Scans:  make([]spec.ShadowScanResponse, 0, len(list)),
		Total:  int32(total),  //nolint:gosec // bounded by row counts
		Limit:  int32(limit),  //nolint:gosec // validated above
		Offset: int32(offset), //nolint:gosec // validated above
	}
	for i := range list {
		resp.Scans = append(resp.Scans, toShadowScanResponse(&list[i], false))
	}
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}

func (c *shadowAgentController) CreateScan(w http.ResponseWriter, r *http.Request) {
	var req spec.ShadowScanRequest
	if r.ContentLength != 0 && !decodeShadowJSON(w, r, &req) {
		return
	}
	ids := make([]uuid.UUID, 0, len(req.ConnectionIds))
	for _, s := range req.ConnectionIds {
		id, err := uuid.Parse(s)
		if err != nil {
			utils.WriteErrorResponse(w, http.StatusBadRequest, "connectionIds must be connection IDs")
			return
		}
		ids = append(ids, id)
	}
	scan, err := c.svc.CreateScan(r.Context(), middleware.OUIDFromRequest(r), ids)
	if err != nil {
		writeShadowError(w, r, err, "Failed to start the scan")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusAccepted, toShadowScanResponse(scan, false))
}

func (c *shadowAgentController) GetScan(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue(PathParamShadowScanID))
	if err != nil {
		utils.WriteErrorResponse(w, http.StatusNotFound, "Scan not found")
		return
	}
	scan, err := c.svc.GetScan(r.Context(), middleware.OUIDFromRequest(r), id)
	if err != nil {
		writeShadowError(w, r, err, "Failed to get the scan")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, toShadowScanResponse(scan, true))
}

// CancelScan cancels a pending, queued or running scan.
func (c *shadowAgentController) CancelScan(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue(PathParamShadowScanID))
	if err != nil {
		utils.WriteErrorResponse(w, http.StatusNotFound, "Scan not found")
		return
	}
	scan, err := c.svc.CancelRunnerScan(r.Context(), middleware.OUIDFromRequest(r), id)
	if err != nil {
		writeShadowError(w, r, err, "Failed to cancel the scan")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, toShadowScanResponse(scan, false))
}

// ClearScans deletes the org's finished scans. A queued or running scan is
// kept. Live agents are kept; agents no longer found or deleted that no
// remaining scan lists are removed.
func (c *shadowAgentController) ClearScans(w http.ResponseWriter, r *http.Request) {
	n, err := c.svc.ClearScans(r.Context(), middleware.OUIDFromRequest(r))
	if err != nil {
		writeShadowError(w, r, err, "Failed to clear the scans")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, spec.ShadowScanClearResponse{Deleted: int32(n)}) //nolint:gosec // bounded by row counts
}

// DeleteScan deletes one finished scan. A pending, queued or running scan
// must be cancelled first. Live agents are kept; agents no longer found or
// deleted that no remaining scan lists are removed.
func (c *shadowAgentController) DeleteScan(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue(PathParamShadowScanID))
	if err != nil {
		utils.WriteErrorResponse(w, http.StatusNotFound, "Scan not found")
		return
	}
	if err := c.svc.DeleteScan(r.Context(), middleware.OUIDFromRequest(r), id); err != nil {
		writeShadowError(w, r, err, "Failed to delete the scan")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- findings ----

func shadowFindingID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue(PathParamShadowFindingID))
	if err != nil {
		utils.WriteErrorResponse(w, http.StatusNotFound, "Agent not found")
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
		utils.WriteErrorResponse(w, http.StatusBadRequest, "onboarded must be true or false")
		return
	}
	if v := q.Get("connectionId"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			utils.WriteErrorResponse(w, http.StatusBadRequest, "connectionId must be a connection ID")
			return
		}
		f.ConnectionID = &id
	}
	if v := q.Get("scanId"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			utils.WriteErrorResponse(w, http.StatusBadRequest, "scanId must be a scan ID")
			return
		}
		f.ScanID = &id
	}
	for name, dst := range map[string]*int{"limit": &f.Limit, "offset": &f.Offset} {
		if v := q.Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || (name == "limit" && (n < 1 || n > 200)) {
				utils.WriteErrorResponse(w, http.StatusBadRequest, name+" is out of range")
				return
			}
			*dst = n
		}
	}
	rows, total, err := c.svc.ListFindings(r.Context(), middleware.OUIDFromRequest(r), f)
	if err != nil {
		writeShadowError(w, r, err, "Failed to list the agents")
		return
	}
	resp := spec.ShadowFindingListResponse{
		Findings: make([]spec.ShadowFindingSummary, 0, len(rows)),
		Total:    int32(total),    //nolint:gosec // bounded by row counts
		Limit:    int32(f.Limit),  //nolint:gosec // validated above
		Offset:   int32(f.Offset), //nolint:gosec // validated above
	}
	for i := range rows {
		resp.Findings = append(resp.Findings, toShadowFindingSummary(&rows[i]))
	}
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}

func (c *shadowAgentController) GetFinding(w http.ResponseWriter, r *http.Request) {
	id, ok := shadowFindingID(w, r)
	if !ok {
		return
	}
	v, err := c.svc.GetFinding(r.Context(), middleware.OUIDFromRequest(r), id)
	if err != nil {
		writeShadowError(w, r, err, "Failed to get the agent")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, toShadowFindingDetail(v))
}

// OnboardFinding links the agent to the externally-hosted agent registered
// for it, on every connection that found it.
func (c *shadowAgentController) OnboardFinding(w http.ResponseWriter, r *http.Request) {
	id, ok := shadowFindingID(w, r)
	if !ok {
		return
	}
	var req spec.ShadowOnboardingRequest
	if !decodeShadowJSON(w, r, &req) {
		return
	}
	v, err := c.svc.Onboard(r.Context(), middleware.OUIDFromRequest(r), id, req.ProjectName, req.AgentName)
	if err != nil {
		writeShadowError(w, r, err, "Failed to onboard the agent")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, toShadowFindingDetail(v))
}

// DeleteFinding deletes an agent on every connection that found it.
func (c *shadowAgentController) DeleteFinding(w http.ResponseWriter, r *http.Request) {
	id, ok := shadowFindingID(w, r)
	if !ok {
		return
	}
	if err := c.svc.DeleteFinding(r.Context(), middleware.OUIDFromRequest(r), id); err != nil {
		writeShadowError(w, r, err, "Failed to delete the agent")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DeleteFindings deletes every agent of the org. Platforms and scans are kept.
func (c *shadowAgentController) DeleteFindings(w http.ResponseWriter, r *http.Request) {
	n, err := c.svc.DeleteFindings(r.Context(), middleware.OUIDFromRequest(r))
	if err != nil {
		writeShadowError(w, r, err, "Failed to delete the agents")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, spec.ShadowFindingClearResponse{Deleted: int32(n)}) //nolint:gosec // bounded by row counts
}

// ---- errors ----

func writeShadowError(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	switch {
	case errors.Is(err, utils.ErrShadowConnectionNotFound):
		utils.WriteErrorResponse(w, http.StatusNotFound, "Connection not found")
	case errors.Is(err, utils.ErrShadowScanNotFound):
		utils.WriteErrorResponse(w, http.StatusNotFound, "Scan not found")
	case errors.Is(err, utils.ErrShadowFindingNotFound):
		utils.WriteErrorResponse(w, http.StatusNotFound, "Agent not found")
	case errors.Is(err, services.ErrShadowScanPublishDisabled):
		utils.WriteErrorResponse(w, http.StatusNotFound, "Source code scan publishing is turned off on this server")
	case errors.Is(err, utils.ErrProjectNotFound):
		utils.WriteErrorResponse(w, http.StatusNotFound, "Project not found")
	case errors.Is(err, utils.ErrAgentNotFound):
		utils.WriteErrorResponse(w, http.StatusNotFound, "The registered agent was not found in the project")
	case errors.Is(err, utils.ErrShadowAlreadyOnboarded):
		utils.WriteErrorResponse(w, http.StatusConflict, "The agent is already onboarded")
	case errors.Is(err, utils.ErrShadowConnectionNameTaken):
		utils.WriteErrorResponse(w, http.StatusConflict, "A connection with this name already exists")
	case errors.Is(err, utils.ErrShadowScanTokenNotForScan):
		utils.WriteErrorResponse(w, http.StatusForbidden, "The scan token was not issued for this scan")
	case errors.Is(err, utils.ErrShadowScanInProgress):
		utils.WriteErrorResponse(w, http.StatusConflict, "A scan is already queued or running")
	case errors.Is(err, utils.ErrShadowConnectionScanActive):
		utils.WriteErrorResponse(w, http.StatusConflict,
			"A scan that includes this source is queued or running. Cancel the scan first, then try again.")
	case errors.Is(err, utils.ErrShadowConnectionCredentialScanActive):
		utils.WriteErrorResponse(w, http.StatusConflict,
			"A scan that includes this source is queued or running. "+
				"Cancel the scan first, then change its credentials or endpoints.")
	case errors.Is(err, utils.ErrShadowScanNotPending), errors.Is(err, utils.ErrShadowScanSuperseded),
		errors.Is(err, utils.ErrShadowScanTokenExpired), errors.Is(err, utils.ErrShadowScanFinished),
		errors.Is(err, utils.ErrShadowScanActive):
		utils.WriteErrorResponse(w, http.StatusConflict, err.Error())
	case errors.Is(err, utils.ErrShadowScanPartMismatch):
		utils.WriteErrorResponse(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, utils.ErrShadowScanPartConflict):
		utils.WriteErrorResponse(w, http.StatusConflict, err.Error())
	case errors.Is(err, utils.ErrShadowNoConnections):
		utils.WriteErrorResponse(w, http.StatusBadRequest, "Add a platform before running a scan")
	case errors.Is(err, utils.ErrInvalidInput):
		utils.WriteErrorResponse(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, audit.ErrRecorderUnavailable):
		logger.GetLogger(r.Context()).Error(fallback, "error", err)
		utils.WriteErrorResponse(w, http.StatusServiceUnavailable, "Audit trail unavailable; the change was not applied")
	case errors.Is(err, utils.ErrShadowScanCommandLimit):
		utils.WriteErrorResponse(w, http.StatusTooManyRequests,
			"Too many scan commands in the last minute, at most 5 per source and 20 per organization. Try again in a minute")
	case errors.Is(err, utils.ErrShadowSourceTestLimit):
		utils.WriteErrorResponse(w, http.StatusTooManyRequests,
			"Too many source tests in the last minute, at most 5 per source and 20 per organization. Try again in a minute")
	case errors.Is(err, utils.ErrShadowSourceTestBusy):
		w.Header().Set("Retry-After", shadowSourceTestBusyRetryAfter)
		utils.WriteErrorResponse(w, http.StatusServiceUnavailable,
			"Agent Manager is busy testing other sources. Try again in a few seconds.")
	case errors.Is(err, utils.ErrShadowInventoryUploadLimit), errors.Is(err, utils.ErrShadowResultUploadLimit),
		errors.Is(err, utils.ErrShadowScanLimit):
		// The message names the limit and when to try again, and Retry-After
		// says it in whole seconds. The scan command waits at most 60
		// seconds, so with a longer Retry-After it stops at once.
		var limit *utils.ShadowLimitError
		if errors.As(err, &limit) {
			w.Header().Set("Retry-After", strconv.Itoa(shadowRetryAfterSeconds(limit.RetryAfter)))
		}
		utils.WriteErrorResponse(w, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, utils.ErrShadowStoredAgentsLimit):
		// The message names the cap and what to delete; waiting does not help.
		utils.WriteErrorResponse(w, http.StatusConflict, err.Error())
	case errors.Is(err, utils.ErrShadowScanCommandUnavailable):
		utils.WriteErrorResponse(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, utils.ErrServiceUnavailable):
		logger.GetLogger(r.Context()).Error(fallback, "error", err)
		utils.WriteErrorResponse(w, http.StatusServiceUnavailable, "The identity provider is unavailable; try again later")
	default:
		logger.GetLogger(r.Context()).Error(fallback, "error", err)
		utils.WriteErrorResponse(w, http.StatusInternalServerError, fallback)
	}
}

// shadowRetryAfterSeconds is d in whole seconds, rounded up, and at least 1.
func shadowRetryAfterSeconds(d time.Duration) int {
	return max(int((d+time.Second-1)/time.Second), 1)
}

// ---- mapping ----

func toInt32Map(m map[string]int) map[string]int32 {
	out := make(map[string]int32, len(m))
	for k, v := range m {
		out[k] = int32(v) //nolint:gosec // bounded by row counts
	}
	return out
}

func toShadowConnectionResponse(v *services.ShadowConnectionView) spec.ShadowConnectionResponse {
	c := v.Connection
	resp := spec.ShadowConnectionResponse{
		Id: c.ID.String(), Name: c.Name, Provider: c.Provider,
		Endpoints: c.Config.Endpoints, Settings: v.Settings, SecretHints: c.SecretHints,
		EndpointWarnings: v.EndpointWarnings, LastTestedAt: c.LastTestedAt, LastUploadAt: c.LastUploadAt,
		CreatedBy: c.CreatedBy, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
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

func toShadowConnectionTest(t models.ShadowConnectionTestInfo) spec.ShadowConnectionTest {
	out := spec.ShadowConnectionTest{Ok: t.OK, Checks: make([]spec.ShadowConnectionCheck, 0, len(t.Checks))}
	for _, ch := range t.Checks {
		out.Checks = append(out.Checks, spec.ShadowConnectionCheck{
			Name: ch.Name, Outcome: ch.Outcome, Message: optionalString(ch.Message), Unlocks: ch.Unlocks,
		})
	}
	return out
}

// toShadowScanResponse maps a scan. withRepositories adds the repositories a
// source code scan scanned and could not scan, which can run to thousands of
// names: only the scan detail includes them, never a list.
func toShadowScanResponse(s *models.ShadowScan, withRepositories bool) spec.ShadowScanResponse {
	resp := spec.ShadowScanResponse{
		Id: s.ID.String(), Status: s.Status,
		ConnectionIds: s.ConnectionIDs, Results: make([]spec.ShadowScanConnectionResult, 0, len(s.Results)),
		FindingsCount: int32(s.FindingsCount), //nolint:gosec // bounded by row counts
		RequestedBy:   s.RequestedBy, StartedAt: s.StartedAt, FinishedAt: s.FinishedAt, CreatedAt: s.CreatedAt,
		InventoryUpload: s.Options.InventoryUpload,
		Options: &spec.ShadowScanOptions{
			AiReview: &s.Options.AIReview, DirectUpload: &s.Options.DirectUpload,
		},
	}
	if resp.ConnectionIds == nil {
		resp.ConnectionIds = []string{}
	}
	if s.PartsTotal != nil {
		received, total := int32(s.PartsReceived()), int32(*s.PartsTotal) //nolint:gosec // at most 8 parts
		resp.PartsReceived, resp.PartsTotal = &received, &total
	}
	for _, r := range s.Results {
		cr := spec.ShadowScanConnectionResult{
			ConnectionId: r.ConnectionID, ConnectionName: r.ConnectionName, Provider: r.Provider,
			Outcome: r.Outcome, Message: optionalString(r.Message),
			FindingsCount: int32(r.FindingsCount), //nolint:gosec // bounded by row counts
			Calls:         make([]spec.ShadowScanCallResult, 0, len(r.Calls)),
			StartedAt:     r.StartedAt, FinishedAt: r.FinishedAt,
		}
		if withRepositories {
			if len(r.ScannedRepositories) > 0 {
				cr.ScannedRepositories = append([]string{}, r.ScannedRepositories...)
			}
			for _, f := range r.FailedRepositories {
				cr.FailedRepositories = append(cr.FailedRepositories, spec.ShadowScanFailedRepository{Name: f.Name, Message: f.Message})
			}
		}
		for _, call := range r.Calls {
			cr.Calls = append(cr.Calls, spec.ShadowScanCallResult{
				Call: call.Call, Outcome: call.Outcome, Message: optionalString(call.Message),
				Items: int32(call.Items), //nolint:gosec // bounded by provider page counts
			})
		}
		resp.Results = append(resp.Results, cr)
	}
	return resp
}

func toShadowOwnerHint(h models.ShadowOwnerHint) spec.ShadowOwnerHint {
	return spec.ShadowOwnerHint{
		Name: optionalString(h.Name), Email: optionalString(h.Email), Username: optionalString(h.Username),
		Type: optionalString(h.Type), Source: optionalString(h.Source), CreatedAt: h.CreatedAt,
	}
}

func toShadowFindingSummary(row *repositories.ShadowFindingRow) spec.ShadowFindingSummary {
	f := row.ShadowFinding
	foundBy := make([]spec.ShadowFindingSource, 0, len(row.FoundBy))
	for _, src := range row.FoundBy {
		foundBy = append(foundBy, spec.ShadowFindingSource{
			FindingId: src.FindingID, ConnectionId: src.ConnectionID, ConnectionName: src.ConnectionName, Present: src.Present,
		})
	}
	return spec.ShadowFindingSummary{
		Id: f.ID.String(), ConnectionId: f.ConnectionID.String(), ConnectionName: row.ConnectionName,
		Provider: f.Provider, Kind: f.Kind, ExternalId: f.ExternalID, DisplayName: f.DisplayName,
		Scope: f.Scope, State: f.State,
		OwnerHint: toShadowOwnerHint(f.OwnerHint), ProviderCreatedAt: f.ProviderCreatedAt,
		FirstSeenAt: f.FirstSeenAt, LastSeenAt: f.LastSeenAt, Present: f.Present, FoundBy: foundBy,
		Onboarded: f.LinkedAgent != "", LinkedProject: optionalString(f.LinkedProject),
		LinkedAgent: optionalString(f.LinkedAgent), OnboardedAt: f.OnboardedAt,
		ReviewedBy: shadowReviewedBy(&f), DeletedAt: *spec.NewNullableTime(f.DeletedAt),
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

func toShadowFindingDetail(v *services.ShadowFindingView) spec.ShadowFindingDetail {
	sum := toShadowFindingSummary(&v.Row)
	f := v.Row.ShadowFinding
	out := spec.ShadowFindingDetail{
		Id: sum.Id, ConnectionId: sum.ConnectionId, ConnectionName: sum.ConnectionName, Provider: sum.Provider,
		Kind: sum.Kind, ExternalId: sum.ExternalId, DisplayName: sum.DisplayName, Scope: sum.Scope, State: sum.State,
		OwnerHint: sum.OwnerHint, ProviderCreatedAt: sum.ProviderCreatedAt,
		FirstSeenAt: sum.FirstSeenAt, LastSeenAt: sum.LastSeenAt, Present: sum.Present, FoundBy: sum.FoundBy,
		Onboarded: sum.Onboarded, LinkedProject: sum.LinkedProject, LinkedAgent: sum.LinkedAgent,
		OnboardedAt: sum.OnboardedAt, OnboardedBy: optionalString(f.OnboardedBy), ReviewedBy: sum.ReviewedBy,
		Attributes: sa.AllowedFindingAttributes(f.Kind, f.Attributes), Related: make([]spec.ShadowFindingRelation, 0, len(v.Related)),
		Signals: make([]spec.ShadowFindingSignal, 0, len(v.Signals)), DeletedAt: sum.DeletedAt,
	}
	for _, rel := range v.Related {
		out.Related = append(out.Related, spec.ShadowFindingRelation{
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
		out.Signals = append(out.Signals, spec.ShadowFindingSignal{
			Code: sig.Code, Name: d.Name, Source: sig.Source, Condition: d.Condition, Observed: observed, DetectedAt: sig.DetectedAt,
		})
	}
	return out
}
