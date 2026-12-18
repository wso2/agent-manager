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
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// pushedBudgetConfig is a gateway's Budget kind named name; edit changes its spec, and labels are its metadata.labels.
func pushedBudgetConfig(t *testing.T, name string, labels []string, edit func(spec map[string]any)) json.RawMessage {
	t.Helper()
	spec := map[string]any{
		"status":     "active",
		"limit":      map[string]any{"amount": "500", "period": "month", "action": "block", "blockAt": 90},
		"filters":    []any{map[string]any{"type": "llmProvider", "id": "openai"}},
		"exemptions": []any{map[string]any{"type": "project", "id": "ops"}},
	}
	if edit != nil {
		edit(spec)
	}
	meta := map[string]any{"name": name}
	if labels != nil {
		meta["labels"] = labels
	}
	raw, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": kindBudget, "metadata": meta, "spec": spec,
	})
	require.NoError(t, err)
	return raw
}

// requireBudgetItemError asserts err is an item error whose text starts with field.
func requireBudgetItemError(t *testing.T, err error, field string) string {
	t.Helper()
	var ie *itemError
	require.True(t, errors.As(err, &ie), "want an item error, got %v", err)
	assert.True(t, strings.HasPrefix(ie.msg, field+": "), "%q names %s", ie.msg, field)
	return ie.msg
}

func TestBudgetImportDecodesGatewayBudget(t *testing.T) {
	got, err := decodeImportedBudget(pushedBudgetConfig(t, "team-a", []string{"finance"}, func(spec map[string]any) {
		delete(spec, "status")
		spec["budgetKey"] = "team-a.key"
		spec["limit"] = map[string]any{
			"amount": "250.50", "period": "week", "action": "block",
			"splitBy": map[string]any{"type": "project"},
		}
	}))

	require.NoError(t, err)
	assert.Equal(t, "team-a", got.Name)
	assert.Equal(t, "team-a.key", got.Key)
	assert.Equal(t, "team-a", got.Config.DisplayName, "the display name is the name")
	assert.Nil(t, got.Config.Description)
	assert.Nil(t, got.Config.Warnings)
	assert.Equal(t, budgetStatusActive, got.Config.Status, "a status left out is active, as on the gateway")
	assert.Equal(t, "250.50", got.Config.Limit.Amount)
	assert.Equal(t, "week", got.Config.Limit.Period)
	require.NotNil(t, got.Config.Limit.BlockAt)
	assert.Equal(t, int32(budgetDefaultBlockAt), *got.Config.Limit.BlockAt)
	assert.Equal(t, &gwmodels.BudgetSplit{Type: "project"}, got.Config.Limit.SplitBy)
	require.Len(t, got.Config.Filters, 1)
	assert.Equal(t, "llmProvider", got.Config.Filters[0].Type)
	require.Len(t, got.Config.Exemptions, 1)
	assert.Equal(t, "project", got.Config.Exemptions[0].Type)
	assert.Equal(t, []string{"finance"}, got.Config.Labels)
}

func TestBudgetImportRefusesEnvironmentFilter(t *testing.T) {
	env := map[string]any{"type": "environment", "id": "dev"}
	for _, tc := range []struct {
		name, field string
		edit        func(spec map[string]any)
	}{
		{"filter", "spec.filters[0].type", func(spec map[string]any) { spec["filters"] = []any{env} }},
		{"split", "spec.limit.splitBy.type", func(spec map[string]any) {
			spec["limit"] = map[string]any{
				"amount": "10", "period": "day", "action": "allow",
				"splitBy": map[string]any{"type": "environment"},
			}
		}},
		{"exemption", "spec.exemptions[0].type", func(spec map[string]any) { spec["exemptions"] = []any{env} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodeImportedBudget(pushedBudgetConfig(t, "team-a", nil, tc.edit))

			requireBudgetItemError(t, err, tc.field)
		})
	}
}

func TestBudgetImportRefusesDottedOrLongName(t *testing.T) {
	for _, name := range []string{"team.a", strings.Repeat("a", 64), strings.Repeat("b", 70)} {
		t.Run(name, func(t *testing.T) {
			_, err := decodeImportedBudget(pushedBudgetConfig(t, name, nil, nil))

			requireBudgetItemError(t, err, "metadata.name")
		})
	}
}

func TestBudgetImportDefaultsKeyToName(t *testing.T) {
	got, err := decodeImportedBudget(pushedBudgetConfig(t, "team-a", nil, nil))
	require.NoError(t, err)
	assert.Equal(t, "team-a", got.Key, "without spec.budgetKey the gateway counts under the name")

	_, err = decodeImportedBudget(pushedBudgetConfig(t, "team-a", nil, func(spec map[string]any) {
		spec["budgetKey"] = "has space"
	}))
	requireBudgetItemError(t, err, "spec.budgetKey")
}

func TestBudgetImportErrorNeverQuotesConfig(t *testing.T) {
	const expr = `request.auth.claims.team == "secret-team" &&`
	for _, tc := range []struct {
		name, field string
		edit        func(spec map[string]any)
	}{
		{"filter", "spec.filters[0].expression", func(spec map[string]any) {
			spec["filters"] = []any{map[string]any{"type": "attribute", "expression": expr}}
		}},
		{"exemption", "spec.exemptions[0].expression", func(spec map[string]any) {
			spec["exemptions"] = []any{map[string]any{"type": "attribute", "expression": expr}}
		}},
		{"filter id", "spec.filters[0].project", func(spec map[string]any) {
			spec["filters"] = []any{map[string]any{"type": "project", "id": "secret-project", "project": "secret-team"}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodeImportedBudget(pushedBudgetConfig(t, "team-a", nil, tc.edit))

			msg := requireBudgetItemError(t, err, tc.field)
			assert.NotContains(t, msg, "secret-team")
			assert.NotContains(t, msg, "secret-project")
			assert.NotContains(t, msg, "request.auth")
		})
	}

	_, err := decodeImportedBudget(json.RawMessage(`{"kind":"Budget","metadata":{"name":"team-a"},"spec":"secret-team"}`))
	var ie *itemError
	require.True(t, errors.As(err, &ie))
	assert.NotContains(t, ie.msg, "secret-team")
}

func TestNewArtifactImportServiceRegistersBudgetImporter(t *testing.T) {
	svc := NewArtifactImportService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, discardLogger())

	imp, ok := svc.importers[kindBudget]
	require.True(t, ok)
	assert.Equal(t, kindBudget, imp.kind())
	for kind, order := range importKindOrder {
		if kind != kindBudget {
			assert.Less(t, order, importKindOrder[kindBudget], "budgets import after %s", kind)
		}
	}
}
