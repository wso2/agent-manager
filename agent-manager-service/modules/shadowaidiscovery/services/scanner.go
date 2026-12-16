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

// Package services is Shadow AI Discovery's service layer: platform connections, scans and the agents they found.
// It is main's services/shadow_agent_service.go, ported to the module: a connection's credential is kept in the
// module's secrets (rt.Secrets()), the caller comes from modkit, and the routes record the audit trail.
package services

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/models"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/repositories"
	sa "github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/shadowagents"
)

// Connection outcomes in a scan result.
const (
	shadowConnectionOK = "ok"
)

// toShadowApply converts a connector result into what the repository
// stores, applying the retention rules once more: attributes through the
// allow-list, owner hints minimised, names scrubbed, and only evidence codes
// from the catalog.
func toShadowApply(
	scan *models.ShadowScan, c *models.ShadowConnection, out *sa.Result, startedAt, now time.Time, complete bool, log *slog.Logger,
) repositories.ShadowConnectionApply {
	in := repositories.ShadowConnectionApply{
		OrgID: scan.OrgID, ConnectionID: c.ID, ScanID: scan.ID, ScanStartedAt: startedAt, Complete: complete,
		Attempt: scan.Attempts,
	}
	spec, _ := sa.Provider(c.Provider)
	for _, f := range out.Findings {
		if f == nil || strings.TrimSpace(f.ExternalID) == "" || !validShadowKind(spec.SourceHost, f.Kind) {
			continue
		}
		fi := repositories.ShadowFindingInput{
			Finding: models.ShadowFinding{
				Provider:          c.Provider,
				Kind:              f.Kind,
				ExternalID:        sa.Truncate(f.ExternalID, 1024),
				DisplayName:       optionalText(sa.SanitizeName(firstNonBlank(f.DisplayName, f.ExternalID))),
				Scope:             optionalText(sa.NormaliseScope(c.Provider, c.Config.Organization, f.Scope)),
				State:             optionalText(sa.Truncate(f.State, 64)),
				OwnerHint:         sa.MinimiseOwnerHint(f.OwnerHint),
				Attributes:        sa.SanitizeFindingAttributes(f.Kind, f.Attributes),
				ProviderCreatedAt: f.ProviderCreatedAt,
			},
		}
		for _, sig := range f.Signals {
			d, ok := sa.Def(sig.Code)
			if !ok || d.Provider != c.Provider {
				log.Warn("Dropping evidence unknown to the platform", "provider", c.Provider, "code", sig.Code)
				continue
			}
			fi.Signals = append(fi.Signals, models.ShadowFindingSignal{
				Code:       d.Code,
				Source:     sa.Truncate(firstNonBlank(sig.Source, "scan"), 200),
				Observed:   sanitizeObserved(sig.Observed),
				DetectedAt: now,
			})
		}
		if len(fi.Signals) == 0 {
			// Every finding is an agent a platform listing or the source code
			// scan returned; one without that evidence is not stored.
			continue
		}
		in.Findings = append(in.Findings, fi)
	}
	return in
}

// validShadowKind reports whether a finding kind fits its platform: a source
// repository host finds code agents only, an agent platform lists platform
// agents and runtimes.
func validShadowKind(sourceHost bool, kind string) bool {
	if sourceHost {
		return kind == models.ShadowKindCodeAgent
	}
	return kind == models.ShadowKindPlatformAgent || kind == models.ShadowKindRuntime
}

// sanitizeObserved keeps counts, flags and short labels only.
func sanitizeObserved(in map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range in {
		if len(out) == 20 {
			break
		}
		k = sa.Truncate(k, 64)
		switch x := v.(type) {
		case int, int32, int64, bool:
			out[k] = x
		case float64:
			if f := finiteOrNil(&x); f != nil {
				out[k] = *f
			}
		case float32:
			f64 := float64(x)
			if f := finiteOrNil(&f64); f != nil {
				out[k] = *f
			}
		case string:
			if len(x) <= 64 {
				out[k] = sa.ScrubText(x)
			}
		}
	}
	return out
}

func finiteOrNil(f *float64) *float64 {
	if f == nil || *f != *f || *f > 1e15 || *f < -1e15 {
		return nil
	}
	return f
}

// ---- correlation across connections ----

// correlateShadowOrg recomputes the org's cross-connection relations, after a
// scan or a source code scan publish.
func correlateShadowOrg(ctx context.Context, repo repositories.ShadowAgentRepository, orgID string, now time.Time) error {
	findings, err := repo.ListOrgFindings(ctx, orgID)
	if err != nil {
		return fmt.Errorf("listing findings: %w", err)
	}
	relations, signals := CorrelateShadowFindings(findings, now)
	return repo.ApplyCorrelation(ctx, orgID, relations, signals)
}

// CorrelateShadowFindings computes cross-connection relations and the
// evidence they raise.
func CorrelateShadowFindings(
	findings []models.ShadowFinding, now time.Time,
) (map[uuid.UUID][]models.ShadowFindingRelation, map[uuid.UUID][]models.ShadowFindingSignal) {
	relations := map[uuid.UUID][]models.ShadowFindingRelation{}
	signals := map[uuid.UUID][]models.ShadowFindingSignal{}
	addSignal := func(id uuid.UUID, code string, observed map[string]any) {
		d, _ := sa.Def(code)
		for _, existing := range signals[id] {
			if existing.Code == code {
				return
			}
		}
		signals[id] = append(signals[id], models.ShadowFindingSignal{
			Code: d.Code, Source: repositories.ShadowCorrelationSource, Observed: observed, DetectedAt: now,
		})
	}

	// Foundry external agents: possible duplicates by normalized name.
	byName := map[string][]*models.ShadowFinding{}
	for i := range findings {
		f := &findings[i]
		// Code agents are named after code, not an endpoint, so they are not
		// matched against Foundry external agents.
		if f.Provider == models.ShadowProviderFoundry || f.Kind == models.ShadowKindCodeAgent {
			continue
		}
		if n := normalizeShadowName(deref(f.DisplayName)); n != "" {
			byName[n] = append(byName[n], f)
		}
	}
	for i := range findings {
		f := &findings[i]
		if f.Provider != models.ShadowProviderFoundry {
			continue
		}
		if kind, _ := f.Attributes["agentKind"].(string); kind != "external" {
			continue
		}
		matches := byName[normalizeShadowName(deref(f.DisplayName))]
		for _, m := range matches {
			relations[f.ID] = append(relations[f.ID], models.ShadowFindingRelation{
				FindingID: m.ID.String(), Relation: "possible_duplicate", Reason: "same name; Foundry stores no endpoint for external agents",
			})
			relations[m.ID] = append(relations[m.ID], models.ShadowFindingRelation{
				FindingID: f.ID.String(), Relation: "possible_duplicate", Reason: "registered in Foundry as an external agent with the same name",
			})
		}
		if len(matches) > 0 {
			addSignal(f.ID, sa.SigFoundryPossibleDupOf, map[string]any{"matches": len(matches)})
		}
	}
	return relations, signals
}

// normalizeShadowName lower-cases a name and keeps letters and digits only.
func normalizeShadowName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// firstNonBlank returns the first value that is not empty or only whitespace, or "".
func firstNonBlank(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// optionalText is s, or nil when s is empty: a finding's text that is not set
// is stored as NULL.
func optionalText(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
