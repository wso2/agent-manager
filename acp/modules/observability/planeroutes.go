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
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modules/observability/obsproto"
	"github.com/wso2/agent-manager/acp/pkg/dbx"
)

const (
	// PermPlaneManage lets an organization's admin connect, read, join, leave and disconnect an observability plane.
	PermPlaneManage = "plane:manage"
	// PlaneManage is PermPlaneManage's full name, as the host names it.
	PlaneManage = "observability:plane:manage"
	// The plane routes' audit actions.
	auditPlaneConnect    = "plane:connect"
	auditPlaneCredential = "plane:new_credential"
	auditPlaneJoinCode   = "plane:make_join_code"
	auditPlaneJoin       = "plane:join"
	auditPlaneRemove     = "plane:remove_organization"
	auditPlaneDisconnect = "plane:disconnect"
	// maxAddress caps a plane address, as its column does.
	maxAddress = 2048
	// maxPlaneName caps a plane's name, as its column does.
	maxPlaneName = 128
	// joinCodeLifetime is how long a join code works.
	joinCodeLifetime = time.Hour
	// joinCodePrefix starts a join code, so it is known for what it is.
	joinCodePrefix = "obsjoin_"
)

// planeAuditActions are the plane routes' audit actions; no record holds a credential or a join code.
var planeAuditActions = []modkit.AuditAction{
	{
		Name: auditPlaneConnect, Class: "credential", Description: "Connect an observability plane",
		Details: map[string]string{
			"planeName": "name", "otlpEndpoint": "url", "gatewayOtlpEndpoint": "url", "controllerUrl": "url", "credentialId": "identifier",
		},
	},
	{
		Name: auditPlaneCredential, Class: "credential", Description: "Make a new credential for an observability plane",
		Details: map[string]string{"credentialId": "identifier", "revokedCredentialId": "identifier"},
	},
	{
		Name: auditPlaneJoinCode, Class: "credential", Description: "Make a join code for an observability plane",
		Details: map[string]string{"expiresIn": "count"},
	},
	{Name: auditPlaneJoin, Severity: "warning", Description: "Join an observability plane another organization runs", Details: map[string]string{"ownerOrgId": "identifier"}},
	{Name: auditPlaneRemove, Severity: "warning", Description: "Remove an organization from an observability plane", Details: map[string]string{"removedOrgId": "identifier"}},
	{
		Name: auditPlaneDisconnect, Class: "credential", Description: "Leave or disconnect an observability plane",
		Details: map[string]string{"left": "flag", "revokedCredentialId": "identifier"},
	},
}

// planeHost makes and revokes connected planes' credentials: the module's runtime.
type planeHost interface {
	IssueCredential(ctx context.Context, req modkit.CredentialRequest) (modkit.Credential, error)
	RevokeCredential(ctx context.Context, id string) error
}

// planes serves the routes an organization's admin connects, reads, joins, leaves and disconnects a plane with. The
// organization is always the caller's; acp-api never calls a plane.
type planes struct {
	db   func() *gorm.DB
	host planeHost
	core func() modkit.CoreAPI
	hub  *hub
	log  *slog.Logger
}

// issue makes a plane credential bound to no organization, since a plane may serve several.
func (p *planes) issue(ctx context.Context) (string, modkit.Credential, error) {
	subject := planeSubjectPrefix + uuid.NewString()
	cred, err := p.host.IssueCredential(modkit.WithOrgID(ctx, ""), modkit.CredentialRequest{Workload: PlaneWorkload, Subject: subject})
	return subject, cred, err
}

// planeRoute is one plane route.
type planeRoute struct {
	method, path string
	h            http.HandlerFunc
	audit        string
}

// planeRoutes mounts the plane routes: the organization's admin's alone, and each change recorded before it runs.
func planeRoutes(rt modkit.Runtime, p planes) {
	for _, r := range []planeRoute{
		{http.MethodGet, "/observability/plane", p.getPlane, ""},
		{http.MethodPost, "/observability/plane", p.connect, auditPlaneConnect},
		{http.MethodDelete, "/observability/plane", p.disconnect, auditPlaneDisconnect},
		{http.MethodPost, "/observability/plane/credential", p.newCredential, auditPlaneCredential},
		{http.MethodPost, "/observability/plane/join-codes", p.makeJoinCode, auditPlaneJoinCode},
		{http.MethodPost, "/observability/plane/join", p.join, auditPlaneJoin},
		{http.MethodDelete, "/observability/plane/organizations/{orgId}", p.removeOrg, auditPlaneRemove},
	} {
		var opts []modkit.RouteOption
		if r.audit != "" {
			opts = append(opts, modkit.Audit(r.audit), modkit.AuditFailClosed())
		}
		rt.Handle(r.method, r.path, PermPlaneManage, r.h, opts...)
	}
}

