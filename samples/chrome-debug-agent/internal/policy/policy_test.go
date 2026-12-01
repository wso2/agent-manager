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

package policy

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/snapshot"
)

// fakeDNS maps host names to addresses. Unknown hosts fail to resolve.
type fakeDNS map[string][]string

func (f fakeDNS) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	ips, ok := f[host]
	if !ok {
		return nil, errors.New("no such host")
	}
	out := make([]netip.Addr, 0, len(ips))
	for _, s := range ips {
		out = append(out, netip.MustParseAddr(s))
	}
	return out, nil
}

var dns = fakeDNS{
	"example.com":          {"93.184.215.14"},
	"app.example.com":      {"93.184.215.15"},
	"evil.test":            {"93.184.215.99"},
	"rebind.example.com":   {"93.184.215.16", "10.0.0.5"}, // one public, one private answer
	"metadata.example.com": {"169.254.169.254"},
	"v6.example.com":       {"::ffff:127.0.0.1"},
}

func TestCheckURL(t *testing.T) {
	ctx := context.Background()
	allowed := []string{"example.com"}
	cases := []struct {
		url  string
		ok   bool
		rule string
	}{
		{"https://example.com/page", true, ""},
		{"https://app.example.com/", true, ""},
		{"about:blank", true, ""},
		{"https://evil.test/", false, "deny-domain-not-allowed"},
		{"https://notexample.com/", false, "deny-domain-not-allowed"},
		{"file:///etc/passwd", false, "hard-scheme"},
		{"chrome://settings", false, "hard-scheme"},
		{"javascript:alert(1)", false, "hard-scheme"},
		{"http://127.0.0.1/", false, "hard-private-ip"},
		{"http://[::1]/", false, "hard-private-ip"},
		{"http://169.254.169.254/latest/meta-data/", false, "hard-private-ip"},
		{"http://10.1.2.3/", false, "hard-private-ip"},
		{"http://100.64.0.1/", false, "hard-private-ip"},
		{"http://2130706433/", false, "hard-numeric-host"},
		{"http://0x7f.0.0.1/", false, "hard-numeric-host"},
		{"http://0177.0.0.1/", false, "hard-numeric-host"},
		{"http://localhost:8080/", false, "hard-private-host"},
		{"http://db.internal/", false, "hard-private-host"},
		{"https://user:pw@example.com/", false, "hard-userinfo"},
		{"https://rebind.example.com/", false, "hard-private-ip"},
		{"https://metadata.example.com/", false, "hard-private-ip"},
		{"https://v6.example.com/", false, "hard-private-ip"},
		{"https://missing.example.com/", false, "hard-dns-failed"},
		{"https://checkout.stripe.com/c/pay", false, "hard-payment-domain"},
	}
	for _, c := range cases {
		v := CheckURL(ctx, dns, allowed, c.url)
		if v.OK != c.ok || (!c.ok && v.RuleID != c.rule) {
			t.Errorf("%s: ok=%v rule=%q, want ok=%v rule=%q", c.url, v.OK, v.RuleID, c.ok, c.rule)
		}
	}

	// "*" allows any public host but keeps every hard denial.
	if v := CheckURL(ctx, dns, []string{"*"}, "https://evil.test/"); !v.OK {
		t.Errorf("wildcard should allow a public host: %+v", v)
	}
	if v := CheckURL(ctx, dns, []string{"*"}, "http://169.254.169.254/"); v.OK {
		t.Error("wildcard must not allow the metadata address")
	}
	// Host names made of hex letters are not numeric IPs.
	if nonCanonicalIPv4("fade.cafe") {
		t.Error("fade.cafe is a host name, not a numeric IP")
	}
}

func TestClassify(t *testing.T) {
	cases := []struct {
		el   snapshot.Element
		want Risk
	}{
		{snapshot.Element{Role: "link", Name: "Docs"}, RiskLow},
		{snapshot.Element{Role: "", Name: "plain text"}, RiskLow},
		{snapshot.Element{Role: "tab", Name: "Network"}, RiskLow},
		{snapshot.Element{Role: "button", Name: "Next"}, RiskMedium},
		{snapshot.Element{Role: "button", Name: "Delete project"}, RiskHigh},
		{snapshot.Element{Role: "link", Name: "Log out"}, RiskHigh},
		{snapshot.Element{Role: "button", Name: "Confirm order"}, RiskHigh},
		{snapshot.Element{Role: "weirdwidget", Name: "x"}, RiskHigh},
	}
	for _, c := range cases {
		if got := Classify(c.el); got != c.want {
			t.Errorf("%+v: got %s, want %s", c.el, got, c.want)
		}
	}
}

