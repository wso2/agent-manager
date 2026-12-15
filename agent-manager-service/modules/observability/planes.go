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

package observability

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// planesTable holds the organizations' own observability planes.
const planesTable = "mod_observability_planes"

const (
	// PermPlaneManage lets an organization's admin connect, read and
	// disconnect the organization's own plane and make its credential.
	PermPlaneManage = "plane:manage"
	// PlaneManage is PermPlaneManage's full name, as the host names it.
	PlaneManage = "observability:plane:manage"
	// The plane routes' audit actions.
	auditPlaneCreate = "plane:create"
	auditPlaneRotate = "plane:rotate"
	auditPlaneDelete = "plane:delete"
	// planeLive is how recently a plane must have reported to count as
	// connected; observability-query reports every 30 seconds.
	planeLive = staleReport
	// maxAddress caps a plane address, as its column does.
	maxAddress = 2048
	// planeSubjectPrefix starts the subject of an organization's plane
	// credential; a new UUID follows, so each credential's is its own.
	planeSubjectPrefix = "observability-query/"
	// Which plane GET /observability/setup names.
	sharedPlane = "shared"
	ownPlane    = "own"
)

// plane is an organization's own observability plane: where its agents and
// gateways send spans and where its traces are read, and the credential its
// observability-query heartbeats with. Subject is that credential's subject.
type plane struct {
	OrgID               string     `gorm:"column:org_id;primaryKey"`
	OTLPEndpoint        string     `gorm:"column:otlp_endpoint"`
	GatewayOTLPEndpoint string     `gorm:"column:gateway_otlp_endpoint"`
	QueryURL            string     `gorm:"column:query_url"`
	CredentialID        string     `gorm:"column:credential_id"`
	Subject             string     `gorm:"column:subject"`
	ConnectedBy         *string    `gorm:"column:connected_by"`
	ConnectedAt         time.Time  `gorm:"column:connected_at"`
	LastSeenAt          *time.Time `gorm:"column:last_seen_at"`
	Store               *string    `gorm:"column:store"`
	StoreReachable      *bool      `gorm:"column:store_reachable"`
	NewestSpan          *time.Time `gorm:"column:newest_span"`
	ReportError         *string    `gorm:"column:report_error"`
}

func (plane) TableName() string { return planesTable }

// findPlane is orgID's own plane, in any case, or gorm.ErrRecordNotFound.
func findPlane(ctx context.Context, db *gorm.DB, orgID string) (plane, error) {
	var row plane
	orgID, ok := orgKey(orgID)
	if !ok {
		return row, gorm.ErrRecordNotFound
	}
	err := db.WithContext(ctx).Where("org_id = ?", orgID).Take(&row).Error
	return row, err
}

// eventPublisher records the module's events in a transaction: the module's runtime.
type eventPublisher interface {
	PublishTx(ctx context.Context, tx *gorm.DB, eventType string, data any) error
}

// planeHost issues and revokes observability-query's credentials and
// records the module's events: the module's runtime.
type planeHost interface {
	eventPublisher
	IssueCredential(ctx context.Context, req modkit.CredentialRequest) (modkit.Credential, error)
	RevokeCredential(ctx context.Context, id string) error
}

// planes serves the routes an organization's admin connects, reads and
// disconnects the organization's own plane with. The organization is always
// the caller's; amp-api never calls the plane.
type planes struct {
	db   func() *gorm.DB
	host planeHost
	log  *slog.Logger
}

// PlaneAddresses are an own plane's addresses, as agents, gateways and
// browsers reach it.
type PlaneAddresses struct {
	OTLPEndpoint        string `json:"otlpEndpoint"`
	GatewayOTLPEndpoint string `json:"gatewayOtlpEndpoint"`
	QueryURL            string `json:"queryUrl"`
}

// PlaneReport is an own plane's last report of its trace store's health.
type PlaneReport struct {
	Store          string     `json:"store"`
	StoreReachable *bool      `json:"storeReachable,omitempty"`
	NewestSpan     *time.Time `json:"newestSpan,omitempty"`
	Error          string     `json:"error,omitempty"`
}

