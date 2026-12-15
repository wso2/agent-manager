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

package services

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// CSV import of budgets: one budget per row, the same fields and checks as POST /budgets, saved
// all or none.

const (
	// MaxBudgetImportBytes is the largest CSV file an import takes.
	MaxBudgetImportBytes = 1 << 20
	// maxBudgetImportRows is the most budgets one import creates: they are saved in one transaction.
	maxBudgetImportRows = 500
)

// What an import does with a row naming an existing budget (onExisting).
const (
	OnExistingFail   = "fail"
	OnExistingSkip   = "skip"
	OnExistingUpdate = "update"
)

// Row actions.
const (
	importCreate = "create"
	importUpdate = "update"
	importSkip   = "skip"
)

// BudgetImportOptions are the query parameters of an import.
type BudgetImportOptions struct {
	// DryRun checks every row and saves nothing.
	DryRun bool
	// OnExisting is fail (default), skip or update.
	OnExisting string
}

// CSV columns. Lists use ';'; attributes is a JSON array of CEL expressions and exemptions a JSON
// array of the payload's objects.
const (
	csvName              = "name"
	csvDisplayName       = "displayName"
	csvDescription       = "description"
	csvAmount            = "amount"
	csvPeriod            = "period"
	csvAction            = "action"
	csvBlockAt           = "blockAt"
	csvSplitBy           = "splitBy"
	csvSplitByExpression = "splitByExpression"
	csvProvider          = "llmProvider"
	csvProject           = "project"
	csvAgent             = "agent"
	csvAPIKey            = "apiKey"
	csvEnvironment       = "environment"
	csvAttributes        = "attributes"
	csvExemptions        = "exemptions"
	csvThresholds        = "thresholds"
	csvChannels          = "channels"
	csvLabels            = "labels"
)

// csvAnyValue in the project, agent or apiKey column is the id-less filter (any value). An llmProvider
// or environment filter always names its value.
const csvAnyValue = "*"

var (
	budgetImportColumns = []string{
		csvName, csvDisplayName, csvDescription,
		csvAmount, csvPeriod, csvAction, csvBlockAt, csvSplitBy, csvSplitByExpression,
		csvProvider, csvProject, csvAgent, csvAPIKey, csvEnvironment,
		csvAttributes, csvExemptions, csvThresholds, csvChannels, csvLabels,
	}
	budgetImportRequired = []string{csvName, csvAmount, csvPeriod, csvAction}

	// budgetFilterColumns are the columns of the filters named by id, in the order they become
	// filters; attribute filters follow them.
	budgetFilterColumns = []struct{ typ, column string }{
		{models.BudgetTypeLLMProvider, csvProvider},
		{models.BudgetTypeProject, csvProject},
		{models.BudgetTypeAgent, csvAgent},
		{models.BudgetTypeAPIKey, csvAPIKey},
		{models.BudgetTypeEnvironment, csvEnvironment},
	}

	budgetFieldIndex = regexp.MustCompile(`^filters\[(\d+)\]`)
	utf8BOM          = []byte{0xEF, 0xBB, 0xBF}
)

// anyValueAllowed reports whether a filter of that type can be id-less (any value): not an LLM provider
// or an environment, which always name one.
func anyValueAllowed(typ string) bool {
	return typ != models.BudgetTypeLLMProvider && typ != models.BudgetTypeEnvironment
}

// invalidCSV refuses a file that cannot be read as a whole; field is the header column it is about,
// when it is about one.
func invalidCSV(field string) *BudgetError {
	return newBudgetError(utils.ErrCodeInvalidCSV, field, msgCSV)
}

// importRow is one CSV row on its way to becoming a budget.
type importRow struct {
	row    int32
	name   string
	req    budgetRequest
	budget *models.Budget // the budget the row creates, or the stored budget it updates
	action string
	errs   []spec.BudgetImportRowError
}

