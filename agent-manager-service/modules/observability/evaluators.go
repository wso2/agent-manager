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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/catalog"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

const evaluatorsTable = "mod_observability_evaluators"

// The kinds of custom evaluator: Python code, or a prompt an LLM judge answers.
const (
	kindCode     = "code"
	kindLLMJudge = "llm_judge"
)

// Limits on a custom evaluator.
const (
	maxEvaluatorSource = 64 << 10
	maxConfigParams    = 50
	maxTags            = 20
)

// identifierPattern is a custom evaluator's identifier: a lowercase slug, safe in a URL path.
var identifierPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// paramKeyPattern is a setting's key, a Python identifier, as the library passes it.
var paramKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// paramTypes are the setting types an evaluator's schema may use.
var paramTypes = map[string]bool{"string": true, "integer": true, "float": true, "boolean": true, "array": true, "enum": true}

// evaluatorRow is a custom evaluator of one organization.
type evaluatorRow struct {
	ID           string                `gorm:"column:id;primaryKey"`
	OrgID        string                `gorm:"column:org_id"`
	Identifier   string                `gorm:"column:identifier"`
	DisplayName  string                `gorm:"column:display_name"`
	Description  string                `gorm:"column:description"`
	Version      string                `gorm:"column:version"`
	Kind         string                `gorm:"column:kind"`
	Level        string                `gorm:"column:level"`
	Source       string                `gorm:"column:source"`
	ConfigSchema []catalog.ConfigParam `gorm:"column:config_schema;serializer:json"`
	Tags         []string              `gorm:"column:tags;serializer:json"`
	CreatedBy    string                `gorm:"column:created_by"`
	CreatedAt    time.Time             `gorm:"column:created_at"`
	UpdatedAt    time.Time             `gorm:"column:updated_at"`
}

func (evaluatorRow) TableName() string { return evaluatorsTable }

// EvaluatorDocument is a built-in or custom evaluator as a document: metadata.name is its identifier, metadata.uid
// its ID.
type EvaluatorDocument struct {
	APIVersion string           `json:"apiVersion"`
	Kind       string           `json:"kind"`
	Metadata   DocumentMetadata `json:"metadata"`
	Spec       EvaluatorSpec    `json:"spec"`
	Status     *EvaluatorStatus `json:"status,omitempty"`
}

// EvaluatorSpec is what the user sets on an evaluator. An optional field left out of a change is kept.
type EvaluatorSpec struct {
	DisplayName  string                 `json:"displayName"`
	Description  *string                `json:"description,omitempty"`
	Type         string                 `json:"type"`
	Level        string                 `json:"level"`
	Source       string                 `json:"source"`
	Tags         *[]string              `json:"tags,omitempty"`
	ConfigSchema *[]catalog.ConfigParam `json:"configSchema,omitempty"`
}

// EvaluatorStatus is what the server sets on an evaluator.
type EvaluatorStatus struct {
	Builtin  bool   `json:"builtin"`
	Provider string `json:"provider"`
	Version  string `json:"version"`
}

// evaluatorDocument is the document of an evaluator whose spec is spec.
func evaluatorDocument(id, identifier string, created *time.Time, spec EvaluatorSpec, status EvaluatorStatus) EvaluatorDocument {
	return EvaluatorDocument{
		APIVersion: apiVersion, Kind: kindEvaluator,
		Metadata: DocumentMetadata{Name: identifier, UID: id, CreationTimestamp: created},
		Spec:     spec, Status: &status,
	}
}

// builtinDocument is a built-in evaluator's document.
func builtinDocument(e *catalog.Entry) EvaluatorDocument {
	description, tags, schema := e.Description, nonNil(e.Tags), nonNil(e.ConfigSchema)
	return evaluatorDocument(e.ID().String(), e.Identifier, nil, EvaluatorSpec{
		DisplayName: e.DisplayName, Description: &description, Type: e.Type, Level: e.Level, Source: e.Source,
		Tags: &tags, ConfigSchema: &schema,
	}, EvaluatorStatus{Builtin: true, Provider: e.Provider, Version: e.Version})
}

