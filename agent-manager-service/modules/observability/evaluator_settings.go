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
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/catalog"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// maxMonitorEvaluators caps the evaluators of one monitor.
const maxMonitorEvaluators = 50

// MonitorEvaluator is one evaluator of a monitor, with the name its scores go under, its settings and its alert rule.
type MonitorEvaluator struct {
	Identifier  string         `json:"identifier"`
	DisplayName string         `json:"displayName"`
	Config      map[string]any `json:"config"`
	// AlertBelow is the rule: a run whose mean score is under it alerts. Nil is no rule.
	AlertBelow *float64 `json:"alertBelow,omitempty"`
}

// checkMonitorEvaluators checks a monitor's evaluators, fills in default settings, and locks the custom ones for the rest of tx.
func checkMonitorEvaluators(tx *gorm.DB, orgID string, evals []MonitorEvaluator) error {
	if len(evals) == 0 || len(evals) > maxMonitorEvaluators {
		return badRequest(fmt.Sprintf("a monitor needs 1 to %d evaluators", maxMonitorEvaluators))
	}
	names := map[string]int{}
	var custom []string
	for i := range evals {
		ev := &evals[i]
		// Trimmed, as a database's unique key may ignore trailing spaces.
		ev.DisplayName = strings.TrimSpace(ev.DisplayName)
		prefix := fmt.Sprintf("evaluators[%d]", i)
		switch {
		case ev.Identifier == "" || len(ev.Identifier) > 128:
			return badRequest(prefix + ": identifier must have 1 to 128 characters")
		case !lengthOK(ev.DisplayName, 1, 128):
			return badRequest(prefix + ": displayName must have 1 to 128 characters")
		case ev.AlertBelow != nil && (*ev.AlertBelow <= 0 || *ev.AlertBelow > 1):
			return badRequest(prefix + ": alertBelow must be above 0 and at most 1")
		}
		// Kept as it is stored, so the answer and the next comparison see the same rule.
		ev.AlertBelow = fraction(ppm(ev.AlertBelow))
		if j, dup := names[ev.DisplayName]; dup {
			return badRequest(fmt.Sprintf("%s: displayName %q is also evaluators[%d]'s", prefix, ev.DisplayName, j))
		}
		names[ev.DisplayName] = i
		if catalog.Get(ev.Identifier) == nil && !slices.Contains(custom, ev.Identifier) {
			custom = append(custom, ev.Identifier)
		}
	}
	schemas := map[string][]catalog.ConfigParam{}
	if len(custom) > 0 {
		if _, err := dbx.LockRows(tx, evaluatorsTable, "updated_at", "org_id = ? AND identifier IN ?", orgID, custom); err != nil {
			return err
		}
		var rows []evaluatorRow
		if err := tx.Select("identifier", "kind", "config_schema").
			Where("org_id = ? AND identifier IN ?", orgID, custom).Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			schemas[row.Identifier] = effectiveSchema(row.Kind, row.ConfigSchema)
		}
	}
	for i := range evals {
		ev := &evals[i]
		prefix := fmt.Sprintf("evaluators[%d]", i)
		schema, ok := schemas[ev.Identifier]
		if b := catalog.Get(ev.Identifier); b != nil {
			schema, ok = b.ConfigSchema, true
		}
		if !ok {
			return badRequest(fmt.Sprintf("%s: no evaluator %q", prefix, ev.Identifier))
		}
		if err := applySettings(prefix, ev, schema); err != nil {
			return err
		}
	}
	return nil
}

// applySettings checks an evaluator's settings against its schema and fills in defaults.
func applySettings(prefix string, ev *MonitorEvaluator, schema []catalog.ConfigParam) error {
	byKey := map[string]catalog.ConfigParam{}
	for _, p := range schema {
		byKey[p.Key] = p
	}
	if ev.Config == nil {
		ev.Config = map[string]any{}
	}
	for key := range ev.Config {
		if _, ok := byKey[key]; !ok {
			return badRequest(fmt.Sprintf("%s: %q is not a setting of evaluator %q", prefix, key, ev.Identifier))
		}
	}
	for _, p := range schema {
		if _, set := ev.Config[p.Key]; set {
			continue
		}
		if p.Default == nil {
			if p.Required {
				return badRequest(fmt.Sprintf("%s: setting %q of evaluator %q is required", prefix, p.Key, ev.Identifier))
			}
			continue
		}
		ev.Config[p.Key] = p.Default
	}
	for key, value := range ev.Config {
		if err := checkSetting(byKey[key], value); err != nil {
			return badRequest(fmt.Sprintf("%s: setting %q %s", prefix, key, err))
		}
	}
	return nil
}

// checkSetting checks one value against its setting's type, choices and bounds; the error completes "setting X ...".
func checkSetting(p catalog.ConfigParam, value any) error {
	switch p.Type {
	case "string", "enum":
		s, ok := value.(string)
		if !ok {
			return badRequest("must be a string")
		}
		if (p.Type == "enum" || len(p.EnumValues) > 0) && !slices.Contains(p.EnumValues, s) {
			return badRequest(fmt.Sprintf("must be one of %v", p.EnumValues))
		}
	case "integer", "float":
		n, ok := value.(float64)
		if !ok {
			return badRequest("must be a number")
		}
		if p.Type == "integer" && n != float64(int64(n)) {
			return badRequest("must be an integer")
		}
		if p.Min != nil && n < *p.Min {
			return badRequest(fmt.Sprintf("must be at least %v", *p.Min))
		}
		if p.Max != nil && n > *p.Max {
			return badRequest(fmt.Sprintf("must be at most %v", *p.Max))
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return badRequest("must be true or false")
		}
	case "array":
		if _, ok := value.([]any); !ok {
			return badRequest("must be an array")
		}
	}
	return nil
}