// columnMessage is the generic message for a problem with a CSV column: the column of the error
// says where, and the message says what kind of thing it is, as the REST API's messages do.
func columnMessage(column string) string {
	switch column {
	case csvName, csvDisplayName:
		return msgName
	case csvDescription:
		return msgDescription
	case csvAmount:
		return msgAmount
	case csvPeriod:
		return msgPeriod
	case csvAction:
		return msgAction
	case csvBlockAt:
		return msgBlockPoint
	case csvSplitBy, csvSplitByExpression:
		return msgSplit
	case csvProvider, csvProject, csvAgent, csvAPIKey, csvEnvironment:
		return msgFilter
	case csvAttributes:
		return msgExpression
	case csvExemptions:
		return msgExemption
	case csvThresholds:
		return msgThresholds
	case csvChannels:
		return msgChannels
	case csvLabels:
		return msgLabel
	}
	return msgBudget
}

func (r *importRow) fail(column, code, message string) {
	e := spec.BudgetImportRowError{Code: code, Message: message}
	if column != "" {
		e.Column = &column
	}
	r.errs = append(r.errs, e)
}

func (s *budgetService) Import(
	ctx context.Context, ouID, orgHandle, createdBy string, file io.Reader, opts BudgetImportOptions,
) (*spec.BudgetImportResult, error) {
	onExisting := opts.OnExisting
	if onExisting == "" {
		onExisting = OnExistingFail
	}
	if onExisting != OnExistingFail && onExisting != OnExistingSkip && onExisting != OnExistingUpdate {
		return nil, invalidBudget("onExisting", msgQuery)
	}
	header, records, readErr := readBudgetCSV(file)
	if readErr != nil {
		return nil, readErr
	}

	rows := make([]*importRow, 0, len(records))
	refs := s.newReferences()
	firstRow := map[string]int32{}
	for i, record := range records {
		cells := make(map[string]string, len(header))
		for c, column := range header {
			cells[column] = strings.TrimSpace(record[c])
		}
		row := &importRow{row: int32(i + 2), name: cells[csvName]} //nolint:gosec // at most maxBudgetImportRows
		rows = append(rows, row)
		row.req = budgetRequestFromCSV(cells, row)
		checkCSVColumns(cells, row)
		if row.name != "" {
			if _, seen := firstRow[row.name]; seen {
				row.fail(csvName, utils.ErrCodeBudgetNameRepeated, msgNameRepeated)
			} else {
				firstRow[row.name] = row.row
			}
		}
		if len(row.errs) > 0 {
			continue
		}
		if err := s.requireImportChannelAccess(ctx, ouID, row); err != nil {
			return nil, err
		}
		budget, errs, err := s.prepareBudget(ctx, refs, ouID, orgHandle, createdBy, row.req)
		if err != nil {
			return nil, err
		}
		if len(errs) > 0 {
			for _, e := range errs {
				row.fail(budgetCSVColumn(e.Field, row.req), e.Code, e.Message)
			}
			continue
		}
		row.budget, row.action = budget, importCreate
	}
	if err := s.resolveExisting(ctx, ouID, rows, onExisting); err != nil {
		return nil, err
	}

	result := importResult(rows, opts.DryRun)
	if opts.DryRun || result.Summary.Error > 0 {
		s.auditImport(ctx, ouID, opts, onExisting, result)
		return result, nil
	}
	var creates, updates []*models.Budget
	for _, row := range rows {
		switch row.action {
		case importCreate:
			creates = append(creates, row.budget)
		case importUpdate:
			updates = append(updates, row.budget)
		}
	}
	if err := s.budgetRepo.CreateManyForControlPlane(ctx, creates, updates); err != nil {
		// Another request took a name after the check: nothing was saved.
		var taken *repositories.BudgetNameTakenError
		if !errors.As(err, &taken) {
			return nil, fmt.Errorf("failed to import budgets: %w", err)
		}
		for _, row := range rows {
			if row.name == taken.Name {
				row.fail(csvName, utils.ErrCodeBudgetAlreadyExists, msgExists)
			}
		}
		failed := importResult(rows, opts.DryRun)
		s.auditImport(ctx, ouID, opts, onExisting, failed)
		return failed, nil
	}
	result.Applied = true
	s.auditImport(ctx, ouID, opts, onExisting, result)
	for _, b := range creates {
		s.notifier.BudgetSaved(ctx, b, true)
	}
	for _, b := range updates {
		s.notifier.BudgetSaved(ctx, b, false)
	}
	return result, nil
}

