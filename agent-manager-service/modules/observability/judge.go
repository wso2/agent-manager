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
	"cmp"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

const (
	// PermJudgeManage sets and reads the organization's judge connection.
	PermJudgeManage = "judge:manage"
	// JudgeManage is PermJudgeManage's full name.
	JudgeManage = "observability:judge:manage"
	// ActionJudgeSet records a change to the judge connection.
	ActionJudgeSet = "judge:set"
)

const judgeConnectionsTable = "mod_observability_judge_connections"

// judgeKeyPath is where the judge key is kept in the module's secret store.
const judgeKeyPath = "judge/api-key"

// Limits on a judge connection.
const (
	maxJudgeURL   = 2048
	maxJudgeModel = 255
	maxJudgeKey   = 4096
	// maxJudgeHeader is the longest header name the runner takes.
	maxJudgeHeader = 64
)

// defaultJudgeHeader is the header the judge key is sent in when none is set: the AI Gateway's LLM proxies read it.
const defaultJudgeHeader = "api-key"

// clientHeaders are headers the runner's HTTP client sets itself, so the key can't go in them.
var clientHeaders = []string{"host", "content-length", "content-type", "transfer-encoding", "connection"}

// judgeAuditDetails are what a judge change records: never the key, only whether it changed.
var judgeAuditDetails = map[string]string{"baseUrl": "url", "model": "name", "apiKeyHeader": "name", "apiKeyChanged": "flag"}

// judgeConnectionRow is an organization's judge connection, without its key.
type judgeConnectionRow struct {
	OrgID        string    `gorm:"column:org_id;primaryKey"`
	BaseURL      string    `gorm:"column:base_url"`
	Model        string    `gorm:"column:model"`
	APIKeyHeader string    `gorm:"column:api_key_header"`
	HasAPIKey    bool      `gorm:"column:has_api_key"`
	UpdatedBy    string    `gorm:"column:updated_by"`
	UpdatedAt    time.Time `gorm:"column:updated_at"`
}

func (judgeConnectionRow) TableName() string { return judgeConnectionsTable }

// JudgeConnectionDocument is the organization's judge connection as a document; it has only one, named
// singletonName. The key is never returned.
type JudgeConnectionDocument struct {
	APIVersion string                 `json:"apiVersion"`
	Kind       string                 `json:"kind"`
	Metadata   *DocumentMetadata      `json:"metadata,omitempty"`
	Spec       JudgeConnectionSpec    `json:"spec"`
	Status     *JudgeConnectionStatus `json:"status,omitempty"`
}

// JudgeConnectionSpec is the address and model LLM judges call, and the header their key goes in (api-key when
// left out); an absent apiKey keeps the stored key.
type JudgeConnectionSpec struct {
	BaseURL      string  `json:"baseUrl"`
	Model        string  `json:"model"`
	APIKeyHeader string  `json:"apiKeyHeader,omitempty"`
	APIKey       *string `json:"apiKey,omitempty"`
}

// JudgeConnectionStatus is what the server sets on the judge connection.
type JudgeConnectionStatus struct {
	HasAPIKey       bool      `json:"hasApiKey"`
	UpdatedBy       string    `json:"updatedBy"`
	UpdateTimestamp time.Time `json:"updateTimestamp"`
}

// getJudge serves GET /judge-connection: the caller's organization's judge connection, without its key.
func (e evaluation) getJudge(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var row judgeConnectionRow
	err := e.db().WithContext(ctx).Where("org_id = ?", modkit.OrgID(ctx)).Take(&row).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeError(w, http.StatusNotFound, "no judge connection is set")
	case err != nil:
		e.fail(w, r, "reading the judge connection", err)
	default:
		writeJSON(w, http.StatusOK, row.document())
	}
}

