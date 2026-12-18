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

// Package modelv1 is the "model.gateway-check/v1" capability (Check), provided by the module that serves Models
// on gateways (ai-gateway). The core owns Models and model endpoints; before it saves an update of one, it asks
// the provider whether the change still works where the resource is served, so a change that would break a
// deployment is refused up front instead of failing on the gateway afterwards. With no provider on, the core
// saves the change unasked: nothing serves Models then.
package modelv1

import (
	"context"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// Check is the capability of the module that serves Models on gateways.
var Check = modkit.Cap[Checker]("model.gateway-check/v1")

// Checker is asked before an update is saved. It reads only, outside the core's transaction. A nil error lets
// the update go ahead; a *Refusal refuses it with its code; any other error fails the request.
type Checker interface {
	// CheckModelUpdate is asked before a Model changes from before to after.
	CheckModelUpdate(ctx context.Context, orgID string, before, after modkit.Model, opts Options) error
	// CheckModelEndpointUpdate is asked before a model endpoint changes from before to after.
	CheckModelEndpointUpdate(ctx context.Context, orgID string, before, after modkit.ModelEndpoint, opts Options) error
}

// Options are the caller's choices that a check honours.
type Options struct {
	// Force applies a change that a check would refuse only because it changes what bound consumers call.
	Force bool
}

// Refusal refuses an update with a 409: Code is the error code the API answers, Message says why, and Data,
// when set, goes in the response's additionalData.
type Refusal struct {
	Code    string
	Message string
	Data    any
}

func (r *Refusal) Error() string { return r.Message }
