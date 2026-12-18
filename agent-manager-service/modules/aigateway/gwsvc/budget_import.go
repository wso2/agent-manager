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

package gwsvc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// CSV import of budgets: one budget per row, the same fields and checks
// as POST /budgets, saved all or none.

// MaxBudgetImportBytes is the largest CSV file an import takes.
const MaxBudgetImportBytes = 1 << 20

// maxBudgetImportRows is the most budgets one import creates: they are saved in one transaction.
const maxBudgetImportRows = 500

// CSV columns. Lists use ';'; attributes is a JSON array of CEL expressions and exemptions
// a JSON array of the payload's objects.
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
	csvAttributes        = "attributes"
	csvExemptions        = "exemptions"
	csvThresholds        = "thresholds"
	csvChannels          = "channels"
	csvLabels            = "labels"
)

// csvAnyValue in the project, agent or apiKey column is the id-less filter (any value).
const csvAnyValue = "*"

var (
	budgetImportColumns = []string{
		csvName, csvDisplayName, csvDescription,
		csvAmount, csvPeriod, csvAction, csvBlockAt, csvSplitBy, csvSplitByExpression,
		csvProvider, csvProject, csvAgent, csvAPIKey,
		csvAttributes, csvExemptions, csvThresholds, csvChannels, csvLabels,
	}
	budgetImportRequired = []string{csvName, csvAmount, csvPeriod, csvAction}

	// budgetFilterColumns are the columns of the filters named by id, in the order they
	// become filters; attribute filters follow them.
	budgetFilterColumns = []struct{ typ, column string }{
		{budgetTypeLLMProvider, csvProvider},
		{budgetTypeProject, csvProject},
		{budgetTypeAgent, csvAgent},
		{budgetTypeAPIKey, csvAPIKey},
	}

	budgetFieldIndex = regexp.MustCompile(`^spec\.filters\[(\d+)\]`)
	utf8BOM          = []byte{0xEF, 0xBB, 0xBF}
)

