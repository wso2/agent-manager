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
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspec"
)

// apiWording matches what a message must not say: a field path ("limit.amount", "filters[0]",
// "spec.") or a term of the API ("splitBy", "blockAt"). "CEL" may only be named as the "CEL
// expression" the form itself asks for. The message is for a person; the exact field is the
// error's Field, which reaches the client as additionalData.field.
var apiWording = regexp.MustCompile(
	`\b(?:spec\.)?(?:limit|filters|exemptions|warnings|metadata)(?:\.[a-z]|\[\d)` +
		`|\bspec\.|\bCEL\b(?:[^ ]| [^e]|$)|\bsplitBy\b|\bgroupBy\b|\bapiVersion\b|\bblockAt\b|\bllmProvider\b|\bapiKey\b`)

// assertGenericMessage checks a message follows the convention: short and fixed, with no value,
// quote, field path or API term and no full stop, like the platform's "Invalid input". Where the
// problem is belongs to the error's field, not to the message.
func assertGenericMessage(t *testing.T, message, label string) {
	t.Helper()
	assert.NotEmpty(t, message, label)
	assert.LessOrEqual(t, len(message), 45, "%s: %q is too long to be generic", label, message)
	assert.NotRegexp(t, apiWording, message, "%s: %q is written for the API", label, message)
	assert.NotRegexp(t, `[0-9"'`+"`"+`]`, message, "%s: %q carries a value or a quote", label, message)
	assert.False(t, strings.HasSuffix(message, "."), "%s: %q ends in a full stop", label, message)
}

func assertGenericError(t *testing.T, err error, label string) *BudgetError {
	t.Helper()
	var be *BudgetError
	require.ErrorAs(t, err, &be, label)
	assertGenericMessage(t, be.Message, label)
	return be
}

func guardRequest(name string) budgetRequest {
	r := projectBudgetRequest(name)
	r.Limit.SplitBy = nil
	return r
}

