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

package subscriptionplan

import (
	"errors"
	"fmt"
	"regexp"
	"unicode/utf8"

	"github.com/wso2/agent-manager/acp/modkit"
)

// Plan statuses. Only an ACTIVE plan that isn't deprecated can be offered or subscribed to.
const (
	StatusActive   = "ACTIVE"
	StatusInactive = "INACTIVE"
)

// OriginControlPlane is the origin of a plan made here. A plan copied in from a developer portal has the portal's
// name as its origin (the AI Hub's webhook_source_name setting).
const OriginControlPlane = "ai-control-plane"

// Limits on a plan's fields.
const (
	MaxHandleChars      = 40
	MaxDescriptionChars = 1023
)

// HandlePattern keeps a handle safe in a URL path.
var HandlePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// Errors a plan operation reports. A ValidationError is a 400.
var (
	ErrNotFound = errors.New("the specified subscription plan could not be found")
	ErrExists   = errors.New("a subscription plan with this name already exists")
	// ErrDeprecated refuses changing a deprecated plan, offering it or subscribing to it.
	ErrDeprecated = modkit.ErrSubscriptionPlanDeprecated
	// ErrOriginConflict refuses a plan created at a developer portal with the handle of a plan made elsewhere.
	ErrOriginConflict = modkit.ErrSubscriptionPlanOriginConflict
	// ErrStaleEvent refuses a change made at the plan's source before the plan's last change there:
	// applying it would bring back an older state.
	ErrStaleEvent = errors.New("the change is older than the plan's last change at its source")
)

// InUseError refuses changing a plan's name, conditions or expiry while subscriptions use it or a developer portal
// listing offers it.
type InUseError struct{ msg string }

func (e *InUseError) Error() string { return e.msg }

// DeleteInUse is the InUseError refusing to delete the plan named name while something uses it.
func DeleteInUse(name string) error {
	return &InUseError{msg: fmt.Sprintf("The plan %s is in use and can't be deleted. Deprecate it instead.", name)}
}

// DeleteUnverifiable is the InUseError refusing to delete the plan named name while what uses it can't be counted
// (the module that keeps the subscriptions and listings, or the MCP proxies, is off).
func DeleteUnverifiable(name string) error {
	return &InUseError{msg: fmt.Sprintf("The plan %s can't be deleted while its subscriptions, developer portal listings and MCP proxy offers can't be checked. Deprecate it instead.", name)}
}

// EditInUse is the InUseError for the plan named name.
func EditInUse(name string) error {
	return &InUseError{msg: fmt.Sprintf("The plan %s has subscriptions. To change its name, conditions or expiry, create a new plan.", name)}
}

// EditListed is the InUseError for the plan named name that a developer portal listing, a draft or a published one,
// offers.
func EditListed(name string) error {
	return &InUseError{msg: fmt.Sprintf("The plan %s is offered on a developer portal, in a draft or a published listing. To change its name, conditions or expiry, create a new plan.", name)}
}

// EditRefused is the InUseError with the reason a module gave for keeping a plan's name, conditions and expiry.
func EditRefused(reason string) error { return &InUseError{msg: reason} }

// CheckDescription refuses a description longer than MaxDescriptionChars.
func CheckDescription(description string) error {
	if utf8.RuneCountInString(description) > MaxDescriptionChars {
		return Invalid("description must be at most %d characters", MaxDescriptionChars)
	}
	return nil
}