// document is a custom evaluator's document; a judge's schema starts with the base judge settings it doesn't set itself.
func (row evaluatorRow) document() EvaluatorDocument {
	description, tags, schema, created := row.Description, nonNil(row.Tags), effectiveSchema(row.Kind, row.ConfigSchema), row.CreatedAt
	return evaluatorDocument(row.ID, row.Identifier, &created, EvaluatorSpec{
		DisplayName: row.DisplayName, Description: &description, Type: row.Kind, Level: row.Level, Source: row.Source,
		Tags: &tags, ConfigSchema: &schema,
	}, EvaluatorStatus{Provider: customProvider(row.Kind), Version: row.Version})
}

// customProvider is the provider a custom evaluator of kind is listed under.
func customProvider(kind string) string {
	return "custom_" + kind
}

// effectiveSchema is the settings an evaluator of kind takes: a judge's own schema after the base judge settings it doesn't override.
func effectiveSchema(kind string, own []catalog.ConfigParam) []catalog.ConfigParam {
	if kind != kindLLMJudge {
		return nonNil(own)
	}
	mine := map[string]bool{}
	for _, p := range own {
		mine[p.Key] = true
	}
	out := []catalog.ConfigParam{}
	for _, p := range catalog.LLMJudgeBaseConfigSchema {
		if !mine[p.Key] {
			out = append(out, p)
		}
	}
	return append(out, own...)
}

