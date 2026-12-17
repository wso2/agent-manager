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
	"fmt"
	"log/slog"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// PlaneKeys drops an organization's gateway keys after it moved to another observability plane.
type PlaneKeys interface {
	PlaneChanged(ctx context.Context, orgID string) error
}

// OrgGateways lists an organization's gateways.
type OrgGateways interface {
	GetByOrganizationID(ctx context.Context, ouID string) ([]*gwmodels.Gateway, error)
}

// PlaneChangeHandler handles spankeyv1.PlaneChanged: the organization's gateway keys, which the plane it left was
// asked to cancel, are dropped from the list, then each of its gateways is sent where its spans go again through
// publish (PublishTracingChanged), so the amp-api holding its connection sends the new plane's address with a key
// that plane signed, or tracing off with no plane. With keys nil there are no keys to drop; with publish nil no
// gateway is sent anything.
func PlaneChangeHandler(keys PlaneKeys, gateways OrgGateways,
	publish func(ctx context.Context, tx *gorm.DB, gatewayID string) error,
) func(context.Context, modkit.Event, spankeyv1.PlaneChange) error {
	return func(ctx context.Context, e modkit.Event, c spankeyv1.PlaneChange) error {
		org := c.OrgID
		if org == "" {
			org = e.OrgID
		}
		if keys != nil {
			if err := keys.PlaneChanged(ctx, org); err != nil {
				return err
			}
		}
		if publish == nil {
			return nil
		}
		list, err := gateways.GetByOrganizationID(ctx, org)
		if err != nil {
			return fmt.Errorf("listing the organization's gateways: %w", err)
		}
		var errs []error
		for _, gw := range list {
			if gw != nil {
				errs = append(errs, publish(ctx, nil, gw.UUID.String()))
			}
		}
		slog.InfoContext(ctx, "Sending the organization's gateways where their spans go, after it moved to another observability plane",
			"orgId", org, "gateways", len(list))
		return errors.Join(errs...)
	}
}