// invalidBudgetRequests is a table of budgets that each break one rule, reaching the branches of
// the validators that have a message.
func invalidBudgetRequests() map[string]func(*budgetRequest) {
	attribute := func(expression string) gwspec.BudgetFilter {
		return gwspec.BudgetFilter{Type: "attribute", Expression: strPtr(expression)}
	}
	long := strings.Repeat("a", 5000)
	return map[string]func(*budgetRequest){
		"bad name":            func(r *budgetRequest) { r.Name = "Not Valid" },
		"long display name":   func(r *budgetRequest) { r.DisplayName = strPtr(long) },
		"long description":    func(r *budgetRequest) { r.Description = strPtr(long) },
		"bad status":          func(r *budgetRequest) { r.Status = strPtr("paused") },
		"too many labels":     func(r *budgetRequest) { r.Labels = strings.Split(strings.Repeat("l,", 11), ",")[:11] },
		"bad label":           func(r *budgetRequest) { r.Labels = []string{"-bad-"} },
		"repeated label":      func(r *budgetRequest) { r.Labels = []string{"a", "a"} },
		"amount zero":         func(r *budgetRequest) { r.Limit.Amount = "0" },
		"amount text":         func(r *budgetRequest) { r.Limit.Amount = "abc" },
		"amount exponent":     func(r *budgetRequest) { r.Limit.Amount = "1e3" },
		"amount negative":     func(r *budgetRequest) { r.Limit.Amount = "-5" },
		"bad period":          func(r *budgetRequest) { r.Limit.Period = "year" },
		"bad action":          func(r *budgetRequest) { r.Limit.Action = "pause" },
		"block point low":     func(r *budgetRequest) { r.Limit.BlockAt = int32Ptr(0) },
		"block point high":    func(r *budgetRequest) { r.Limit.BlockAt = int32Ptr(101) },
		"block point, allow":  func(r *budgetRequest) { r.Limit.Action, r.Limit.BlockAt = "allow", int32Ptr(90) },
		"bad split type":      func(r *budgetRequest) { r.Limit.SplitBy = &gwspec.BudgetSplit{Type: "colour"} },
		"split expression on": func(r *budgetRequest) { r.Limit.SplitBy = &gwspec.BudgetSplit{Type: "agent", Expression: strPtr("x")} },
		"split without expression": func(r *budgetRequest) {
			r.Limit.SplitBy = &gwspec.BudgetSplit{Type: "attribute"}
		},
		"split bad expression": func(r *budgetRequest) {
			r.Limit.SplitBy = &gwspec.BudgetSplit{Type: "attribute", Expression: strPtr("((")}
		},
		"split wrong result": func(r *budgetRequest) {
			r.Limit.SplitBy = &gwspec.BudgetSplit{Type: "attribute", Expression: strPtr("1 + 1")}
		},
		"split long expression": func(r *budgetRequest) {
			r.Limit.SplitBy = &gwspec.BudgetSplit{Type: "attribute", Expression: strPtr(strings.Repeat("a", 2000))}
		},
		"split against a filter": func(r *budgetRequest) {
			r.Limit.SplitBy = &gwspec.BudgetSplit{Type: "project"}
		},
		"too many filters": func(r *budgetRequest) {
			r.Filters = make([]gwspec.BudgetFilter, maxBudgetFilters+1)
			for i := range r.Filters {
				r.Filters[i] = attribute("true")
			}
		},
		"bad filter type": func(r *budgetRequest) { r.Filters = []gwspec.BudgetFilter{{Type: "colour"}} },
		"attribute filter with id": func(r *budgetRequest) {
			r.Filters = []gwspec.BudgetFilter{{Type: "attribute", Id: strPtr("a"), Expression: strPtr("true")}}
		},
		"attribute without expression": func(r *budgetRequest) { r.Filters = []gwspec.BudgetFilter{{Type: "attribute"}} },
		"filter bad expression":        func(r *budgetRequest) { r.Filters = []gwspec.BudgetFilter{attribute("((")} },
		"filter wrong result":          func(r *budgetRequest) { r.Filters = []gwspec.BudgetFilter{attribute("1 + 1")} },
		"filter long expression":       func(r *budgetRequest) { r.Filters = []gwspec.BudgetFilter{attribute(strings.Repeat("a", 2000))} },
		"expression on a project": func(r *budgetRequest) {
			r.Filters = []gwspec.BudgetFilter{{Type: "project", Id: strPtr("p"), Expression: strPtr("x")}}
		},
		"empty id":                  func(r *budgetRequest) { r.Filters = []gwspec.BudgetFilter{{Type: "project", Id: strPtr(" ")}} },
		"provider without id":       func(r *budgetRequest) { r.Filters = []gwspec.BudgetFilter{{Type: "llmProvider"}} },
		"agent with only a project": func(r *budgetRequest) { r.Filters = []gwspec.BudgetFilter{{Type: "agent", Project: strPtr("p")}} },
		"project on a project": func(r *budgetRequest) {
			r.Filters = []gwspec.BudgetFilter{{Type: "project", Id: strPtr("p"), Project: strPtr("q")}}
		},
		"repeated filter": func(r *budgetRequest) {
			r.Filters = []gwspec.BudgetFilter{{Type: "project", Id: strPtr("api-platform")}, {Type: "project", Id: strPtr("api-platform")}}
		},
		"any with others": func(r *budgetRequest) {
			r.Filters = []gwspec.BudgetFilter{{Type: "project"}, {Type: "project", Id: strPtr("api-platform")}}
		},
		"too many exemptions": func(r *budgetRequest) {
			r.Exemptions = make([]gwspec.BudgetExemption, maxBudgetExemptions+1)
			for i := range r.Exemptions {
				r.Exemptions[i] = gwspec.BudgetExemption{Type: "project", Id: strPtr("p")}
			}
		},
		"project exemption without id": func(r *budgetRequest) { r.Exemptions = []gwspec.BudgetExemption{{Type: "project"}} },
		"agent exemption no project":   func(r *budgetRequest) { r.Exemptions = []gwspec.BudgetExemption{{Type: "agent", Id: strPtr("a")}} },
		"attribute exemption no expr":  func(r *budgetRequest) { r.Exemptions = []gwspec.BudgetExemption{{Type: "attribute"}} },
		"exemption bad expression": func(r *budgetRequest) {
			r.Exemptions = []gwspec.BudgetExemption{{Type: "attribute", Expression: strPtr("((")}}
		},
		"exemption long expression": func(r *budgetRequest) {
			r.Exemptions = []gwspec.BudgetExemption{{Type: "attribute", Expression: strPtr(strings.Repeat("a", 2000))}}
		},
		"bad exemption type": func(r *budgetRequest) { r.Exemptions = []gwspec.BudgetExemption{{Type: "colour"}} },
		"no thresholds":      func(r *budgetRequest) { r.Warnings = &gwspec.BudgetWarnings{Channels: []string{"finance-email"}} },
		"repeated threshold": func(r *budgetRequest) {
			r.Warnings = &gwspec.BudgetWarnings{Thresholds: []int32{80, 80}, Channels: []string{"finance-email"}}
		},
		"threshold out of range": func(r *budgetRequest) {
			r.Warnings = &gwspec.BudgetWarnings{Thresholds: []int32{0}, Channels: []string{"finance-email"}}
		},
		"no channels": func(r *budgetRequest) { r.Warnings = &gwspec.BudgetWarnings{Thresholds: []int32{80}} },
		"repeated channel": func(r *budgetRequest) {
			r.Warnings = &gwspec.BudgetWarnings{Thresholds: []int32{80}, Channels: []string{"finance-email", "finance-email"}}
		},
		"blank channel": func(r *budgetRequest) {
			r.Warnings = &gwspec.BudgetWarnings{Thresholds: []int32{80}, Channels: []string{" "}}
		},
		"unknown channel": func(r *budgetRequest) {
			r.Warnings = &gwspec.BudgetWarnings{Thresholds: []int32{80}, Channels: []string{"nowhere"}}
		},
	}
}