// ownSchema is the settings a judge's document asks for, without the base judge settings it repeats unchanged, as a
// document read back holds them.
func ownSchema(kind string, schema []catalog.ConfigParam) []catalog.ConfigParam {
	if kind != kindLLMJudge {
		return nonNil(schema)
	}
	base := map[string]catalog.ConfigParam{}
	for _, p := range catalog.LLMJudgeBaseConfigSchema {
		base[p.Key] = p
	}
	out := []catalog.ConfigParam{}
	for _, p := range schema {
		if b, ok := base[p.Key]; ok && sameJSON(b, p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// nonNil is s, or an empty slice for nil, so JSON says [] rather than null.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// EvaluatorListResponse is a page of evaluators: the organization's custom ones, then the built-in ones.
type EvaluatorListResponse struct {
	Count      int                 `json:"count"`
	List       []EvaluatorDocument `json:"list"`
	Pagination Pagination          `json:"pagination"`
}

// listEvaluators serves GET /evaluators: custom and built-in evaluators, filtered by tags, provider, search and source.
func (e evaluation) listEvaluators(w http.ResponseWriter, r *http.Request) {
	ctx, q := r.Context(), r.URL.Query()
	limit, offset, ok := page(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "limit must be a positive number and offset zero or more")
		return
	}
	source, provider, search, tags := q.Get("source"), q.Get("provider"), q.Get("search"), splitList(q.Get("tags"))
	if source != "" && source != "all" && source != "builtin" && source != "custom" {
		writeError(w, http.StatusBadRequest, "source must be all, builtin or custom")
		return
	}
	all := []EvaluatorDocument{}
	if source != "builtin" {
		var rows []evaluatorRow
		if err := e.db().WithContext(ctx).Where("org_id = ?", modkit.OrgID(ctx)).
			Order("created_at DESC, identifier").Find(&rows).Error; err != nil {
			e.fail(w, r, "listing evaluators", err)
			return
		}
		for _, row := range rows {
			if (provider == "" || provider == customProvider(row.Kind)) && catalog.MatchesTags(row.Tags, tags) &&
				catalog.MatchesSearch(row.DisplayName, row.Description, search) {
				all = append(all, row.document())
			}
		}
	}
	if source != "custom" {
		for _, b := range catalog.List(tags, provider, search) {
			all = append(all, builtinDocument(b))
		}
	}
	resp := EvaluatorListResponse{List: []EvaluatorDocument{}, Pagination: Pagination{Limit: limit, Offset: offset, Total: len(all)}}
	if offset < len(all) {
		resp.List = all[offset:min(offset+limit, len(all))]
	}
	resp.Count = len(resp.List)
	writeJSON(w, http.StatusOK, resp)
}

// getEvaluator serves GET /evaluators/{identifier}: a built-in evaluator, or one of the organization's.
func (e evaluation) getEvaluator(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("identifier")
	if b := catalog.Get(id); b != nil {
		writeJSON(w, http.StatusOK, builtinDocument(b))
		return
	}
	row, ok := e.customEvaluator(w, r, id)
	if ok {
		writeJSON(w, http.StatusOK, row.document())
	}
}

// customEvaluator loads the organization's custom evaluator; false means it answered.
func (e evaluation) customEvaluator(w http.ResponseWriter, r *http.Request, identifier string) (evaluatorRow, bool) {
	ctx := r.Context()
	var row evaluatorRow
	err := e.db().WithContext(ctx).Where("org_id = ? AND identifier = ?", modkit.OrgID(ctx), identifier).Take(&row).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeError(w, http.StatusNotFound, "evaluator not found")
		return row, false
	case err != nil:
		e.fail(w, r, "reading the evaluator", err)
		return row, false
	}
	return row, true
}

// evaluatorChange is a change to a custom evaluator: the fields it names.
type evaluatorChange struct {
	DisplayName  *string
	Description  *string
	Source       *string
	ConfigSchema *[]catalog.ConfigParam
	Tags         *[]string
}

// decodeEvaluator reads an evaluator document; false means it answered.
func decodeEvaluator(w http.ResponseWriter, r *http.Request) (EvaluatorDocument, bool) {
	var doc EvaluatorDocument
	if !decodeBody(w, r, &doc) {
		return doc, false
	}
	err := checkEnvelope(doc.APIVersion, doc.Kind, kindEvaluator)
	if err == nil && len(doc.Metadata.Annotations) > 0 {
		err = badRequest("an evaluator belongs to the organization, so metadata.annotations must be empty")
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return doc, false
	}
	return doc, true
}

// createEvaluator serves POST /evaluators. A code evaluator also needs evaluator:write_code.
func (e evaluation) createEvaluator(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	doc, ok := decodeEvaluator(w, r)
	if !ok {
		return
	}
	spec := doc.Spec
	if spec.Type != kindCode && spec.Type != kindLLMJudge {
		writeError(w, http.StatusBadRequest, "spec.type must be code or llm_judge")
		return
	}
	if !e.mayWrite(w, r, spec.Type) {
		return
	}
	row := evaluatorRow{
		ID: uuid.NewString(), OrgID: modkit.OrgID(ctx), Identifier: doc.Metadata.Name,
		DisplayName: strings.TrimSpace(spec.DisplayName), Description: deref(spec.Description), Version: "1.0",
		Kind: spec.Type, Level: spec.Level, Source: strings.TrimSpace(spec.Source),
		ConfigSchema: ownSchema(spec.Type, deref(spec.ConfigSchema)), Tags: nonNil(deref(spec.Tags)), CreatedBy: createdBy(ctx),
	}
	if err := checkEvaluator(row); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if catalog.Get(row.Identifier) != nil {
		writeError(w, http.StatusConflict, fmt.Sprintf("%q is a built-in evaluator's identifier", row.Identifier))
		return
	}
	if _, err := e.core().EnsureOrg(ctx, row.OrgID); err != nil {
		e.fail(w, r, "creating the evaluator", err)
		return
	}
	row.CreatedAt = dbx.Now()
	row.UpdatedAt = row.CreatedAt
	err := e.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		return e.copy.changed(ctx, tx, row.OrgID, obsproto.SettingEvaluator, row.ID)
	})
	if err != nil {
		if dberr.IsDuplicateKey(err) {
			writeError(w, http.StatusConflict, fmt.Sprintf("an evaluator %q already exists", row.Identifier))
			return
		}
		e.fail(w, r, "creating the evaluator", err)
		return
	}
	e.copy.hub.nudge()
	auditEvaluator(r, row)
	writeJSON(w, http.StatusCreated, row.document())
}