// planeAddresses are a plane's addresses, as agents, gateways and browsers reach it.
type planeAddresses struct {
	OTLPEndpoint, GatewayOTLPEndpoint, ControllerURL string
}

// PlaneReport is a plane's newest report of its trace store's health.
type PlaneReport struct {
	Store          string     `json:"store"`
	StoreReachable *bool      `json:"storeReachable,omitempty"`
	NewestSpan     *time.Time `json:"newestSpan,omitempty"`
	Error          string     `json:"error,omitempty"`
	ReportedAt     time.Time  `json:"reportedAt"`
}

// PlaneOrganization is an organization a plane serves, as its owner sees it.
type PlaneOrganization struct {
	ID       string    `json:"id"`
	Handle   string    `json:"handle,omitempty"`
	Owner    bool      `json:"owner"`
	JoinedAt time.Time `json:"joinedAt"`
}

// PlaneDocument is a plane as its page shows it: never its credential or a join code. The server sets its metadata,
// named and identified by the plane's ID, and its status.
type PlaneDocument struct {
	APIVersion string            `json:"apiVersion"`
	Kind       string            `json:"kind"`
	Metadata   *DocumentMetadata `json:"metadata,omitempty"`
	Spec       PlaneSpec         `json:"spec"`
	Status     *PlaneStatus      `json:"status,omitempty"`
}

// PlaneSpec is the plane's name and the addresses agents, gateways and browsers reach it at.
type PlaneSpec struct {
	Name                string `json:"name"`
	OTLPEndpoint        string `json:"otlpEndpoint"`
	GatewayOTLPEndpoint string `json:"gatewayOtlpEndpoint"`
	ControllerURL       string `json:"controllerUrl"`
}

// PlaneStatus is the plane as the caller's organization sees it now. Serving says whether it serves that organization;
// the owner's organization moves onto it when it first opens the channel.
type PlaneStatus struct {
	Owner         bool                `json:"owner"`
	Serving       bool                `json:"serving"`
	Connected     bool                `json:"connected"`
	CredentialID  string              `json:"credentialId,omitempty"`
	ConnectedBy   string              `json:"connectedBy,omitempty"`
	FirstOpenedAt *time.Time          `json:"firstOpenedAt,omitempty"`
	LastSeenAt    *time.Time          `json:"lastSeenAt,omitempty"`
	Report        *PlaneReport        `json:"report,omitempty"`
	Organizations []PlaneOrganization `json:"organizations,omitempty"`
}

// PlaneCredential is a plane with its credential, which is shown only here.
type PlaneCredential struct {
	Plane      PlaneDocument `json:"plane"`
	Credential string        `json:"credential"`
}

// JoinCode is a join code, shown only here.
type JoinCode struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// JoinPlaneRequest is what joining a plane takes.
type JoinPlaneRequest struct {
	Code string `json:"code"`
}

// errPlaneChanged is a plane that changed between reading and writing it; errPlaneShared, one that other
// organizations are on.
var (
	errPlaneChanged = errors.New("the plane changed meanwhile")
	errPlaneShared  = errors.New("other organizations are on the plane")
)

// callerPlane is the plane of the caller's organization: the one it owns, else the one it is on. found is false for neither.
func (p planes) callerPlane(ctx context.Context, db *gorm.DB, org string) (row plane, owner, found bool, err error) {
	var rows []plane
	if err := db.WithContext(ctx).Where("owner_org_id = ?", org).Limit(1).Find(&rows).Error; err != nil {
		return plane{}, false, false, err
	}
	if len(rows) == 1 {
		return rows[0], true, true, nil
	}
	on := db.WithContext(ctx).Model(&planeOrg{}).Select("plane_id").Where("org_id = ?", org)
	if err := db.WithContext(ctx).Where("id IN (?)", on).Limit(1).Find(&rows).Error; err != nil {
		return plane{}, false, false, err
	}
	if len(rows) == 1 {
		return rows[0], false, true, nil
	}
	return plane{}, false, false, nil
}

