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

// MonitorEvaluator is one evaluator of a monitor: its fixed name, which its scores go under, the evaluator, its label,
// its settings and its alert rule.
type MonitorEvaluator struct {
	Name        string         `json:"name"`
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
	names, labels := map[string]int{}, map[string]int{}
	var custom []string
	for i := range evals {
		ev := &evals[i]
		// Trimmed, as a database's unique key may ignore trailing spaces.
		ev.DisplayName = strings.TrimSpace(ev.DisplayName)
		prefix := fmt.Sprintf("evaluators[%d]", i)
		switch {
		case len(ev.Name) > 63 || !monitorNamePattern.MatchString(ev.Name):
			return badRequest(prefix + ": name must be a DNS label: lowercase letters, digits and hyphens, at most 63 characters")
		case ev.Identifier == "" || len(ev.Identifier) > 128:
			return badRequest(prefix + ": identifier must have 1 to 128 characters")
		case !lengthOK(ev.DisplayName, 1, 128):
			return badRequest(prefix + ": displayName must have 1 to 128 characters")
		case ev.AlertBelow != nil && (*ev.AlertBelow <= 0 || *ev.AlertBelow > 1):
			return badRequest(prefix + ": alertBelow must be above 0 and at most 1")
		}
		// Kept as it is stored, so the answer and the next comparison see the same rule.
		ev.AlertBelow = fraction(ppm(ev.AlertBelow))
		if j, dup := names[ev.Name]; dup {
			return badRequest(fmt.Sprintf("%s: name %q is also evaluators[%d]'s", prefix, ev.Name, j))
		}
		names[ev.Name] = i
		if j, dup := labels[ev.DisplayName]; dup {
			return badRequest(fmt.Sprintf("%s: displayName %q is also evaluators[%d]'s", prefix, ev.DisplayName, j))
		}
		labels[ev.DisplayName] = i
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

// keepsEvaluators refuses a change that keeps an evaluator's name but gives it another evaluator: its scores would mix.
func keepsEvaluators(saved, next []MonitorEvaluator) error {
	was := make(map[string]string, len(saved))
	for _, ev := range saved {
		was[ev.Name] = ev.Identifier
	}
	for i, ev := range next {
		if id, ok := was[ev.Name]; ok && id != ev.Identifier {
			return badRequest(fmt.Sprintf("evaluators[%d]: %q is evaluator %q; give a different evaluator a new name", i, ev.Name, id))
		}
	}
	return nil
}

// nameEvaluators names each evaluator sent without a name: the saved one with the same evaluator and display name
// keeps its name, and a new one is named after its evaluator, with -2, -3 ... for another use of it.
func nameEvaluators(saved, next []MonitorEvaluator) {
	used := map[string]bool{}
	for _, ev := range next {
		used[ev.Name] = ev.Name != ""
	}
	taken := map[string]string{}
	for _, ev := range saved {
		taken[ev.Name] = ev.Identifier
	}
	for i := range next {
		ev := &next[i]
		if ev.Name != "" {
			continue
		}
		for _, s := range saved {
			if !used[s.Name] && s.Identifier == ev.Identifier && s.DisplayName == strings.TrimSpace(ev.DisplayName) {
				ev.Name = s.Name
				break
			}
		}
		if ev.Name == "" {
			base := evaluatorSlug(ev.Identifier)
			for n := 1; ev.Name == ""; n++ {
				name := base
				if n > 1 {
					name = fmt.Sprintf("%s-%d", base, n)
				}
				if id, ok := taken[name]; !used[name] && (!ok || id == ev.Identifier) {
					ev.Name = name
				}
			}
		}
		used[ev.Name] = true
	}
}

// evaluatorSlug is an evaluator's identifier as a DNS label: lowercase letters, digits and single hyphens, short
// enough for a suffix.
func evaluatorSlug(identifier string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(identifier) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > 56 {
		s = strings.Trim(s[:56], "-")
	}
	if s == "" {
		return "evaluator"
	}
	return s
}