// requireImportChannelAccess is requireChannelAccess for a row: a budget the file would
// create has no channels yet, one it would update has the ones it holds now. The budget is
// read only for a caller without events:read and a row that names channels.
func (s *budgetService) requireImportChannelAccess(ctx context.Context, ouID string, row *importRow) error {
	next := row.req.Warnings
	if next == nil || len(next.Channels) == 0 {
		return nil
	}
	if _, short := jwtassertion.FirstMissingScope(ctx, rbac.EventsRead); !short {
		return nil
	}
	var current *models.BudgetWarnings
	existing, err := s.budgetRepo.Get(ctx, ouID, row.name)
	switch {
	case err == nil:
		current = existing.Configuration.Warnings
	case !errors.Is(err, utils.ErrBudgetNotFound):
		return err
	}
	return requireChannelAccess(ctx, ouID, current, next)
}

// auditImport records an import with what it did: counts, and once applied the names of the budgets
// it created and updated (a record lists at most 64 of each; the counts are of all).
func (s *budgetService) auditImport(ctx context.Context, ouID string, opts BudgetImportOptions, onExisting string, r *spec.BudgetImportResult) {
	fields := []audit.Option{
		audit.Org(ouID),
		audit.Detail("onExisting", onExisting),
		audit.Detail("dryRun", opts.DryRun),
		audit.Detail("createdCount", r.Summary.Created),
		audit.Detail("updatedCount", r.Summary.Updated),
		audit.Detail("skippedCount", r.Summary.Skipped),
	}
	if r.Applied {
		var created, updated []string
		for _, row := range r.Results { // every row of an applied import has a name and an action
			switch *row.Action {
			case importCreate:
				created = append(created, *row.Name)
			case importUpdate:
				updated = append(updated, *row.Name)
			}
		}
		fields = append(fields, audit.Detail("createdNames", created), audit.Detail("updatedNames", updated))
	}
	audit.Record(ctx, audit.ActionBudgetImport, fields...)
}

// readBudgetCSV reads the header and the rows, refusing a file that cannot be read as a whole: not
// CSV, unknown, repeated or missing required columns, no rows or too many.
func readBudgetCSV(file io.Reader) ([]string, [][]string, *BudgetError) {
	br := bufio.NewReader(file)
	if bom, _ := br.Peek(len(utf8BOM)); bytes.Equal(bom, utf8BOM) {
		_, _ = br.Discard(len(utf8BOM))
	}
	r := csv.NewReader(br)
	header, err := r.Read()
	if errors.Is(err, io.EOF) {
		return nil, nil, invalidCSV("")
	}
	if err != nil {
		return nil, nil, invalidCSV("")
	}
	seen := map[string]bool{}
	for i, column := range header {
		column = strings.TrimSpace(column)
		header[i] = column
		if !slices.Contains(budgetImportColumns, column) {
			return nil, nil, invalidCSV(column)
		}
		if seen[column] {
			return nil, nil, invalidCSV(column)
		}
		seen[column] = true
	}
	for _, column := range budgetImportRequired {
		if !seen[column] {
			return nil, nil, invalidCSV(column)
		}
	}
	var records [][]string
	for {
		record, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, invalidCSV("")
		}
		if len(records) == maxBudgetImportRows {
			return nil, nil, invalidCSV("")
		}
		records = append(records, record)
	}
	if len(records) == 0 {
		return nil, nil, invalidCSV("")
	}
	return header, records, nil
}

