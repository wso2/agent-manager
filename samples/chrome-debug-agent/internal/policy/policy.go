// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

// Package policy decides whether a proposed browser action may run.
//
// Evaluation order: hard-coded denials first; then every rule is evaluated
// and the strictest result wins (deny > ask > allow). If no rule matches, the
// result is deny.
package policy

import (
	"context"
	"fmt"
	"strings"

	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/snapshot"
)

// Mode is the permission mode. An environment sets the ceiling; a session can
// only make it stricter.
type Mode string

const (
	ModeObserve Mode = "observe"
	ModeAsk     Mode = "ask"
	ModeGuarded Mode = "guarded"
	ModeAuto    Mode = "auto"
)

// looseness orders modes from strictest to loosest.
var looseness = map[Mode]int{ModeObserve: 0, ModeAsk: 1, ModeGuarded: 2, ModeAuto: 3}

// ParseMode validates a mode name.
func ParseMode(s string) (Mode, error) {
	m := Mode(strings.ToLower(strings.TrimSpace(s)))
	if _, ok := looseness[m]; !ok {
		return "", fmt.Errorf("unknown permission mode %q (want observe, ask, guarded or auto)", s)
	}
	return m, nil
}

// Clamp returns requested if it is no looser than ceiling, otherwise ceiling.
func Clamp(ceiling, requested Mode) Mode {
	if requested == "" || looseness[requested] > looseness[ceiling] {
		return ceiling
	}
	return requested
}

// Decision is the outcome of a policy evaluation.
type Decision string

const (
	Allow Decision = "allow"
	Ask   Decision = "ask"
	Deny  Decision = "deny"
)

var strictness = map[Decision]int{Allow: 0, Ask: 1, Deny: 2}

// Class groups tools by what they can do.
type Class string

const (
	ClassRead     Class = "read"     // observes the page
	ClassNavigate Class = "navigate" // changes which page is shown
	ClassInteract Class = "interact" // acts on an element
	ClassDialog   Class = "dialog"   // answers a JavaScript dialog
)

// Action is a resolved proposal: what the model asked for, plus what the
// harness found out about it.
type Action struct {
	Tool    string
	Class   Class
	URL     string            // target URL for navigation, if any
	Element *snapshot.Element // target element for interaction, if any
	Risk    Risk
	Intent  string
}

// Budgets reports which per-session limits the action would exceed.
type Budgets struct {
	StepsExceeded    bool
	ClicksExceeded   bool
	HighRiskExceeded bool
}

// Result is a policy decision and the rule that produced it.
type Result struct {
	Decision Decision `json:"decision"`
	RuleID   string   `json:"rule_id"`
	Reason   string   `json:"reason"`
	Risk     Risk     `json:"risk,omitempty"`
	Host     string   `json:"host,omitempty"`
}

// Engine evaluates actions for one environment.
type Engine struct {
	Allowed  []string
	Resolver Resolver
}

type rule struct {
	id       string
	decision Decision
	reason   string
	match    func(m Mode, a Action) bool
}

func isInteract(a Action) bool { return a.Class == ClassInteract }

func riskIs(rs ...Risk) func(Mode, Action) bool {
	return func(_ Mode, a Action) bool {
		if !isInteract(a) {
			return false
		}
		for _, r := range rs {
			if a.Risk == r {
				return true
			}
		}
		return false
	}
}

func and(fs ...func(Mode, Action) bool) func(Mode, Action) bool {
	return func(m Mode, a Action) bool {
		for _, f := range fs {
			if !f(m, a) {
				return false
			}
		}
		return true
	}
}

func modeIn(ms ...Mode) func(Mode, Action) bool {
	return func(m Mode, _ Action) bool {
		for _, x := range ms {
			if m == x {
				return true
			}
		}
		return false
	}
}