// invalidCSV refuses a file that cannot be read as a whole; field is the column at fault, when
// there is one.
func invalidCSV(field string) error {
	return &BudgetError{Code: gwerr.ErrCodeInvalidCSV, Field: field, Message: msgCSV}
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
	case csvProvider, csvProject, csvAgent, csvAPIKey:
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

// msgImportedBudget is the row error for updating a budget the gateways made.
const msgImportedBudget = "The gateways manage this budget; in Agent Control Plane only the display name, description and warnings can change"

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

// importRow is one CSV row on its way to becoming a budget.
type importRow struct {
	row    int32
	name   string
	req    budgetRequest
	budget *gwmodels.Budget // the budget the row creates, or the stored budget it updates
	action string
	errs   []apiv1.BudgetImportRowError
}

func (r *importRow) fail(column, code, message string) {
	e := apiv1.BudgetImportRowError{Code: code, Message: message}
	if column != "" {
		e.Column = &column
	}
	r.errs = append(r.errs, e)
}

func (s *budgetService) Import(ctx context.Context, ouID, createdBy string, file io.Reader, dryRun bool, onExisting string) (*apiv1.BudgetImportResult, error) {
	if ouID == "" {
		return nil, gwerr.ErrOrganizationNotFound
	}
	if onExisting == "" {
		onExisting = OnExistingFail
	}
	if onExisting != OnExistingFail && onExisting != OnExistingSkip && onExisting != OnExistingUpdate {
		return nil, invalidBudget("onExisting", msgQuery)
	}
	header, records, err := readBudgetCSV(file)
	if err != nil {
		return nil, err
	}

	rows := make([]*importRow, 0, len(records))
	// The organization's handle is read on the first row that needs it, then kept.
	var orgName string
	orgHandle := func() (string, error) {
		if orgName == "" {
			var err error
			if orgName, err = s.orgHandle(ctx, ouID); err != nil {
				return "", err
			}
		}
		return orgName, nil
	}
	firstRow := map[string]int32{}
	for i, record := range records {
		cells := make(map[string]string, len(header))
		for c, column := range header {
			cells[column] = strings.TrimSpace(record[c])
		}
		row := &importRow{row: int32(i + 2), name: cells[csvName]}
		rows = append(rows, row)
		row.req = budgetRequestFromCSV(cells, row)
		checkCSVColumns(cells, row)
		if row.name != "" {
			if _, seen := firstRow[row.name]; seen {
				row.fail(csvName, gwerr.ErrCodeBudgetNameRepeated, msgNameRepeated)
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
		budget, err := s.prepareBudgetWith(ctx, ouID, createdBy, row.req, orgHandle)
		var be *BudgetError
		switch {
		case errors.As(err, &be):
			row.fail(budgetCSVColumn(be.Field, row.req), be.Code, be.Message)
		case err != nil:
			return nil, err
		default:
			row.budget, row.action = budget, importCreate
		}
	}
	if err := s.resolveExisting(ctx, ouID, rows, onExisting); err != nil {
		return nil, err
	}

	result := importResult(rows, dryRun)
	if dryRun || result.Summary.Error > 0 {
		return result, nil
	}
	var creates, updates []*gwmodels.Budget
	var names, updatedNames []string
	for _, row := range rows {
		switch row.action {
		case importCreate:
			creates, names = append(creates, row.budget), append(names, row.name)
		case importUpdate:
			updates, updatedNames = append(updates, row.budget), append(updatedNames, row.name)
		}
	}
	if err := s.budgetRepo.CreateManyForControlPlane(ctx, creates, names, updates); err != nil {
		// Another request took a name after the check: nothing was saved.
		var taken *gwrepo.BudgetNameTakenError
		if !errors.As(err, &taken) {
			return nil, err
		}
		for _, row := range rows {
			if row.name == taken.Name {
				row.fail(csvName, gwerr.ErrCodeBudgetAlreadyExists, msgExists)
			}
		}
		return importResult(rows, dryRun), nil
	}
	result.Applied = true
	modkit.AuditDetail(ctx, "createdCount", len(creates))
	modkit.AuditDetail(ctx, "updatedCount", len(updates))
	// A record lists at most 64 names; the counts above are of all.
	modkit.AuditDetail(ctx, "createdNames", names)
	modkit.AuditDetail(ctx, "updatedNames", updatedNames)
	for _, b := range creates {
		s.gateways.SendBudget(ctx, b, true)
	}
	for _, b := range updates {
		s.gateways.SendBudget(ctx, b, false)
	}
	return result, nil
}

// requireImportChannelAccess is requireChannelAccess for a row: a budget the file would
// create has no channels yet, one it would update has the ones it holds now. The budget is
// read only for a caller without events:read and a row that names channels.
func (s *budgetService) requireImportChannelAccess(ctx context.Context, ouID string, row *importRow) error {
	next := row.req.Warnings
	if next == nil || len(next.Channels) == 0 || s.canNameChannels(ctx) {
		return nil
	}
	var current *gwmodels.BudgetWarnings
	existing, err := s.budgetRepo.Get(ctx, ouID, row.name)
	switch {
	case err == nil:
		current = existing.Configuration.Warnings
	case !errors.Is(err, gwerr.ErrBudgetNotFound):
		return err
	}
	return s.requireChannelAccess(ctx, current, next)
}

// readBudgetCSV reads the header and the rows, refusing a file that cannot be read as a
// whole: not CSV, unknown, repeated or missing required columns, no rows or too many.
func readBudgetCSV(file io.Reader) ([]string, [][]string, error) {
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

// budgetRequestFromCSV maps a row onto the payload of POST /budgets. Cells that cannot be
// read (a number, JSON, an agent) fail their column on row.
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
		Limit: apiv1.BudgetLimit{Amount: cells[csvAmount], Period: cells[csvPeriod], Action: cells[csvAction]},
	}
	if v := cells[csvBlockAt]; v != "" {
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil {
			row.fail(csvBlockAt, httpx.ErrCodeValidation, msgBlockPoint)
		}
		blockAt := int32(n)
		req.Limit.BlockAt = &blockAt
	}
	if cells[csvSplitBy] != "" || cells[csvSplitByExpression] != "" {
		req.Limit.SplitBy = &apiv1.BudgetSplit{Type: cells[csvSplitBy], Expression: optional(csvSplitByExpression)}
	}
	req.Filters = []apiv1.BudgetFilter{}
	for _, c := range budgetFilterColumns {
		v := cells[c.column]
		if v == "" {
			continue
		}
		// One filter for each value: values of one column are alternatives (OR), as filters
		// of one type are in the payload.
		values := csvList(v)
		if len(values) == 0 {
			row.fail(c.column, httpx.ErrCodeValidation, columnMessage(c.column))
			continue
		}
		if len(values) > 1 && c.typ != budgetTypeLLMProvider && slices.Contains(values, csvAnyValue) {
			row.fail(c.column, httpx.ErrCodeValidation, columnMessage(c.column))
			continue
		}
		seen := map[string]bool{}
		for _, value := range values {
			if seen[value] {
				row.fail(c.column, httpx.ErrCodeValidation, columnMessage(c.column))
				break
			}
			seen[value] = true
			id := value
			filter := apiv1.BudgetFilter{Type: c.typ, Id: &id}
			if value == csvAnyValue && c.typ != budgetTypeLLMProvider {
				// '*' is the id-less filter: any project, agent or API key.
				filter.Id = nil
			} else if c.typ == budgetTypeAgent {
				// An agent is <project>/<agent>: agent names are unique only per project.
				project, agent, ok := strings.Cut(value, "/")
				project, agent = strings.TrimSpace(project), strings.TrimSpace(agent)
				if !ok || project == "" || agent == "" || strings.Contains(agent, "/") {
					row.fail(csvAgent, httpx.ErrCodeValidation, msgFilter)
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
			row.fail(csvAttributes, httpx.ErrCodeValidation, msgExpression)
		}
		for _, e := range expressions {
			expression := e
			req.Filters = append(req.Filters, apiv1.BudgetFilter{Type: budgetTypeAttribute, Expression: &expression})
		}
	}
	req.Exemptions = []apiv1.BudgetExemption{}
	if v := cells[csvExemptions]; v != "" {
		if err := decodeCSVJSON(v, &req.Exemptions); err != nil {
			row.fail(csvExemptions, httpx.ErrCodeValidation, msgExemption)
		}
	}
	if cells[csvThresholds] != "" || cells[csvChannels] != "" {
		warnings := &apiv1.BudgetWarnings{Thresholds: []int32{}, Channels: csvList(cells[csvChannels])}
		for _, v := range csvList(cells[csvThresholds]) {
			n, err := strconv.ParseInt(v, 10, 32)
			if err != nil {
				row.fail(csvThresholds, httpx.ErrCodeValidation, msgThresholds)
				break
			}
			warnings.Thresholds = append(warnings.Thresholds, int32(n))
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
	for _, item := range strings.Split(v, ";") {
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
		return errors.New("content after the JSON value")
	}
	return nil
}

// budgetCSVColumn names the CSV column of a payload field, so a row's error points at
// the cell to fix; empty when it is about the whole row.
func budgetCSVColumn(field string, req budgetRequest) string {
	switch {
	case field == "metadata.name":
		return csvName
	case field == "orgId":
		return field
	case field == "spec.displayName":
		return csvDisplayName
	case field == "spec.description":
		return csvDescription
	case field == "metadata.labels":
		return csvLabels
	case field == "spec.limit.splitBy.expression":
		return csvSplitByExpression
	case strings.HasPrefix(field, "spec.limit.splitBy"):
		return csvSplitBy
	case strings.HasPrefix(field, "spec.limit."):
		return strings.TrimPrefix(field, "spec.limit.")
	case strings.HasPrefix(field, "spec.exemptions"):
		return csvExemptions
	case strings.HasPrefix(field, "spec.warnings.channels"):
		return csvChannels
	case strings.HasPrefix(field, "spec.warnings"):
		return csvThresholds
	}
	if m := budgetFieldIndex.FindStringSubmatch(field); m != nil {
		i, _ := strconv.Atoi(m[1])
		if i >= len(req.Filters) {
			return ""
		}
		typ := req.Filters[i].Type
		if typ == budgetTypeAttribute {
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

// resolveExisting decides each valid row whose name is already taken: a
// name held by another kind always fails; an existing budget fails the row (fail, the
// default), is left as it is (skip), or has its editable fields replaced (update).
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
		return err
	}
	for _, row := range rows {
		if row.budget == nil || !slices.Contains(taken, row.name) {
			continue
		}
		incoming := row.budget
		row.budget, row.action = nil, ""
		existing, err := s.budgetRepo.Get(ctx, ouID, row.name)
		if errors.Is(err, gwerr.ErrBudgetNotFound) {
			row.fail(csvName, gwerr.ErrCodeBudgetAlreadyExists, msgExists)
			continue
		}
		if err != nil {
			return err
		}
		switch onExisting {
		case OnExistingSkip:
			row.action = importSkip
		case OnExistingUpdate:
			if existing.Origin == gwmodels.BudgetOriginGateway {
				row.fail(csvName, gwerr.ErrCodeArtifactReadOnly, msgImportedBudget)
				continue
			}
			if column, message := importUpdateRefusal(existing, incoming); message != "" {
				row.fail(column, httpx.ErrCodeValidation, message)
				continue
			}
			updated := *existing
			updated.Configuration = updatedConfig(existing.Configuration, incoming.Configuration)
			row.budget, row.action = &updated, importUpdate
		default:
			row.fail(csvName, gwerr.ErrCodeBudgetAlreadyExists, msgExists)
		}
	}
	return nil
}

// importUpdateRefusal returns why a row cannot update an existing budget, and the column
// to fix: what a budget covers is fixed after creation.
func importUpdateRefusal(existing, incoming *gwmodels.Budget) (column, message string) {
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

func updatedConfig(stored, incoming gwmodels.BudgetConfig) gwmodels.BudgetConfig {
	out := stored
	out.DisplayName, out.Description = incoming.DisplayName, incoming.Description
	out.Limit.Amount, out.Limit.Action, out.Limit.BlockAt = incoming.Limit.Amount, incoming.Limit.Action, incoming.Limit.BlockAt
	out.Exemptions, out.Warnings, out.Labels = incoming.Exemptions, incoming.Warnings, incoming.Labels
	return out
}

// importResult reports every row, in file order, with its errors or what it does.
func importResult(rows []*importRow, dryRun bool) *apiv1.BudgetImportResult {
	result := &apiv1.BudgetImportResult{DryRun: dryRun, Results: make([]apiv1.BudgetImportRowResult, 0, len(rows))}
	for _, row := range rows {
		r := apiv1.BudgetImportRowResult{Row: row.row}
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

// checkCSVColumns checks each column that can be judged on its own, and fails every one
// that is wrong, so a row lists all of its bad cells at once. Checks across columns and
// against existing projects, agents, providers and channels run afterwards, when every
// column is readable (prepareBudget), and report one problem at a time.
func checkCSVColumns(cells map[string]string, row *importRow) {
	oneOf := func(column, value string, allowed ...string) {
		if value != "" && !slices.Contains(allowed, value) {
			row.fail(column, httpx.ErrCodeValidation, columnMessage(column))
		}
	}
	required := func(column string) bool {
		if cells[column] == "" {
			row.fail(column, httpx.ErrCodeValidation, columnMessage(column))
			return false
		}
		return true
	}
	if required(csvName) && !budgetNamePattern.MatchString(cells[csvName]) {
		row.fail(csvName, httpx.ErrCodeValidation, msgName)
	}
	if required(csvAmount) {
		// The pattern goes first, so exponents are refused before they are parsed.
		valid := budgetAmountPattern.MatchString(cells[csvAmount])
		if valid {
			amount, ok := new(big.Rat).SetString(cells[csvAmount])
			valid = ok && amount.Sign() > 0
		}
		if !valid {
			row.fail(csvAmount, httpx.ErrCodeValidation, msgAmount)
		}
	}
	if required(csvPeriod) {
		oneOf(csvPeriod, cells[csvPeriod], "day", "week", "month")
	}
	if required(csvAction) {
		oneOf(csvAction, cells[csvAction], "block", "allow")
	}
	oneOf(csvSplitBy, cells[csvSplitBy], budgetFilterTypes...)
	if v := cells[csvBlockAt]; v != "" {
		if n, err := strconv.Atoi(v); err == nil && (n < 1 || n > 100) {
			row.fail(csvBlockAt, httpx.ErrCodeValidation, msgBlockPoint)
		}
	}
	for _, v := range csvList(cells[csvThresholds]) {
		if n, err := strconv.Atoi(v); err == nil && (n < 1 || n > maxBudgetThreshold) {
			row.fail(csvThresholds, httpx.ErrCodeValidation, msgThresholds)
			break
		}
	}
}