// budgetRequestFromCSV maps a row onto the payload of POST /budgets. Cells that cannot be read (a
// number, JSON, an agent) fail their column on row.
func budgetRequestFromCSV(cells map[string]string, row *importRow) budgetRequest {
	optional := func(column string) *string {
		if v := cells[column]; v != "" {
			return &v
		}
		return nil
	}
	req := budgetRequest{
		Name:        cells[csvName],
		DisplayName: optional(csvDisplayName), Description: optional(csvDescription),
		Limit: spec.BudgetLimit{Amount: cells[csvAmount], Period: cells[csvPeriod], Action: cells[csvAction]},
	}
	if v := cells[csvBlockAt]; v != "" {
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil {
			row.fail(csvBlockAt, utils.ErrCodeValidation, msgBlockPoint)
		}
		blockAt := int32(n) //nolint:gosec // parsed with a 32-bit size
		req.Limit.BlockAt = &blockAt
	}
	if cells[csvSplitBy] != "" || cells[csvSplitByExpression] != "" {
		req.Limit.SplitBy = &spec.BudgetSplit{Type: cells[csvSplitBy], Expression: optional(csvSplitByExpression)}
	}
	req.Filters = []spec.BudgetFilter{}
	for _, c := range budgetFilterColumns {
		v := cells[c.column]
		if v == "" {
			continue
		}
		// One filter for each value: values of one column are alternatives (OR), as filters of one
		// type are in the payload.
		values := csvList(v)
		if len(values) == 0 {
			row.fail(c.column, utils.ErrCodeValidation, columnMessage(c.column))
			continue
		}
		if len(values) > 1 && anyValueAllowed(c.typ) && slices.Contains(values, csvAnyValue) {
			row.fail(c.column, utils.ErrCodeValidation, columnMessage(c.column))
			continue
		}
		seen := map[string]bool{}
		for _, value := range values {
			if seen[value] {
				row.fail(c.column, utils.ErrCodeValidation, columnMessage(c.column))
				break
			}
			seen[value] = true
			id := value
			filter := spec.BudgetFilter{Type: c.typ, Id: &id}
			if value == csvAnyValue && anyValueAllowed(c.typ) {
				// '*' is the id-less filter: any project, agent or API key.
				filter.Id = nil
			} else if c.typ == models.BudgetTypeAgent {
				// An agent is <project>/<agent>: agent names are unique only per project.
				project, agent, ok := strings.Cut(value, "/")
				project, agent = strings.TrimSpace(project), strings.TrimSpace(agent)
				if !ok || project == "" || agent == "" || strings.Contains(agent, "/") {
					row.fail(csvAgent, utils.ErrCodeValidation, msgFilter)
					continue
				}
				filter.Id, filter.Project = &agent, &project
			}
			req.Filters = append(req.Filters, filter)
		}
	}
	if v := cells[csvAttributes]; v != "" {
		var expressions []string
		if err := decodeCSVJSON(v, &expressions); err != nil {
			row.fail(csvAttributes, utils.ErrCodeValidation, msgExpression)
		}
		for _, e := range expressions {
			expression := e
			req.Filters = append(req.Filters, spec.BudgetFilter{Type: models.BudgetTypeAttribute, Expression: &expression})
		}
	}
	req.Exemptions = []spec.BudgetExemption{}
	if v := cells[csvExemptions]; v != "" {
		if err := decodeCSVJSON(v, &req.Exemptions); err != nil {
			row.fail(csvExemptions, utils.ErrCodeValidation, msgExemption)
		}
	}
	if cells[csvThresholds] != "" || cells[csvChannels] != "" {
		warnings := &spec.BudgetWarnings{Thresholds: []int32{}, Channels: csvList(cells[csvChannels])}
		for _, v := range csvList(cells[csvThresholds]) {
			n, err := strconv.ParseInt(v, 10, 32)
			if err != nil {
				row.fail(csvThresholds, utils.ErrCodeValidation, msgThresholds)
				break
			}
			warnings.Thresholds = append(warnings.Thresholds, int32(n)) //nolint:gosec // parsed with a 32-bit size
		}
		req.Warnings = warnings
	}
	if v := cells[csvLabels]; v != "" {
		// One-word labels separated by ';', e.g. shop;finance.
		req.Labels = csvList(v)
	}
	return req
}

