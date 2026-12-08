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
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// The scan commands a connection, and an organization, may generate in one
// minute.
const (
	scanCommandsPerConnection = 5
	scanCommandsPerOrg        = 20
)

// scanCommandCount counts the scan commands generated in the current minute,
// per connection and per organization, in this process. The counts start
// again at zero once a minute has passed. The zero value is ready to use.
type scanCommandCount struct {
	mu      sync.Mutex
	started time.Time
	counts  map[string]int
}

// take counts one scan command of connectionID in ouID at now. It fails with
// utils.ErrShadowScanCommandLimit, counting nothing, when the connection or
// the organization has generated its scan commands for this minute.
func (c *scanCommandCount) take(ouID string, connectionID uuid.UUID, now time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	// A new minute starts the counts again.
	if c.counts == nil || !now.Before(c.started.Add(time.Minute)) {
		c.started, c.counts = now, map[string]int{}
	}
	conn, org := "connection:"+connectionID.String(), "org:"+ouID
	// Each source has its own share, so one source cannot use up another's.
	if c.counts[conn] >= scanCommandsPerConnection {
		return utils.ErrShadowScanCommandLimit
	}
	// The organization's limit still holds when its sources are deleted and
	// added again, which gives them new IDs.
	if c.counts[org] >= scanCommandsPerOrg {
		return utils.ErrShadowScanCommandLimit
	}
	c.counts[conn]++
	c.counts[org]++
	return nil
}