// PlaneView is an own plane as the routes show it, without its credential.
type PlaneView struct {
	PlaneAddresses
	CredentialID string       `json:"credentialId"`
	ConnectedBy  string       `json:"connectedBy,omitempty"`
	ConnectedAt  time.Time    `json:"connectedAt"`
	Connected    bool         `json:"connected"`
	LastSeenAt   *time.Time   `json:"lastSeenAt,omitempty"`
	Report       *PlaneReport `json:"report,omitempty"`
}

// PlaneCredential is a plane with its credential, which is shown only here.
type PlaneCredential struct {
	Plane      PlaneView `json:"plane"`
	Credential string    `json:"credential"`
}

// view is row as the routes show it at now.
func (row plane) view(now time.Time) PlaneView {
	v := PlaneView{
		PlaneAddresses: PlaneAddresses{
			OTLPEndpoint: row.OTLPEndpoint, GatewayOTLPEndpoint: row.GatewayOTLPEndpoint, QueryURL: row.QueryURL,
		},
		CredentialID: row.CredentialID, ConnectedAt: row.ConnectedAt.UTC(),
	}
	if row.ConnectedBy != nil {
		v.ConnectedBy = *row.ConnectedBy
	}
	if row.LastSeenAt != nil {
		seen := row.LastSeenAt.UTC()
		v.LastSeenAt, v.Connected = &seen, now.Sub(seen) <= planeLive
	}
	if row.Store != nil {
		v.Report = &PlaneReport{Store: *row.Store, StoreReachable: row.StoreReachable}
		if row.NewestSpan != nil {
			newest := row.NewestSpan.UTC()
			v.Report.NewestSpan = &newest
		}
		if row.ReportError != nil {
			v.Report.Error = *row.ReportError
		}
	}
	return v
}

// checkPlaneAddresses checks the shape of the three addresses only: amp-api
// never calls them. Each is an http(s) URL with a host and no login, query or
// fragment; the gateway address is a host and port alone, and the query URL
// is https unless its host is this machine, as the module's settings are.
// The error names the field, and never holds the value.
func checkPlaneAddresses(a PlaneAddresses) (PlaneAddresses, error) {
	otlp, err := checkBaseURL("otlp-endpoint", a.OTLPEndpoint)
	if err = addressError("otlpEndpoint", a.OTLPEndpoint, otlp, err); err != nil {
		return PlaneAddresses{}, err
	}
	gateway, err := checkGatewayURL(a.GatewayOTLPEndpoint)
	if err = addressError("gatewayOtlpEndpoint", a.GatewayOTLPEndpoint, gateway, err); err != nil {
		return PlaneAddresses{}, err
	}
	query, err := checkBaseURL("query-url", a.QueryURL)
	if err = addressError("queryUrl", a.QueryURL, query, err); err != nil {
		return PlaneAddresses{}, err
	}
	return PlaneAddresses{OTLPEndpoint: otlp, GatewayOTLPEndpoint: gateway, QueryURL: query}, nil
}

// addressError is why field's address raw, checked as v with err, is refused, or nil.
func addressError(field, raw, v string, err error) error {
	switch {
	case raw == "":
		return fmt.Errorf("%s is required", field)
	case err != nil:
		return fmt.Errorf("%s %w", field, err)
	case len(raw) > maxAddress || len(v) > maxAddress:
		return fmt.Errorf("%s is longer than %d characters", field, maxAddress)
	}
	return nil
}

// getPlane serves GET /observability/plane: the caller's organization's own
// plane, whether it reported lately and its last report; 404 when the
// organization uses the shared plane.
func (p planes) getPlane(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	row, err := findPlane(ctx, p.db(), modkit.OrgID(ctx))
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeError(w, http.StatusNotFound, "the organization has no observability plane of its own; it uses the shared one")
	case err != nil:
		p.fail(w, r, "reading the organization's plane", err)
	default:
		writeJSON(w, http.StatusOK, row.view(time.Now()))
	}
}