// document is row as org, its owner or not, sees it now.
func (p planes) document(ctx context.Context, row plane, org string, owner bool) (PlaneDocument, error) {
	db := p.db().WithContext(ctx)
	connected := row.ConnectedAt.UTC()
	v := &PlaneStatus{Owner: owner}
	doc := PlaneDocument{
		APIVersion: apiVersion, Kind: kindPlane,
		Metadata: &DocumentMetadata{Name: row.ID, UID: row.ID, CreationTimestamp: &connected},
		Spec: PlaneSpec{
			Name: row.Name, OTLPEndpoint: row.OTLPEndpoint, GatewayOTLPEndpoint: row.GatewayOTLPEndpoint, ControllerURL: row.ControllerURL,
		},
		Status: v,
	}
	if owner && row.ConnectedBy != nil {
		v.ConnectedBy = *row.ConnectedBy
	}
	if row.FirstOpenedAt != nil {
		opened := row.FirstOpenedAt.UTC()
		v.FirstOpenedAt = &opened
	}
	var state planeState
	if err := db.Where("plane_id = ?", row.ID).Limit(1).Find(&state).Error; err != nil {
		return PlaneDocument{}, err
	}
	now := time.Now()
	switch {
	case state.SeenAt != nil:
		seen := state.SeenAt.UTC()
		v.LastSeenAt, v.Connected = &seen, now.Sub(seen) <= seenFor
	case row.ReportedAt != nil:
		seen := row.ReportedAt.UTC()
		v.LastSeenAt = &seen
	}
	if row.Store != nil && row.ReportedAt != nil {
		v.Report = &PlaneReport{Store: *row.Store, StoreReachable: row.StoreReachable, ReportedAt: row.ReportedAt.UTC()}
		if row.NewestSpan != nil {
			newest := row.NewestSpan.UTC()
			v.Report.NewestSpan = &newest
		}
		if row.ReportError != nil {
			v.Report.Error = *row.ReportError
		}
	}
	var on []planeOrg
	if err := db.Where("plane_id = ?", row.ID).Order("joined_at, org_id").Find(&on).Error; err != nil {
		return PlaneDocument{}, err
	}
	for _, o := range on {
		key, _ := orgKey(o.OrgID)
		if key == org {
			v.Serving = true
		}
		if !owner {
			continue
		}
		po := PlaneOrganization{ID: key, Owner: key == row.OwnerOrgID, JoinedAt: o.JoinedAt.UTC()}
		switch {
		case o.OrgHandle != nil:
			po.Handle = *o.OrgHandle
		case po.Owner:
			// The owner moves on at the plane's first open, where no handle is looked up.
			got, err := p.core().GetOrg(ctx, key)
			switch {
			case err == nil && got.Handle != key:
				po.Handle = got.Handle
			case err != nil && !errors.Is(err, modkit.ErrNotFound):
				p.log.WarnContext(ctx, "observability: reading the plane owner's handle failed; showing its ID", "org", key, "plane", row.ID, "error", err)
			}
		}
		v.Organizations = append(v.Organizations, po)
	}
	if owner {
		v.CredentialID = row.CredentialID
	}
	return doc, nil
}