// csvList splits a ';' list, dropping empty items.
func csvList(v string) []string {
	out := []string{}
	for item := range strings.SplitSeq(v, ";") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// decodeCSVJSON reads a JSON cell strictly: unknown fields are errors, as in the payload.
func decodeCSVJSON(v string, out any) error {
	d := json.NewDecoder(strings.NewReader(v))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return err
	}
	if !atEnd(d) {
		return errors.New("text follows the value")
	}
	return nil
}

// budgetCSVColumn names the CSV column of a document field (a path from the document root, as the
// errors name it), so a row's error points at the cell to fix; empty when it is about the whole row.
func budgetCSVColumn(field string, req budgetRequest) string {
	field = strings.TrimPrefix(field, "spec.")
	switch {
	case field == "metadata.name":
		return csvName
	case field == "displayName", field == "description":
		return field
	case field == "metadata.labels":
		return csvLabels
	case field == "limit.splitBy.expression":
		return csvSplitByExpression
	case strings.HasPrefix(field, "limit.splitBy"):
		return csvSplitBy
	case strings.HasPrefix(field, "limit."):
		return strings.TrimPrefix(field, "limit.")
	case strings.HasPrefix(field, "exemptions"):
		return csvExemptions
	case strings.HasPrefix(field, "warnings.channels"):
		return csvChannels
	case strings.HasPrefix(field, "warnings"):
		return csvThresholds
	}
	if m := budgetFieldIndex.FindStringSubmatch(field); m != nil {
		i, _ := strconv.Atoi(m[1])
		if i >= len(req.Filters) {
			return ""
		}
		typ := req.Filters[i].Type
		if typ == models.BudgetTypeAttribute {
			return csvAttributes
		}
		for _, c := range budgetFilterColumns {
			if c.typ == typ {
				return c.column
			}
		}
	}
	return ""
}