// connect serves POST /observability/plane: it makes a credential for the
// caller's organization's own plane, saves the plane and returns the
// credential once. From then on the organization's work goes to that plane;
// its gateways are sent the plane's address once the plane first reports.
func (p planes) connect(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var body PlaneAddresses
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*maxAddress))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "the body holds otlpEndpoint, gatewayOtlpEndpoint and queryUrl, and nothing else")
		return
	}
	addrs, err := checkPlaneAddresses(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	orgID, ok := orgKey(modkit.OrgID(ctx))
	if !ok {
		writeError(w, http.StatusBadRequest, "the caller names no organization")
		return
	}
	modkit.AuditResource(ctx, "plane", orgID, orgID)
	modkit.AuditDetail(ctx, "otlpEndpoint", addrs.OTLPEndpoint)
	modkit.AuditDetail(ctx, "gatewayOtlpEndpoint", addrs.GatewayOTLPEndpoint)
	modkit.AuditDetail(ctx, "queryUrl", addrs.QueryURL)
	if _, err := findPlane(ctx, p.db(), orgID); err == nil {
		writeError(w, http.StatusConflict, "the organization's own plane is already connected: make a new credential, or disconnect it first")
		return
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		p.fail(w, r, "reading the organization's plane", err)
		return
	}
	subject := planeSubjectPrefix + uuid.NewString()
	cred, err := p.host.IssueCredential(ctx, modkit.CredentialRequest{Workload: QueryWorkload, Subject: subject, OrgID: orgID})
	if err != nil {
		p.fail(w, r, "making the plane's credential", err)
		return
	}
	modkit.AuditDetail(ctx, "credentialId", cred.ID)
	row := plane{
		OrgID: orgID, OTLPEndpoint: addrs.OTLPEndpoint, GatewayOTLPEndpoint: addrs.GatewayOTLPEndpoint, QueryURL: addrs.QueryURL,
		CredentialID: cred.ID, Subject: subject, ConnectedBy: principal(ctx), ConnectedAt: dbx.Now(),
	}
	inserted, err := dbx.InsertIfAbsent(p.db().WithContext(ctx), &row)
	if err != nil || !inserted {
		p.revoke(ctx, cred.ID)
		if err != nil {
			p.fail(w, r, "saving the organization's plane", err)
			return
		}
		writeError(w, http.StatusConflict, "the organization's own plane is already connected: make a new credential, or disconnect it first")
		return
	}
	p.log.InfoContext(ctx, "observability: an organization connected its own plane", "org", orgID, "credential", cred.ID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, PlaneCredential{Plane: row.view(time.Now()), Credential: cred.Secret})
}

// rotate serves POST /observability/plane/rotate-credential: the old
// credential is revoked first, so it stops working at once, then a new one is
// made and returned once. A failure part way leaves the plane with no working
// credential, and calling it again finishes the job.
func (p planes) rotate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	row, err := findPlane(ctx, p.db(), modkit.OrgID(ctx))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		writeError(w, http.StatusNotFound, "the organization has no observability plane of its own")
		return
	} else if err != nil {
		p.fail(w, r, "reading the organization's plane", err)
		return
	}
	orgID := row.OrgID
	modkit.AuditResource(ctx, "plane", orgID, orgID)
	modkit.AuditDetail(ctx, "revokedCredentialId", row.CredentialID)
	if err := p.host.RevokeCredential(ctx, row.CredentialID); err != nil && !errors.Is(err, modkit.ErrNotFound) {
		p.fail(w, r, "revoking the plane's credential", err)
		return
	}
	subject := planeSubjectPrefix + uuid.NewString()
	cred, err := p.host.IssueCredential(ctx, modkit.CredentialRequest{Workload: QueryWorkload, Subject: subject, OrgID: orgID})
	if err != nil {
		p.fail(w, r, "making the plane's credential", err)
		return
	}
	modkit.AuditDetail(ctx, "credentialId", cred.ID)
	res := p.db().WithContext(ctx).Model(&plane{}).Where("org_id = ? AND credential_id = ?", orgID, row.CredentialID).
		Updates(map[string]any{"credential_id": cred.ID, "subject": subject})
	if res.Error != nil || res.RowsAffected == 0 {
		p.revoke(ctx, cred.ID)
		if res.Error != nil {
			p.fail(w, r, "saving the plane's credential", res.Error)
			return
		}
		writeError(w, http.StatusConflict, "the organization's plane changed meanwhile; try again")
		return
	}
	p.log.InfoContext(ctx, "observability: an organization made a new credential for its own plane", "org", orgID,
		"credential", cred.ID, "revoked", row.CredentialID)
	row.CredentialID, row.Subject = cred.ID, subject
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, PlaneCredential{Plane: row.view(time.Now()), Credential: cred.Secret})
}

