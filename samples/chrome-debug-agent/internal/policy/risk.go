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
	"regexp"
	"strings"

	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/snapshot"
)

// Risk is how much a click could change.
type Risk string

const (
	RiskNone   Risk = "none"
	RiskLow    Risk = "low"
	RiskMedium Risk = "medium"
	RiskHigh   Risk = "high"
)

var (
	highWords = regexp.MustCompile(`(?i)\b(delete|remove|erase|destroy|pay|buy|purchase|order|checkout|send|submit|confirm|transfer|publish|deploy|logout|log out|sign out|unsubscribe|cancel subscription|close account)\b`)
	// Credential and payment fields are denied outright, never just "high".
	credentialWords = regexp.MustCompile(`(?i)\b(password|passcode|passphrase|one-time code|otp|card number|credit card|debit card|cvv|cvc|security code|iban|sort code|routing number)\b`)
)

var lowRoles = map[string]bool{
	"link": true, "tab": true, "treeitem": true, "heading": true, "img": true, "image": true,
	"paragraph": true, "listitem": true, "cell": true, "row": true, "rowheader": true,
	"columnheader": true, "StaticText": true, "generic": true, "summary": true, "DisclosureTriangle": true,
}

var mediumRoles = map[string]bool{
	"button": true, "checkbox": true, "switch": true, "radio": true, "menuitem": true,
	"menuitemcheckbox": true, "menuitemradio": true, "option": true, "combobox": true,
	"slider": true, "spinbutton": true, "textbox": true, "searchbox": true, "listbox": true,
}

// IsCredentialField reports whether an element looks like a credential or
// payment input. Such elements are never interacted with.
func IsCredentialField(el snapshot.Element) bool {
	return credentialWords.MatchString(el.Name)
}

// Classify estimates how risky clicking el is.
//
// The element's role and name come from the page, which is untrusted: a page
// can label a destructive button "Next". Classification is therefore a signal
// that decides when to ask a person, not a security boundary. The boundary is
// the empty browser profile, the absence of typing, the domain allowlist and
// the budgets.
func Classify(el snapshot.Element) Risk {
	name := strings.TrimSpace(el.Name)
	if highWords.MatchString(name) {
		return RiskHigh
	}
	switch {
	case el.Role == "":
		return RiskLow // a plain text node
	case lowRoles[el.Role]:
		return RiskLow
	case mediumRoles[el.Role]:
		return RiskMedium
	default:
		// Unknown roles are treated as risky rather than harmless.
		return RiskHigh
	}
}