// updateEvaluator serves PUT /evaluators/{identifier}: the document must name the evaluator, its type and its level,
// and an optional field it leaves out is kept. Built-ins, and the settings of an evaluator in use, can't be changed.
func (e evaluation) updateEvaluator(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("identifier")
	if catalog.Get(id) != nil {
		writeError(w, http.StatusConflict, "built-in evaluators can't be changed")
		return
	}
	row, ok := e.customEvaluator(w, r, id)
	if !ok || !e.mayWrite(w, r, row.Kind) {
		return
	}
	doc, ok := decodeEvaluator(w, r)
	if !ok {
		return
	}
	switch {
	case doc.Metadata.Name != row.Identifier:
		writeError(w, http.StatusBadRequest, "metadata.name must be the evaluator's identifier in the path")
		return
	case doc.Spec.Type != row.Kind:
		writeError(w, http.StatusBadRequest, "spec.type can't change: it is "+row.Kind)
		return
	case doc.Spec.Level != row.Level:
		writeError(w, http.StatusBadRequest, "spec.level can't change: it is "+row.Level)
		return
	}
	req := evaluatorChange{
		DisplayName: &doc.Spec.DisplayName, Description: doc.Spec.Description, Source: &doc.Spec.Source,
		ConfigSchema: doc.Spec.ConfigSchema, Tags: doc.Spec.Tags,
	}
	if req.ConfigSchema != nil {
		own := ownSchema(row.Kind, *req.ConfigSchema)
		req.ConfigSchema = &own
	}
	errInUse := errors.New("the evaluator is in use")
	err := e.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Locked and read again, so a change made since the read above is neither undone nor compared against.
		if err := dbx.LockRow(tx, evaluatorsTable, "updated_at", "org_id = ? AND id = ?", row.OrgID, row.ID); err != nil {
			return err
		}
		if err := tx.Where("org_id = ? AND id = ?", row.OrgID, row.ID).Take(&row).Error; err != nil {
			return err
		}
		fields, schemaChanged := applyEvaluatorUpdate(&row, req)
		if err := checkEvaluator(row); err != nil {
			return err
		}
		row.UpdatedAt = dbx.Now()
		fields["updated_at"] = row.UpdatedAt
		q := tx.Model(&evaluatorRow{}).Where("org_id = ? AND id = ?", row.OrgID, row.ID)
		if schemaChanged {
			// Monitors' saved settings were checked against the old settings.
			q = q.Where(notInUse, row.OrgID, row.Identifier)
		}
		res := q.Updates(fields)
		if res.Error == nil && res.RowsAffected == 0 {
			return errInUse
		}
		if res.Error != nil {
			return res.Error
		}
		return e.copy.changed(ctx, tx, row.OrgID, obsproto.SettingEvaluator, row.ID)
	})
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeError(w, http.StatusNotFound, "evaluator not found")
		return
	case errors.Is(err, errInUse):
		e.refuseInUse(w, r, row, "the evaluator's settings can't change")
		return
	case e.refused(w, r, "changing the evaluator", err):
		return
	}
	e.copy.hub.nudge()
	auditEvaluator(r, row)
	writeJSON(w, http.StatusOK, row.document())
}

// applyEvaluatorUpdate sets on row the fields req names and returns their columns, and whether the settings changed.
func applyEvaluatorUpdate(row *evaluatorRow, req evaluatorChange) (fields map[string]any, schemaChanged bool) {
	fields = map[string]any{}
	if req.DisplayName != nil {
		row.DisplayName = strings.TrimSpace(*req.DisplayName)
		fields["display_name"] = row.DisplayName
	}
	if req.Description != nil {
		row.Description = *req.Description
		fields["description"] = row.Description
	}
	if req.Source != nil {
		row.Source = strings.TrimSpace(*req.Source)
		fields["source"] = row.Source
	}
	if req.ConfigSchema != nil {
		schemaChanged = !sameJSON(nonNil(row.ConfigSchema), nonNil(*req.ConfigSchema))
		row.ConfigSchema = nonNil(*req.ConfigSchema)
		fields["config_schema"] = dbx.JSON(row.ConfigSchema)
	}
	if req.Tags != nil {
		row.Tags = nonNil(*req.Tags)
		fields["tags"] = dbx.JSON(row.Tags)
	}
	return fields, schemaChanged
}