// getPlane serves GET /observability/plane: the plane the caller's organization owns or is on, without its credential.
func (p planes) getPlane(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	org, ok := orgKey(modkit.OrgID(ctx))
	if !ok {
		writeError(w, http.StatusBadRequest, "the caller names no organization")
		return
	}
	row, owner, found, err := p.callerPlane(ctx, p.db(), org)
	if err != nil {
		p.fail(w, r, "reading the organization's plane", err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "the organization has connected and joined no observability plane")
		return
	}
	v, err := p.document(ctx, row, org, owner)
	if err != nil {
		p.fail(w, r, "reading the organization's plane", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// connect serves POST /observability/plane: it makes the plane's row and its credential, which it returns once. The
// caller's organization moves onto the plane when the plane first opens the channel, not now.
func (p planes) connect(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var doc PlaneDocument
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*maxAddress))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		writeError(w, http.StatusBadRequest, "spec holds name, otlpEndpoint, gatewayOtlpEndpoint and controllerUrl, and nothing else")
		return
	}
	if err := checkEnvelope(doc.APIVersion, doc.Kind, kindPlane); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	body := doc.Spec
	name, err := checkPlaneName(body.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	addrs, err := checkPlaneAddresses(planeAddresses{OTLPEndpoint: body.OTLPEndpoint, GatewayOTLPEndpoint: body.GatewayOTLPEndpoint, ControllerURL: body.ControllerURL})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	org, ok := orgKey(modkit.OrgID(ctx))
	if !ok {
		writeError(w, http.StatusBadRequest, "the caller names no organization")
		return
	}
	id := uuid.NewString()
	modkit.AuditResource(ctx, "plane", id, name)
	modkit.AuditDetail(ctx, "planeName", name)
	modkit.AuditDetail(ctx, "otlpEndpoint", addrs.OTLPEndpoint)
	modkit.AuditDetail(ctx, "gatewayOtlpEndpoint", addrs.GatewayOTLPEndpoint)
	modkit.AuditDetail(ctx, "controllerUrl", addrs.ControllerURL)
	var owned int64
	if err := p.db().WithContext(ctx).Model(&plane{}).Where("owner_org_id = ?", org).Count(&owned).Error; err != nil {
		p.fail(w, r, "reading the organization's plane", err)
		return
	}
	if owned > 0 {
		writeError(w, http.StatusConflict, "the organization already connected a plane: make a new credential, or disconnect it first")
		return
	}
	on, err := p.hub.planeFor(ctx, p.db(), org)
	if err != nil {
		p.fail(w, r, "reading the organization's plane", err)
		return
	}
	if on != "" && on != obsproto.SharedPlane {
		writeError(w, http.StatusConflict, "the organization is on another organization's plane: leave it before connecting one of its own")
		return
	}
	subject, cred, err := p.issue(ctx)
	if err != nil {
		p.fail(w, r, "making the plane's credential", err)
		return
	}
	modkit.AuditDetail(ctx, "credentialId", cred.ID)
	row := plane{
		ID: id, Name: name, OwnerOrgID: org, OTLPEndpoint: addrs.OTLPEndpoint, GatewayOTLPEndpoint: addrs.GatewayOTLPEndpoint,
		ControllerURL: addrs.ControllerURL, CredentialID: cred.ID, Subject: subject, ConnectedBy: principal(ctx), ConnectedAt: dbx.Now(),
	}
	inserted, err := dbx.InsertIfAbsent(p.db().WithContext(ctx), &row)
	if err != nil || !inserted {
		p.revoke(ctx, cred.ID)
		if err != nil {
			p.fail(w, r, "saving the plane", err)
			return
		}
		writeError(w, http.StatusConflict, "the organization already connected a plane: make a new credential, or disconnect it first")
		return
	}
	v, err := p.document(ctx, row, org, true)
	if err != nil {
		p.fail(w, r, "reading the plane", err)
		return
	}
	p.log.InfoContext(ctx, "observability: an organization connected an observability plane", "org", org, "plane", id, "credential", cred.ID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, PlaneCredential{Plane: v, Credential: cred.Secret})
}

// owned is the plane the caller's organization owns; it answers itself when there is none.
func (p planes) owned(w http.ResponseWriter, r *http.Request) (plane, string, bool) {
	ctx := r.Context()
	org, ok := orgKey(modkit.OrgID(ctx))
	if !ok {
		writeError(w, http.StatusBadRequest, "the caller names no organization")
		return plane{}, "", false
	}
	row, owner, found, err := p.callerPlane(ctx, p.db(), org)
	switch {
	case err != nil:
		p.fail(w, r, "reading the organization's plane", err)
		return plane{}, "", false
	case !found:
		writeError(w, http.StatusNotFound, "the organization has connected no observability plane")
		return plane{}, "", false
	case !owner:
		writeError(w, http.StatusForbidden, "only the organization that connected the plane may do this")
		return plane{}, "", false
	}
	modkit.AuditResource(ctx, "plane", row.ID, row.Name)
	return row, org, true
}

// newCredential serves POST /observability/plane/credential: the old credential is revoked first, so it stops at
// once and an open channel closes at its next ping, then a new one is made and returned once.
func (p planes) newCredential(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	row, org, ok := p.owned(w, r)
	if !ok {
		return
	}
	modkit.AuditDetail(ctx, "revokedCredentialId", row.CredentialID)
	if err := p.host.RevokeCredential(ctx, row.CredentialID); err != nil && !errors.Is(err, modkit.ErrNotFound) {
		p.fail(w, r, "revoking the plane's credential", err)
		return
	}
	subject, cred, err := p.issue(ctx)
	if err != nil {
		p.fail(w, r, "making the plane's credential", err)
		return
	}
	modkit.AuditDetail(ctx, "credentialId", cred.ID)
	res := p.db().WithContext(ctx).Model(&plane{}).Where("id = ? AND credential_id = ?", row.ID, row.CredentialID).
		Updates(map[string]any{"credential_id": cred.ID, "subject": subject})
	if res.Error != nil || res.RowsAffected == 0 {
		p.revoke(ctx, cred.ID)
		if res.Error != nil {
			p.fail(w, r, "saving the plane's credential", res.Error)
			return
		}
		writeError(w, http.StatusConflict, "the plane changed meanwhile; try again")
		return
	}
	revoked := row.CredentialID
	row.CredentialID, row.Subject = cred.ID, subject
	v, err := p.document(ctx, row, org, true)
	if err != nil {
		p.fail(w, r, "reading the plane", err)
		return
	}
	p.log.InfoContext(ctx, "observability: made a new credential for an observability plane", "plane", row.ID,
		"credential", cred.ID, "revoked", revoked)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, PlaneCredential{Plane: v, Credential: cred.Secret})
}