// putJudge serves PUT /judge-connection: sets the address and model, and the key and its header when sent.
func (e evaluation) putJudge(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var doc JudgeConnectionDocument
	if !decodeBody(w, r, &doc) {
		return
	}
	err := checkEnvelope(doc.APIVersion, doc.Kind, kindJudgeConnection)
	if err == nil {
		err = checkSingleton(doc.Metadata)
	}
	if err == nil {
		err = checkJudge(doc.Spec)
	}
	if e.refused(w, r, "setting the judge connection", err) {
		return
	}
	req := doc.Spec
	orgID := modkit.OrgID(ctx)
	if _, err := e.core().EnsureOrg(ctx, orgID); err != nil {
		e.fail(w, r, "setting the judge connection", err)
		return
	}
	row := judgeConnectionRow{
		OrgID: orgID, BaseURL: strings.TrimRight(req.BaseURL, "/"), Model: req.Model, APIKeyHeader: cmp.Or(req.APIKeyHeader, defaultJudgeHeader),
		HasAPIKey: req.APIKey != nil, UpdatedBy: createdBy(ctx), UpdatedAt: dbx.Now(),
	}
	fields := map[string]any{
		"base_url": row.BaseURL, "model": row.Model, "updated_by": row.UpdatedBy, "updated_at": row.UpdatedAt,
	}
	// A header left out keeps the saved one; a new connection starts on api-key.
	if req.APIKeyHeader != "" {
		fields["api_key_header"] = req.APIKeyHeader
	}
	if req.APIKey != nil {
		// Staged outside the transaction, as an external vault needs.
		staged, err := e.secrets().Prepare(ctx, orgID, judgeKeyPath, *req.APIKey)
		if e.refused(w, r, "setting the judge connection", err) {
			return
		}
		ctx = staged
	}
	err = e.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if req.APIKey != nil {
			fields["has_api_key"] = true
			if err := e.secrets().In(tx).Put(ctx, orgID, judgeKeyPath, *req.APIKey); err != nil {
				return err
			}
		}
		if _, err := dbx.Upsert(tx, &row, func(db *gorm.DB) error {
			// Checked here, under the row's lock, so a connection another request just made is checked too.
			if req.APIKey == nil {
				if err := keyStaysWithItsHost(db, orgID, row.BaseURL); err != nil {
					return err
				}
			}
			return db.Model(&judgeConnectionRow{}).Where("org_id = ?", orgID).Updates(fields).Error
		}); err != nil {
			return err
		}
		if err := tx.Where("org_id = ?", orgID).Take(&row).Error; err != nil {
			return err
		}
		return e.copy.changed(ctx, tx, orgID, obsproto.SettingJudge, "")
	})
	if e.refused(w, r, "setting the judge connection", err) {
		return
	}
	e.copy.hub.nudge()
	modkit.AuditResource(ctx, "judge_connection", orgID, "judge connection")
	modkit.AuditDetail(ctx, "baseUrl", row.BaseURL)
	modkit.AuditDetail(ctx, "model", row.Model)
	modkit.AuditDetail(ctx, "apiKeyHeader", row.APIKeyHeader)
	modkit.AuditDetail(ctx, "apiKeyChanged", req.APIKey != nil)
	writeJSON(w, http.StatusOK, row.document())
}

// keyStaysWithItsHost refuses to keep the stored key for an address on another scheme, host or port.
func keyStaysWithItsHost(tx *gorm.DB, orgID, baseURL string) error {
	// Locked, so the address the key was set for can't change before this write.
	err := dbx.LockRow(tx, judgeConnectionsTable, "updated_at", "org_id = ?", orgID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var old judgeConnectionRow
	if err := tx.Where("org_id = ?", orgID).Take(&old).Error; err != nil {
		return err
	}
	if old.HasAPIKey && origin(old.BaseURL) != origin(baseURL) {
		return badRequest("spec.apiKey is required when the address's scheme, host or port changes")
	}
	return nil
}

// origin is a URL's scheme, host and port, with the scheme's default port; "" when it doesn't parse.
func origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	scheme, port := strings.ToLower(u.Scheme), u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[scheme]
	}
	return scheme + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

// document is the row as a document, without the key.
func (row judgeConnectionRow) document() JudgeConnectionDocument {
	return JudgeConnectionDocument{
		APIVersion: apiVersion, Kind: kindJudgeConnection, Metadata: &DocumentMetadata{Name: singletonName},
		Spec:   JudgeConnectionSpec{BaseURL: row.BaseURL, Model: row.Model, APIKeyHeader: cmp.Or(row.APIKeyHeader, defaultJudgeHeader)},
		Status: &JudgeConnectionStatus{HasAPIKey: row.HasAPIKey, UpdatedBy: row.UpdatedBy, UpdateTimestamp: row.UpdatedAt},
	}
}

// checkJudge checks a judge connection; no message ever repeats the key.
func checkJudge(req JudgeConnectionSpec) error {
	u, err := url.Parse(req.BaseURL)
	switch {
	case len(req.BaseURL) > maxJudgeURL || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		return badRequest("spec.baseUrl must be an http(s) URL of at most 2048 characters, with no login, query or fragment")
	case !lengthOK(req.Model, 1, maxJudgeModel) || strings.TrimSpace(req.Model) != req.Model || hasControl(req.Model):
		return badRequest("spec.model must have 1 to 255 characters, with no control characters or spaces around it")
	case req.APIKeyHeader != "" && !headerName(req.APIKeyHeader):
		return badRequest("spec.apiKeyHeader must be a header name of 1 to 64 letters, digits and hyphens, and not one the HTTP client sets: Host, Content-Length, Content-Type, Transfer-Encoding or Connection")
	case req.APIKey != nil && (len(*req.APIKey) == 0 || len(*req.APIKey) > maxJudgeKey || strings.IndexFunc(*req.APIKey, unicode.IsSpace) >= 0 || hasControl(*req.APIKey)):
		return badRequest("spec.apiKey must have 1 to 4096 characters, with no spaces or control characters")
	}
	return nil
}

// headerName reports whether s can carry the judge key: a header name the runner takes, not one its client sets.
func headerName(s string) bool {
	if len(s) > maxJudgeHeader || slices.Contains(clientHeaders, strings.ToLower(s)) {
		return false
	}
	for _, c := range s {
		allowed := c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if !allowed {
			return false
		}
	}
	return s != ""
}

// hasControl reports whether s holds a control character.
func hasControl(s string) bool {
	return strings.IndexFunc(s, unicode.IsControl) >= 0
}
