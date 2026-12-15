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
	"fmt"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// shadowUploadCount counts the uploads of one kind made in the current hour,
// per organization, in this process. Make it with newShadowUploadCount.
type shadowUploadCount struct{ windowCount }

// newShadowUploadCount returns an hourly upload count.
func newShadowUploadCount() *shadowUploadCount {
	return &shadowUploadCount{windowCount{window: time.Hour}}
}

// take counts one upload of ouID at now. It fails with a
// *utils.ShadowLimitError for limitErr, counting nothing, when the
// organization has made perOrg uploads this hour; its message names the
// limit, what was uploaded, and when to try again.
func (c *shadowUploadCount) take(perOrg int, what string, limitErr error, ouID string, now time.Time) error {
	ends, ok := c.takeOrg(perOrg, ouID, now)
	if ok {
		return nil
	}
	// Rounded up to the minute, so a retry at that time is not refused.
	retry := ends.UTC().Add(time.Minute - time.Nanosecond).Truncate(time.Minute)
	return &utils.ShadowLimitError{Sentinel: limitErr, Message: fmt.Sprintf(
		"This organization uploaded %d %s in the last hour, the most it can. Try again after %s.",
		perOrg, what, retry.Format("15:04 UTC")), RetryAfter: ends.Sub(now)}
}

// CountInventoryUpload counts one inventory file upload of ouID, before its
// file is read.
func (s *shadowAgentService) CountInventoryUpload(ouID string) error {
	perOrg := max(config.GetConfig().ShadowAgentsInventoryUploadsPerHour, 1)
	return s.inventoryUploads.take(perOrg, "inventory files", utils.ErrShadowInventoryUploadLimit, ouID, s.now())
}

// CountResultUpload counts one source code scan results upload from the
// console, or one publish or part with a scan token, of ouID, before its body
// is read. Both share one count.
func (s *shadowAgentService) CountResultUpload(ouID string) error {
	perOrg := max(config.GetConfig().ShadowAgentsResultUploadsPerHour, 1)
	return s.resultUploads.take(perOrg, "scan results", utils.ErrShadowResultUploadLimit, ouID, s.now())
}