// Messages are generic. The field is what names where.
func TestBudgetMessages_AreGeneric(t *testing.T) {
	env := newBudgetTestEnv(t)
	seen := map[string]bool{}
	for name, mutate := range invalidBudgetRequests() {
		req := guardRequest("guard-budget")
		mutate(&req)
		if name == "split against a filter" {
			req.Filters = []gwspec.BudgetFilter{{Type: "project", Id: strPtr("api-platform")}}
		}
		_, err := env.create(context.Background(), budgetTestOrg, "alice", req)
		require.Error(t, err, name)
		var be *BudgetError
		if !assert.ErrorAs(t, err, &be, "%s: a refusal, not a failure (%v)", name, err) {
			continue
		}
		assertGenericMessage(t, be.Message, name)
		seen[be.Field+"\x00"+be.Message] = true
	}
	assert.Greater(t, len(invalidBudgetRequests()), 45, "the table covers the validators' rules")
	assert.GreaterOrEqual(t, len(seen), 25, "and reaches many different (field, message) pairs")
}

// The pattern catches the wording it keeps out, so the guard above cannot go blind.
func TestBudgetMessages_PatternCatchesAPIWording(t *testing.T) {
	for _, old := range []string{
		"limit.splitBy.expression is not a valid CEL expression.",
		"filters[0].expression is not a valid CEL expression.",
		"limit.amount must be a decimal above zero.",
		"warnings.channels takes 1-20 channels.",
		"limit.blockAt applies only to the block action.",
		"groupBy must be one of project, agent.",
		"apiVersion must be ai-control-plane.choreolabs.com/v1.",
		"An llmProvider filter needs an id.",
	} {
		assert.Regexp(t, apiWording, old)
	}
	assert.NotRegexp(t, apiWording, "Amount exceeds the organization limit.")
	assert.NotRegexp(t, apiWording, msgExpression)
}

func TestBudgetMessages_OfTheKindAndTheEdit(t *testing.T) {
	_, err := budgetFromKind(gwspec.Budget{ApiVersion: "v9", Kind: "Budget"})
	_ = assertGenericError(t, err, "version")
	_, err = budgetFromKind(gwspec.Budget{ApiVersion: budgetAPIVersion, Kind: "Other"})
	_ = assertGenericError(t, err, "kind")
	blank := map[string]string{AnnotationOrgID: " "}
	_, err = budgetFromKind(gwspec.Budget{ApiVersion: budgetAPIVersion, Kind: "Budget", Metadata: gwspec.BudgetMetadata{Annotations: &blank}})
	_ = assertGenericError(t, err, "blank organization")
	_ = assertGenericError(t, sameOrg(strPtr("other"), "acme"), "other organization")

	env := newBudgetTestEnv(t)
	_, err = env.create(context.Background(), budgetTestOrg, "alice", guardRequest("to-edit"))
	require.NoError(t, err)
	_, err = env.svc.Get(context.Background(), budgetTestOrg, "nothing-here")
	assert.Equal(t, msgNotFound, assertGenericError(t, err, "not found").Message)
	_, err = env.create(context.Background(), budgetTestOrg, "alice", guardRequest("taken"))
	assert.Equal(t, msgExists, assertGenericError(t, err, "name taken").Message)

	// The edit: a renamed budget and a changed period are refused.
	current, err := env.svc.Get(context.Background(), budgetTestOrg, "to-edit")
	require.NoError(t, err)
	renamed := *current
	renamed.Status = nil
	renamed.Metadata.Name = "other-name"
	_, err = env.svc.Update(context.Background(), budgetTestOrg, "to-edit", renamed)
	_ = assertGenericError(t, err, "rename")
	changed := *current
	changed.Status = nil
	changed.Spec.Limit.Period = "day"
	_, err = env.svc.Update(context.Background(), budgetTestOrg, "to-edit", changed)
	assert.Equal(t, msgChange, assertGenericError(t, err, "fixed period").Message)
}

