// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package services

import (
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// registryRequestsPerOrg is how many Agent Registry requests (the view=registry
// list and agent) an organization may make in one minute. Each one reads the
// Platform API and looks up creators in the identity provider.
const registryRequestsPerOrg = 60

// registryRequestCount counts the Agent Registry requests made in the current
// minute, per organization, in this process. The zero value is ready to use.
type registryRequestCount struct{ perMinuteCount }

// take counts one registry request of ouID at now. It fails with
// utils.ErrAgentRegistryRequestLimit, counting nothing, when the organization
// has made its registry requests for this minute.
func (c *registryRequestCount) take(ouID string, now time.Time) error {
	return c.takeOrgWithin(registryRequestsPerOrg, utils.ErrAgentRegistryRequestLimit, ouID, now)
}