// deleteEvaluator serves DELETE /evaluators/{identifier}; built-ins, and evaluators a monitor names, can't be deleted.
func (e evaluation) deleteEvaluator(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("identifier")
	if catalog.Get(id) != nil {
		writeError(w, http.StatusConflict, "built-in evaluators can't be deleted")
		return
	}
	row, ok := e.customEvaluator(w, r, id)
	if !ok {
		return
	}
	modkit.AuditResource(ctx, "evaluator", row.ID, row.Identifier)
	if !e.mayWrite(w, r, row.Kind) {
		return
	}
	deleted := false
	err := e.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Locked first, so a monitor being saved with this evaluator is seen by the delete or finds it gone.
		err := dbx.LockRow(tx, evaluatorsTable, "updated_at", "org_id = ? AND id = ?", row.OrgID, row.ID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		res := tx.Where("org_id = ? AND id = ?", row.OrgID, row.ID).Where(notInUse, row.OrgID, row.Identifier).Delete(&evaluatorRow{})
		deleted = res.RowsAffected > 0
		if res.Error != nil || !deleted {
			return res.Error
		}
		return e.copy.changed(ctx, tx, row.OrgID, obsproto.SettingEvaluator, row.ID)
	})
	if err != nil {
		e.fail(w, r, "deleting the evaluator", err)
		return
	}
	if !deleted {
		e.refuseInUse(w, r, row, "the evaluator can't be deleted")
		return
	}
	e.copy.hub.nudge()
	auditEvaluator(r, row)
	w.WriteHeader(http.StatusNoContent)
}

// notInUse is true when no monitor of the organization names the evaluator; it takes the org ID and identifier.
const notInUse = "NOT EXISTS (SELECT 1 FROM " + monitorEvaluatorsTable + " me WHERE me.org_id = ? AND me.identifier = ?)"

// refuseInUse answers a write notInUse stopped: 409 naming the monitors, or 404 when the evaluator is gone.
func (e evaluation) refuseInUse(w http.ResponseWriter, r *http.Request, row evaluatorRow, conflict string) {
	var users []string
	err := e.db().WithContext(r.Context()).Table(monitorsTable+" m").
		Joins("JOIN "+monitorEvaluatorsTable+" me ON me.org_id = m.org_id AND me.monitor_id = m.id").
		Where("me.org_id = ? AND me.identifier = ?", row.OrgID, row.Identifier).
		Distinct().Order("m.name").Pluck("m.name", &users).Error
	switch {
	case err != nil:
		e.fail(w, r, "reading the evaluator's monitors", err)
	case len(users) == 0:
		writeError(w, http.StatusNotFound, "evaluator not found")
	default:
		writeError(w, http.StatusConflict, conflict+" while monitors use it: "+strings.Join(users, ", "))
	}
}

// mayWrite refuses, with 403, a caller writing or deleting a code evaluator without evaluator:write_code.
func (e evaluation) mayWrite(w http.ResponseWriter, r *http.Request, kind string) bool {
	ctx := r.Context()
	if kind != kindCode || e.can(ctx, PermEvaluatorWriteCode) {
		return true
	}
	scope := "amp:" + EvaluatorWriteCode
	modkit.AuditDetail(ctx, "reason", "missing-write-code-scope")
	modkit.AuditDetail(ctx, "missingScope", scope)
	writeError(w, http.StatusForbidden, scope+" is required to create, change or delete a custom code evaluator")
	return false
}

