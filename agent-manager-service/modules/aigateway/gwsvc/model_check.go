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

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/modelv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
)

// ModelChecker is the module's modelv1.Checker: the core asks it before it saves a Model or model endpoint change,
// and a refusal answers the update 409 with its code.
type ModelChecker struct {
	svc *ModelGatewayService
}

// NewModelChecker returns the checker over the Model gateway service.
func NewModelChecker(svc *ModelGatewayService) *ModelChecker { return &ModelChecker{svc: svc} }

var _ modelv1.Checker = (*ModelChecker)(nil)

// CheckModelUpdate refuses a Model change the gateways it is placed on cannot serve.
func (c *ModelChecker) CheckModelUpdate(ctx context.Context, orgID string, before, after modkit.Model, opts modelv1.Options) error {
	return refusal(c.svc.CheckModelUpdate(ctx, orgID, before, after, opts.Force))
}

// CheckModelEndpointUpdate refuses an endpoint change that would stop it serving the Models that name it.
func (c *ModelChecker) CheckModelEndpointUpdate(ctx context.Context, orgID string, before, after modkit.ModelEndpoint, opts modelv1.Options) error {
	return refusal(c.svc.CheckModelEndpointUpdate(ctx, orgID, before, after, opts.Force))
}

// refusal is err as the core answers it: a gateway rule a change breaks is a modelv1.Refusal; anything else is
// returned as it is.
func refusal(err error) error {
	if err == nil {
		return nil
	}
	var models *gwerr.EndpointModelsError
	var bound *gwerr.BoundAgentsError
	var missing *gwerr.PrerequisiteError
	switch {
	case errors.As(err, &models):
		code := "MODEL_ENDPOINT_IN_USE"
		if errors.Is(err, gwerr.ErrModelEndpointUnservable) {
			code = "MODEL_ENDPOINT_UNSERVABLE"
		}
		return &modelv1.Refusal{Code: code, Message: err.Error(), Data: map[string]any{"models": models.Models}}
	case errors.As(err, &bound):
		code := "MODEL_IN_USE"
		if errors.Is(err, gwerr.ErrModelEndpointInUse) {
			code = "MODEL_ENDPOINT_IN_USE"
		}
		return &modelv1.Refusal{Code: code, Message: err.Error(), Data: map[string]any{"affectedBindings": bound.Uses}}
	case errors.As(err, &missing):
		return &modelv1.Refusal{Code: "PREREQUISITE_NOT_DEPLOYED", Message: err.Error(), Data: missing.Data()}
	case errors.Is(err, gwerr.ErrModelNotOnGateway):
		return &modelv1.Refusal{Code: "PREREQUISITE_NOT_DEPLOYED", Message: err.Error()}
	case errors.Is(err, gwerr.ErrModelProviderRouteClosed):
		return &modelv1.Refusal{Code: "PROVIDER_ROUTE_CLOSED", Message: err.Error()}
	}
	return err
}