// makeJoinCode serves POST /observability/plane/join-codes: a code another organization's admin joins the plane with,
// shown once, kept as a hash, used once and good for an hour. A new code replaces the last.
func (p planes) makeJoinCode(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	row, _, ok := p.owned(w, r)
	if !ok {
		return
	}
	if row.FirstOpenedAt == nil {
		writeError(w, http.StatusConflict, "the plane hasn't opened its channel yet: start it before others join")
		return
	}
	code, hash, err := newJoinCode()
	if err != nil {
		p.fail(w, r, "making a join code", err)
		return
	}
	expires := dbx.Now().Add(joinCodeLifetime)
	modkit.AuditDetail(ctx, "expiresIn", int64(joinCodeLifetime/time.Second))
	err = p.db().WithContext(ctx).Model(&plane{}).Where("id = ?", row.ID).
		Updates(map[string]any{"join_code_hash": hash, "join_code_expires_at": expires}).Error
	if err != nil {
		p.fail(w, r, "saving the join code", err)
		return
	}
	p.log.InfoContext(ctx, "observability: made a join code for an observability plane", "plane", row.ID, "expiresAt", expires)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, JoinCode{Code: code, ExpiresAt: expires.UTC()})
}

// join serves POST /observability/plane/join: the caller's organization moves at once onto the plane a join code is
// for, and the code is used up.
func (p planes) join(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var body JoinPlaneRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || !strings.HasPrefix(body.Code, joinCodePrefix) {
		writeError(w, http.StatusBadRequest, "the body holds a join code, and nothing else")
		return
	}
	org, ok := orgKey(modkit.OrgID(ctx))
	if !ok {
		writeError(w, http.StatusBadRequest, "the caller names no organization")
		return
	}
	handle := ""
	if o, err := p.core().GetOrg(ctx, org); err == nil && o.Handle != org {
		handle = o.Handle
	}
	hash := hashJoinCode(body.Code)
	var joined plane
	status, msg := 0, ""
	err := p.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []plane
		if err := tx.Where("join_code_hash = ? AND join_code_expires_at > ?", hash, dbx.Now()).Limit(1).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			status, msg = http.StatusBadRequest, "the join code is not one that works: it is wrong, used or older than an hour"
			return nil
		}
		joined = rows[0]
		modkit.AuditResource(ctx, "plane", joined.ID, joined.Name)
		modkit.AuditDetail(ctx, "ownerOrgId", joined.OwnerOrgID)
		var owns int64
		if err := tx.Model(&plane{}).Where("owner_org_id = ?", org).Count(&owns).Error; err != nil {
			return err
		}
		switch {
		case joined.OwnerOrgID == org:
			status, msg = http.StatusConflict, "an organization can't join the plane it connected"
			return nil
		case owns > 0:
			status, msg = http.StatusConflict, "the organization connected a plane of its own: disconnect it before joining another"
			return nil
		}
		now, err := p.hub.planeFor(ctx, tx, org)
		if err != nil {
			return err
		}
		if now == joined.ID {
			status, msg = http.StatusConflict, "the organization is on this plane already"
			return nil
		}
		used := tx.Model(&plane{}).Where("id = ? AND join_code_hash = ?", joined.ID, hash).
			Updates(map[string]any{"join_code_hash": nil, "join_code_expires_at": nil})
		if used.Error != nil {
			return used.Error
		}
		if used.RowsAffected == 0 {
			return errPlaneChanged
		}
		return p.hub.move(ctx, tx, org, handle, joined.ID)
	})
	switch {
	case errors.Is(err, errPlaneChanged):
		writeError(w, http.StatusConflict, "the join code was used meanwhile")
		return
	case err != nil:
		p.fail(w, r, "joining the plane", err)
		return
	case status != 0:
		writeError(w, status, msg)
		return
	}
	v, err := p.document(ctx, joined, org, false)
	if err != nil {
		p.fail(w, r, "reading the plane", err)
		return
	}
	p.log.InfoContext(ctx, "observability: an organization joined an observability plane", "org", org, "plane", joined.ID)
	writeJSON(w, http.StatusOK, v)
}