// auditEvaluator names the evaluator in the request's audit record, with a hash of its source.
func auditEvaluator(r *http.Request, row evaluatorRow) {
	ctx := r.Context()
	sum := sha256.Sum256([]byte(row.Source))
	modkit.AuditResource(ctx, "evaluator", row.ID, row.Identifier)
	modkit.AuditDetail(ctx, "evaluatorType", row.Kind)
	modkit.AuditDetail(ctx, "level", row.Level)
	modkit.AuditDetail(ctx, "sourceSha256", hex.EncodeToString(sum[:]))
	modkit.AuditDetail(ctx, "sourceBytes", len(row.Source))
}

// checkEvaluator checks a custom evaluator before it is saved.
func checkEvaluator(row evaluatorRow) error {
	switch {
	case len(row.Identifier) > 128 || !identifierPattern.MatchString(row.Identifier):
		return badRequest("metadata.name must be a lowercase slug of letters, digits and hyphens, at most 128 characters")
	case !lengthOK(row.DisplayName, 1, 128):
		return badRequest("spec.displayName must have 1 to 128 characters")
	case !lengthOK(row.Description, 0, 512):
		return badRequest("description must have at most 512 characters")
	case row.Level != "trace" && row.Level != "agent" && row.Level != "llm":
		return badRequest("spec.level must be trace, agent or llm")
	case row.Source == "":
		return badRequest("spec.source is required")
	case len(row.Source) > maxEvaluatorSource:
		return badRequest(fmt.Sprintf("spec.source must be at most %d bytes", maxEvaluatorSource))
	case len(row.Tags) > maxTags:
		return badRequest(fmt.Sprintf("at most %d tags", maxTags))
	}
	for _, tag := range row.Tags {
		if !lengthOK(tag, 1, 64) {
			return badRequest("each tag must have 1 to 64 characters")
		}
	}
	return checkConfigSchema(row.ConfigSchema)
}

// checkConfigSchema checks the settings a custom evaluator declares.
func checkConfigSchema(schema []catalog.ConfigParam) error {
	if len(schema) > maxConfigParams {
		return badRequest(fmt.Sprintf("configSchema may declare at most %d settings", maxConfigParams))
	}
	seen := map[string]bool{}
	for _, p := range schema {
		switch {
		case !paramKeyPattern.MatchString(p.Key):
			return badRequest(fmt.Sprintf("setting key %q must be a Python identifier of at most 64 characters", p.Key))
		case seen[p.Key]:
			return badRequest(fmt.Sprintf("setting %q is declared twice", p.Key))
		case !paramTypes[p.Type]:
			return badRequest(fmt.Sprintf("setting %q: type must be string, integer, float, boolean, array or enum", p.Key))
		case p.Type == "enum" && len(p.EnumValues) == 0:
			return badRequest(fmt.Sprintf("setting %q: an enum needs enumValues", p.Key))
		case !lengthOK(p.Description, 0, 512):
			return badRequest(fmt.Sprintf("setting %q: description must have at most 512 characters", p.Key))
		}
		seen[p.Key] = true
		if err := checkBounds(p); err != nil {
			return err
		}
		if p.Default != nil {
			if err := checkSetting(p, p.Default); err != nil {
				return badRequest(fmt.Sprintf("setting %q: the default %s", p.Key, err))
			}
		}
	}
	return nil
}

// checkBounds checks a numeric setting's min and max.
func checkBounds(p catalog.ConfigParam) error {
	if p.Type != "integer" && p.Type != "float" {
		return nil
	}
	for _, b := range []*float64{p.Min, p.Max} {
		if b == nil {
			continue
		}
		if p.Type == "integer" && math.Trunc(*b) != *b {
			return badRequest(fmt.Sprintf("setting %q: an integer's minimum and maximum must be whole numbers", p.Key))
		}
	}
	if p.Min != nil && p.Max != nil && *p.Min > *p.Max {
		return badRequest(fmt.Sprintf("setting %q has a minimum greater than its maximum", p.Key))
	}
	return nil
}