// rules implement the permission-mode table in the README. Order does not
// matter: the strictest matching decision wins.
var rules = []rule{
	{"allow-read", Allow, "reading the page is allowed in every mode",
		func(_ Mode, a Action) bool { return a.Class == ClassRead }},
	{"allow-navigate", Allow, "navigation to an allowed URL",
		func(_ Mode, a Action) bool { return a.Class == ClassNavigate }},

	{"deny-interact-observe", Deny, "observe mode does not allow clicking",
		and(modeIn(ModeObserve), func(_ Mode, a Action) bool { return a.Class == ClassInteract || a.Class == ClassDialog })},

	{"ask-interact-ask-mode", Ask, "ask mode needs approval for every click",
		and(modeIn(ModeAsk), func(_ Mode, a Action) bool { return a.Class == ClassInteract || a.Class == ClassDialog })},

	{"allow-low-medium-guarded", Allow, "guarded mode allows low and medium risk clicks",
		and(modeIn(ModeGuarded, ModeAuto), riskIs(RiskLow, RiskMedium))},
	{"allow-dialog-guarded", Allow, "guarded mode may accept or dismiss a dialog",
		and(modeIn(ModeGuarded, ModeAuto), func(_ Mode, a Action) bool { return a.Class == ClassDialog })},
	{"ask-high-risk-guarded", Ask, "high-risk clicks need approval",
		and(modeIn(ModeGuarded), riskIs(RiskHigh))},
	{"allow-high-risk-auto", Allow, "auto mode allows high-risk clicks inside the allowlist",
		and(modeIn(ModeAuto), riskIs(RiskHigh))},
}

// Decide evaluates a.
func (e *Engine) Decide(ctx context.Context, mode Mode, a Action, b Budgets) Result {
	// Hard-coded denials. Not configurable.
	if b.StepsExceeded {
		return Result{Decision: Deny, RuleID: "hard-budget-steps", Reason: "the step budget is used up"}
	}
	switch a.Class {
	case ClassRead, ClassNavigate, ClassInteract, ClassDialog:
	default:
		return Result{Decision: Deny, RuleID: "hard-unknown-tool", Reason: fmt.Sprintf("tool %q is not available", a.Tool)}
	}

	var host string
	if a.URL != "" {
		v := CheckURL(ctx, e.Resolver, e.Allowed, a.URL)
		if !v.OK {
			return Result{Decision: Deny, RuleID: v.RuleID, Reason: v.Reason}
		}
		host = v.Host
	}

	if a.Class == ClassInteract {
		if a.Element == nil {
			return Result{Decision: Deny, RuleID: "hard-unknown-element",
				Reason: "the uid is not in the latest snapshot; take a snapshot first"}
		}
		if IsCredentialField(*a.Element) {
			return Result{Decision: Deny, RuleID: "hard-credential-field", Reason: "credential and payment fields are never touched"}
		}
		if a.Element.URL != "" && a.Element.Role == "link" {
			v := CheckURL(ctx, e.Resolver, e.Allowed, a.Element.URL)
			if !v.OK {
				return Result{Decision: Deny, RuleID: "deny-offsite-click:" + v.RuleID,
					Reason: "the link leads somewhere the agent may not go: " + v.Reason, Risk: a.Risk}
			}
		}
		if b.ClicksExceeded {
			return Result{Decision: Deny, RuleID: "hard-budget-clicks", Reason: "the click budget is used up", Risk: a.Risk}
		}
		if a.Risk == RiskHigh && b.HighRiskExceeded {
			return Result{Decision: Deny, RuleID: "hard-budget-high-risk", Reason: "the high-risk action budget is used up", Risk: a.Risk}
		}
	}

	best := Result{Decision: Deny, RuleID: "default-deny", Reason: "no rule allows this action"}
	matched := false
	for _, r := range rules {
		if !r.match(mode, a) {
			continue
		}
		if !matched || strictness[r.decision] > strictness[best.Decision] {
			best = Result{Decision: r.decision, RuleID: r.id, Reason: r.reason}
			matched = true
		}
	}
	best.Risk = a.Risk
	best.Host = host
	return best
}