// removeOrg serves DELETE /observability/plane/organizations/{orgId}: the owner moves an organization off its plane,
// back to the shared plane or none.
func (p planes) removeOrg(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	row, _, ok := p.owned(w, r)
	if !ok {
		return
	}
	other, ok := orgKey(r.PathValue("orgId"))
	if !ok {
		writeError(w, http.StatusNotFound, "no such organization is on the plane")
		return
	}
	modkit.AuditDetail(ctx, "removedOrgId", other)
	if other == row.OwnerOrgID {
		writeError(w, http.StatusConflict, "the plane's own organization can't be removed: disconnect the plane instead")
		return
	}
	gone := false
	err := p.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		on, err := p.hub.planeFor(ctx, tx, other)
		if err != nil || on != row.ID {
			return err
		}
		gone = true
		return p.hub.move(ctx, tx, other, "", "")
	})
	switch {
	case err != nil:
		p.fail(w, r, "removing the organization from the plane", err)
	case !gone:
		writeError(w, http.StatusNotFound, "no such organization is on the plane")
	default:
		p.log.InfoContext(ctx, "observability: an organization was removed from an observability plane", "plane", row.ID, "org", other)
		w.WriteHeader(http.StatusNoContent)
	}
}

// disconnect serves DELETE /observability/plane. A member organization leaves the plane. The owner disconnects it,
// once no other organization is on it: its rows and waiting messages are removed, its credential is revoked and its
// channel is closed. Either way the organization goes back to the shared plane, or none, at once.
func (p planes) disconnect(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	org, ok := orgKey(modkit.OrgID(ctx))
	if !ok {
		writeError(w, http.StatusBadRequest, "the caller names no organization")
		return
	}
	row, owner, found, err := p.callerPlane(ctx, p.db(), org)
	switch {
	case err != nil:
		p.fail(w, r, "reading the organization's plane", err)
		return
	case !found:
		writeError(w, http.StatusNotFound, "the organization has connected and joined no observability plane")
		return
	}
	modkit.AuditResource(ctx, "plane", row.ID, row.Name)
	modkit.AuditDetail(ctx, "left", !owner)
	if !owner {
		err := p.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error { return p.hub.move(ctx, tx, org, "", "") })
		if err != nil {
			p.fail(w, r, "leaving the plane", err)
			return
		}
		p.log.InfoContext(ctx, "observability: an organization left an observability plane", "org", org, "plane", row.ID)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	modkit.AuditDetail(ctx, "revokedCredentialId", row.CredentialID)
	err = p.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Writing the row first holds it, so a join that ends meanwhile is either counted here or refused.
		held := tx.Model(&plane{}).Where("id = ? AND credential_id = ?", row.ID, row.CredentialID).
			Updates(map[string]any{"join_code_hash": nil, "join_code_expires_at": nil})
		if held.Error != nil {
			return held.Error
		}
		if held.RowsAffected == 0 {
			return errPlaneChanged
		}
		var others int64
		if err := tx.Model(&planeOrg{}).Where("plane_id = ? AND org_id <> ?", row.ID, org).Count(&others).Error; err != nil {
			return err
		}
		if others > 0 {
			return errPlaneShared
		}
		// The owner goes back only from this plane: until the plane first opened, it stays where it was.
		on, err := p.hub.planeFor(ctx, tx, org)
		if err != nil {
			return err
		}
		if on == row.ID {
			if err := p.hub.move(ctx, tx, org, "", ""); err != nil {
				return err
			}
		}
		for _, table := range []any{&planeMessage{}, &planeState{}} {
			if err := tx.Where("plane_id = ?", row.ID).Delete(table).Error; err != nil {
				return err
			}
		}
		return tx.Where("id = ?", row.ID).Delete(&plane{}).Error
	})
	switch {
	case errors.Is(err, errPlaneShared):
		writeError(w, http.StatusConflict, "other organizations are on the plane: remove them before disconnecting it")
		return
	case errors.Is(err, errPlaneChanged):
		writeError(w, http.StatusConflict, "the plane changed meanwhile; try again")
		return
	case err != nil:
		p.fail(w, r, "removing the plane", err)
		return
	}
	// With its row gone the credential names no plane, so a failed revoke opens nothing; it is still logged.
	if err := p.host.RevokeCredential(ctx, row.CredentialID); err != nil && !errors.Is(err, modkit.ErrNotFound) {
		p.log.ErrorContext(ctx, "observability: revoking a disconnected plane's credential failed", "plane", row.ID,
			"credential", row.CredentialID, "error", err)
	}
	p.hub.closePlane(row.ID, "the plane was disconnected")
	p.log.InfoContext(ctx, "observability: an organization disconnected its observability plane", "org", org, "plane", row.ID,
		"revoked", row.CredentialID)
	w.WriteHeader(http.StatusNoContent)
}