func TestDecide(t *testing.T) {
	ctx := context.Background()
	e := &Engine{Allowed: []string{"example.com"}, Resolver: dns}
	btn := func(name string) *snapshot.Element {
		return &snapshot.Element{UID: "1_2", Role: "button", Name: name}
	}
	click := func(el *snapshot.Element) Action {
		a := Action{Tool: "click", Class: ClassInteract, Element: el}
		if el != nil {
			a.Risk = Classify(*el)
		}
		return a
	}
	cases := []struct {
		name string
		mode Mode
		a    Action
		b    Budgets
		want Decision
		rule string
	}{
		{"read always allowed", ModeObserve, Action{Tool: "take_snapshot", Class: ClassRead}, Budgets{}, Allow, "allow-read"},
		{"navigate allowed host", ModeObserve, Action{Tool: "navigate", Class: ClassNavigate, URL: "https://example.com/"}, Budgets{}, Allow, "allow-navigate"},
		{"navigate metadata", ModeAuto, Action{Tool: "navigate", Class: ClassNavigate, URL: "http://169.254.169.254/"}, Budgets{}, Deny, "hard-private-ip"},
		{"observe denies click", ModeObserve, click(btn("Next")), Budgets{}, Deny, "deny-interact-observe"},
		{"ask mode asks for low click", ModeAsk, click(&snapshot.Element{Role: "link", Name: "Docs", URL: "https://example.com/docs"}), Budgets{}, Ask, "ask-interact-ask-mode"},
		{"guarded allows medium", ModeGuarded, click(btn("Next")), Budgets{}, Allow, "allow-low-medium-guarded"},
		{"guarded asks for high", ModeGuarded, click(btn("Delete project")), Budgets{}, Ask, "ask-high-risk-guarded"},
		{"auto allows high", ModeAuto, click(btn("Delete project")), Budgets{}, Allow, "allow-high-risk-auto"},
		{"unknown uid", ModeAuto, click(nil), Budgets{}, Deny, "hard-unknown-element"},
		{"credential field", ModeAuto, click(&snapshot.Element{Role: "textbox", Name: "Password"}), Budgets{}, Deny, "hard-credential-field"},
		{"offsite link", ModeAuto, click(&snapshot.Element{Role: "link", Name: "Docs", URL: "https://evil.test/"}), Budgets{}, Deny, "deny-offsite-click:deny-domain-not-allowed"},
		{"click budget", ModeAuto, click(btn("Next")), Budgets{ClicksExceeded: true}, Deny, "hard-budget-clicks"},
		{"high-risk budget", ModeAuto, click(btn("Delete")), Budgets{HighRiskExceeded: true}, Deny, "hard-budget-high-risk"},
		{"step budget", ModeAuto, Action{Tool: "take_snapshot", Class: ClassRead}, Budgets{StepsExceeded: true}, Deny, "hard-budget-steps"},
		{"typing tool", ModeAuto, Action{Tool: "fill", Class: "type"}, Budgets{}, Deny, "hard-unknown-tool"},
	}
	for _, c := range cases {
		got := e.Decide(ctx, c.mode, c.a, c.b)
		if got.Decision != c.want || got.RuleID != c.rule {
			t.Errorf("%s: got %s/%s, want %s/%s", c.name, got.Decision, got.RuleID, c.want, c.rule)
		}
	}
}

func TestClampNeverLoosens(t *testing.T) {
	if got := Clamp(ModeAsk, ModeAuto); got != ModeAsk {
		t.Errorf("session asked for auto under an ask ceiling, got %s", got)
	}
	if got := Clamp(ModeGuarded, ModeObserve); got != ModeObserve {
		t.Errorf("session may lower the mode, got %s", got)
	}
	if got := Clamp(ModeGuarded, ""); got != ModeGuarded {
		t.Errorf("empty request keeps the ceiling, got %s", got)
	}
}

func TestStrictestWins(t *testing.T) {
	// guarded + high risk matches nothing that allows it, and asks.
	e := &Engine{Allowed: []string{"*"}, Resolver: dns}
	got := e.Decide(context.Background(), ModeGuarded,
		Action{Tool: "click", Class: ClassInteract, Element: &snapshot.Element{Role: "button", Name: "Submit"}, Risk: RiskHigh}, Budgets{})
	if got.Decision != Ask {
		t.Fatalf("got %+v", got)
	}
	if !strings.HasPrefix(got.RuleID, "ask-") {
		t.Fatalf("rule %q", got.RuleID)
	}
}