func TestBudgetMessages_OfExpressions(t *testing.T) {
	for _, c := range []struct {
		expression string
		split      bool
	}{{"((", false}, {"1 + 1", false}, {"1 + 1", true}, {"true", true}, {"[1, 2].map(x, [1, 2].map(y, [1, 2].map(z, x + y + z)))", false}} {
		if err := checkBudgetExpression("filters[0].expression", c.expression, c.split); err != nil {
			be := assertGenericError(t, err, c.expression)
			assert.Equal(t, msgExpression, be.Message)
			assert.Equal(t, gwerr.ErrCodeInvalidExpression, be.Code)
			assert.Equal(t, "filters[0].expression", be.Field)
		}
	}
}

func TestBudgetMessages_OfListQueries(t *testing.T) {
	env := newBudgetTestEnv(t)
	ctx := context.Background()
	for name, call := range map[string]func() error{
		"page size": func() error { _, err := env.svc.List(ctx, budgetTestOrg, nil, nil, "", "", 1000, 0); return err },
		"offset":    func() error { _, err := env.svc.List(ctx, budgetTestOrg, nil, nil, "", "", 10, -1); return err },
		"status":    func() error { _, err := env.svc.List(ctx, budgetTestOrg, nil, nil, "", "paused", 10, 0); return err },
		"search": func() error {
			_, err := env.svc.List(ctx, budgetTestOrg, nil, nil, strings.Repeat("a", 5000), "", 10, 0)
			return err
		},
		"filter format": func() error {
			_, err := env.svc.List(ctx, budgetTestOrg, []string{"nonsense"}, nil, "", "", 10, 0)
			return err
		},
		"usage offset": func() error { _, err := env.svc.Usage(ctx, budgetTestOrg, "x", 10, -1); return err },
	} {
		err := call()
		require.Error(t, err, name)
		var be *BudgetError
		if errors.As(err, &be) {
			assert.Equal(t, msgQuery, be.Message, name)
			assertGenericMessage(t, be.Message, name)
		}
	}
}

func TestBudgetMessages_VocabularyIsGeneric(t *testing.T) {
	for _, m := range []string{
		msgBudget, msgName, msgDescription, msgStatus, msgLabel, msgLabels, msgText, msgOrg, msgAmount, msgPeriod,
		msgAction, msgBlockPoint, msgSplit, msgFilter, msgFilters, msgExemption, msgExemptions, msgThresholds,
		msgChannels, msgExpression, msgQuery, msgCSV, msgChange, msgReadOnly, msgExists, msgNotFound,
		msgNameRepeated, msgUnsupported, "Referenced project not found", "Referenced agent not found",
		"Referenced LLM provider not found", "Referenced API key not found", "Notification channel not found",
		"Notification channel is not available",
	} {
		assertGenericMessage(t, m, m)
	}
}

func TestBudgetMessages_OfCSVRowsAreGenericAndNameTheColumn(t *testing.T) {
	env := newBudgetTestEnv(t)
	file := "name,amount,period,action,blockAt,project,thresholds,attributes,exemptions\n" +
		"Bad Name,5,day,block,,,,,\n" +
		"bad-amount,abc,day,block,,,,,\n" +
		"bad-period,5,year,block,,,,,\n" +
		"bad-block,5,day,block,x,,,,\n" +
		"bad-filter,5,day,block,,*;billing,,,\n" +
		"bad-thresholds,5,day,block,,,x,,\n" +
		"bad-attributes,5,day,block,,,,not json,\n" +
		"bad-exemptions,5,day,block,,,,,not json\n"
	result, err := env.svc.Import(context.Background(), budgetTestOrg, "alice", strings.NewReader(file), true, "")
	require.NoError(t, err)
	require.Len(t, result.Results, 8)
	for i, r := range result.Results {
		require.NotEmpty(t, r.Errors, "row %d", i+1)
		for _, e := range r.Errors {
			assertGenericMessage(t, e.Message, "row")
			assert.NotEmpty(t, e.GetColumn(), "row %d names its column", i+1)
		}
	}
	// A file that cannot be read is refused as a whole, generically; a bad header names its column.
	for name, data := range map[string]string{"empty": "", "unknown column": "name,colour\nx,y\n", "missing column": "name\nx\n", "no rows": "name,amount,period,action\n"} {
		_, err := env.svc.Import(context.Background(), budgetTestOrg, "alice", strings.NewReader(data), true, "")
		require.Error(t, err, name)
		assert.Equal(t, msgCSV, assertGenericError(t, err, name).Message)
	}
	_, err = env.svc.Import(context.Background(), budgetTestOrg, "alice", strings.NewReader("name,colour\nx,y\n"), true, "")
	assert.Equal(t, "colour", assertGenericError(t, err, "unknown column").Field)
	_, err = env.svc.Import(context.Background(), budgetTestOrg, "alice", strings.NewReader("name,amount,period,action\nx,1,day,block\n"), true, "sideways")
	assert.Equal(t, msgQuery, assertGenericError(t, err, "onExisting").Message)
}