// checkPlaneName is a plane's name, trimmed: 1 to 128 characters with no control character.
func checkPlaneName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || utf8.RuneCountInString(name) > maxPlaneName || strings.ContainsFunc(name, unicode.IsControl) {
		return "", fmt.Errorf("spec.name is required: up to %d characters, with no control character", maxPlaneName)
	}
	return name, nil
}

// checkPlaneAddresses checks the shape of the three addresses only, as the shared plane's settings are checked:
// acp-api never calls them. The error names the field, never the value.
func checkPlaneAddresses(a planeAddresses) (planeAddresses, error) {
	otlp, err := checkBaseURL("otlp_endpoint", a.OTLPEndpoint)
	if err = addressError("spec.otlpEndpoint", a.OTLPEndpoint, otlp, err); err != nil {
		return planeAddresses{}, err
	}
	gateway, err := checkGatewayURL(a.GatewayOTLPEndpoint)
	if err = addressError("spec.gatewayOtlpEndpoint", a.GatewayOTLPEndpoint, gateway, err); err != nil {
		return planeAddresses{}, err
	}
	controller, err := checkBaseURL("controller_url", a.ControllerURL)
	if err = addressError("spec.controllerUrl", a.ControllerURL, controller, err); err != nil {
		return planeAddresses{}, err
	}
	return planeAddresses{OTLPEndpoint: otlp, GatewayOTLPEndpoint: gateway, ControllerURL: controller}, nil
}

// addressError is why field's address raw, checked as v with err, is refused, or nil.
func addressError(field, raw, v string, err error) error {
	switch {
	case raw == "":
		return fmt.Errorf("%s is required", field)
	case len(raw) > maxAddress || len(v) > maxAddress:
		return fmt.Errorf("%s is longer than %d characters", field, maxAddress)
	case err != nil:
		return fmt.Errorf("%s %w", field, err)
	}
	return nil
}

// newJoinCode is a new join code and its hash.
func newJoinCode() (code, hash string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	code = joinCodePrefix + base64.RawURLEncoding.EncodeToString(b)
	return code, hashJoinCode(code), nil
}

// hashJoinCode is how a join code is kept.
func hashJoinCode(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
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