// resolveExisting decides each valid row whose name is already taken: a name held by another kind
// always fails; an existing budget fails the row (fail, the default), is left as it is (skip), or
// has its editable fields replaced (update).
func (s *budgetService) resolveExisting(ctx context.Context, ouID string, rows []*importRow, onExisting string) error {
	names := []string{}
	for _, row := range rows {
		if row.budget != nil {
			names = append(names, row.name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	taken, err := s.budgetRepo.TakenNames(ctx, ouID, names)
	if err != nil {
		return fmt.Errorf("failed to check budget names: %w", err)
	}
	for _, row := range rows {
		if row.budget == nil || !slices.Contains(taken, row.name) {
			continue
		}
		incoming := row.budget
		row.budget, row.action = nil, ""
		existing, err := s.budgetRepo.Get(ctx, ouID, row.name)
		if errors.Is(err, utils.ErrBudgetNotFound) {
			row.fail(csvName, utils.ErrCodeBudgetAlreadyExists, msgExists)
			continue
		}
		if err != nil {
			return fmt.Errorf("failed to get budget %q: %w", row.name, err)
		}
		switch onExisting {
		case OnExistingSkip:
			row.action = importSkip
		case OnExistingUpdate:
			if column, message := importUpdateRefusal(existing, incoming); message != "" {
				row.fail(column, utils.ErrCodeValidation, message)
				continue
			}
			updated := *existing
			updated.Configuration = updatedBudgetConfig(existing.Configuration, incoming.Configuration)
			row.budget, row.action = &updated, importUpdate
		default:
			row.fail(csvName, utils.ErrCodeBudgetAlreadyExists, msgExists)
		}
	}
	return nil
}

// importUpdateRefusal returns why a row cannot update an existing budget, and the column to fix:
// what a budget covers is fixed after creation.
func importUpdateRefusal(existing, incoming *models.Budget) (column, message string) {
	was, now := existing.Configuration, incoming.Configuration
	switch {
	case was.Limit.Period != now.Limit.Period:
		return csvPeriod, msgChange
	case !reflect.DeepEqual(was.Limit.SplitBy, now.Limit.SplitBy):
		return csvSplitBy, msgChange
	case !sameBudgetFilters(was.Filters, now.Filters):
		return "", msgChange
	}
	return "", ""
}

// updatedBudgetConfig is a stored budget with a row's editable fields, as PUT replaces them; its
// status stays.
func updatedBudgetConfig(stored, incoming models.BudgetConfig) models.BudgetConfig {
	out := stored
	out.DisplayName, out.Description = incoming.DisplayName, incoming.Description
	out.Limit.Amount, out.Limit.Action, out.Limit.BlockAt = incoming.Limit.Amount, incoming.Limit.Action, incoming.Limit.BlockAt
	out.Exemptions, out.Warnings, out.Labels = incoming.Exemptions, incoming.Warnings, incoming.Labels
	return out
}

// importResult reports every row, in file order, with its errors or what it does.
func importResult(rows []*importRow, dryRun bool) *spec.BudgetImportResult {
	result := &spec.BudgetImportResult{DryRun: dryRun, Results: make([]spec.BudgetImportRowResult, 0, len(rows))}
	for _, row := range rows {
		r := spec.BudgetImportRowResult{Row: row.row}
		if row.name != "" {
			name := row.name
			r.Name = &name
		}
		if len(row.errs) > 0 {
			r.Errors = row.errs
			result.Summary.Error++
		} else {
			result.Summary.Valid++
			action := row.action
			r.Action = &action
			switch action {
			case importCreate:
				result.Summary.Created++
			case importUpdate:
				result.Summary.Updated++
			case importSkip:
				result.Summary.Skipped++
			}
		}
		result.Results = append(result.Results, r)
	}
	return result
}

// checkCSVColumns checks each column that can be judged on its own, and fails every one that is
// wrong, so a row lists all of its bad cells at once. Checks across columns and against existing
// projects, agents, providers and channels run afterwards, when every column is readable, with the
// same checks as POST /budgets.
func checkCSVColumns(cells map[string]string, row *importRow) {
	oneOf := func(column, value string, allowed ...string) {
		if value != "" && !slices.Contains(allowed, value) {
			row.fail(column, utils.ErrCodeValidation, columnMessage(column))
		}
	}
	required := func(column string) bool {
		if cells[column] == "" {
			row.fail(column, utils.ErrCodeValidation, columnMessage(column))
			return false
		}
		return true
	}
	if required(csvName) && !budgetNamePattern.MatchString(cells[csvName]) {
		row.fail(csvName, utils.ErrCodeValidation, msgName)
	}
	if required(csvAmount) && !validAmount(cells[csvAmount]) {
		row.fail(csvAmount, utils.ErrCodeValidation, msgAmount)
	}
	if required(csvPeriod) {
		oneOf(csvPeriod, cells[csvPeriod], budgetPeriods...)
	}
	if required(csvAction) {
		oneOf(csvAction, cells[csvAction], models.BudgetActionBlock, models.BudgetActionAllow)
	}
	oneOf(csvSplitBy, cells[csvSplitBy], budgetSplitTypes...)
	if v := cells[csvBlockAt]; v != "" {
		if n, err := strconv.Atoi(v); err == nil && (n < 1 || n > 100) {
			row.fail(csvBlockAt, utils.ErrCodeValidation, msgBlockPoint)
		}
	}
	for _, v := range csvList(cells[csvThresholds]) {
		if n, err := strconv.Atoi(v); err == nil && (n < 1 || n > maxBudgetThreshold) {
			row.fail(csvThresholds, utils.ErrCodeValidation, msgThresholds)
			break
		}
	}
}