// disconnect serves DELETE /observability/plane: it revokes the plane's
// credential and removes the plane, so the organization's work goes to the
// shared plane again, and its gateways are sent the shared plane's address at
// once. Its older traces stay on the plane.
func (p planes) disconnect(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	row, err := findPlane(ctx, p.db(), modkit.OrgID(ctx))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		writeError(w, http.StatusNotFound, "the organization has no observability plane of its own")
		return
	} else if err != nil {
		p.fail(w, r, "reading the organization's plane", err)
		return
	}
	orgID := row.OrgID
	modkit.AuditResource(ctx, "plane", orgID, orgID)
	modkit.AuditDetail(ctx, "revokedCredentialId", row.CredentialID)
	if err := p.host.RevokeCredential(ctx, row.CredentialID); err != nil && !errors.Is(err, modkit.ErrNotFound) {
		p.fail(w, r, "revoking the plane's credential", err)
		return
	}
	errChanged := errors.New("changed")
	err = p.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("org_id = ? AND credential_id = ?", orgID, row.CredentialID).Delete(&plane{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errChanged
		}
		return p.host.PublishTx(ctx, tx, spankeyv1.PlaneChanged.Name(), spankeyv1.PlaneChange{OrgID: orgID})
	})
	switch {
	case errors.Is(err, errChanged):
		writeError(w, http.StatusConflict, "the organization's plane changed meanwhile; try again")
	case err != nil:
		p.fail(w, r, "removing the organization's plane", err)
	default:
		p.log.InfoContext(ctx, "observability: an organization disconnected its own plane", "org", orgID, "revoked", row.CredentialID)
		w.WriteHeader(http.StatusNoContent)
	}
}

// revoke revokes a credential a failed call made, logging a failure.
func (p planes) revoke(ctx context.Context, id string) {
	if err := p.host.RevokeCredential(context.WithoutCancel(ctx), id); err != nil {
		p.log.ErrorContext(ctx, "observability: revoking an unused plane credential failed", "credential", id, "error", err)
	}
}

// fail answers a failure with 500, logging what failed.
func (p planes) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	p.log.ErrorContext(r.Context(), "observability: "+what+" failed", "org", modkit.OrgID(r.Context()), "error", err)
	writeError(w, http.StatusInternalServerError, what+" failed")
}

// principal is the caller's user, or nil.
func principal(ctx context.Context) *string {
	if u := modkit.PrincipalFrom(ctx).User; u != "" {
		return &u
	}
	return nil
}

// served is whose work a calling plane may take: org's, for a plane connected
// with an organization's credential, else, for the shared plane, every
// organization's with no plane of its own.
type served struct {
	org     string
	subject string
}

// only narrows q to the rows of the organizations s serves.
func (s served) only(q *gorm.DB) *gorm.DB {
	if s.org != "" {
		return q.Where("org_id = ?", s.org)
	}
	return q.Where("org_id NOT IN (SELECT org_id FROM " + planesTable + ")")
}

// servedBy checks that the caller of an internal route is observability-query
// and says whose work it may take. A plane connected with an organization's
// credential is served only while that organization's row names the
// credential's subject: once the credential is replaced or the plane
// disconnected, the tokens it already holds get nothing. It answers a
// refusal itself.
func servedBy(w http.ResponseWriter, r *http.Request, db func() *gorm.DB, log *slog.Logger, refusal string) (served, bool) {
	wl, ok := modkit.WorkloadFrom(r.Context())
	if !ok || wl.Name != QueryWorkload {
		writeError(w, http.StatusForbidden, refusal)
		return served{}, false
	}
	if wl.OrgID == "" {
		return served{}, true
	}
	var n int64
	err := db().WithContext(r.Context()).Model(&plane{}).Where("org_id = ? AND subject = ?", wl.OrgID, wl.Subject).Count(&n).Error
	switch {
	case err != nil:
		log.ErrorContext(r.Context(), "observability: reading the calling plane failed", "org", wl.OrgID, "error", err)
		writeError(w, http.StatusInternalServerError, "reading the calling plane failed")
		return served{}, false
	case n == 0:
		writeError(w, http.StatusUnauthorized, "this observability plane's credential was replaced, or its organization disconnected it")
		return served{}, false
	}
	return served{org: wl.OrgID, subject: wl.Subject}, true
}
