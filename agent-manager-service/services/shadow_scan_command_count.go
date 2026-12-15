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

// The connection tests a connection, and an organization, may run in one
// minute. Each test can take up to shadowConnectionTestTimeout and calls the
// platform.
const (
	sourceTestsPerConnection = 5
	sourceTestsPerOrg        = 20
)

// perMinuteCount counts what was done in the current minute, per connection
// and per organization (takeWithin) or per organization only (takeOrgWithin),
// in this process. Each limit has its own perMinuteCount. The counts start
// again at zero once a minute has passed. The zero value is ready to use.
type perMinuteCount struct {
	mu      sync.Mutex
	started time.Time
	counts  map[string]int
}

// takeWithin counts one use by connectionID in ouID at now. It fails with
// limitErr, counting nothing, when the connection has had perConnection uses
// this minute or the organization perOrg.
func (c *perMinuteCount) takeWithin(
	perConnection, perOrg int, limitErr error, ouID string, connectionID uuid.UUID, now time.Time,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.startMinute(now)
	conn, org := "connection:"+connectionID.String(), "org:"+ouID
	// Each source has its own share, so one source cannot use up another's.
	if c.counts[conn] >= perConnection {
		return limitErr
	}
	// The organization's limit still holds when its sources are deleted and
	// added again, which gives them new IDs.
	if c.counts[org] >= perOrg {
		return limitErr
	}
	c.counts[conn]++
	c.counts[org]++
	return nil
}

// takeOrgWithin counts one use by ouID at now. It fails with limitErr,
// counting nothing, when the organization has had perOrg uses this minute.
func (c *perMinuteCount) takeOrgWithin(perOrg int, limitErr error, ouID string, now time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.startMinute(now)
	org := "org:" + ouID
	if c.counts[org] >= perOrg {
		return limitErr
	}
	c.counts[org]++
	return nil
}

// startMinute starts the counts again once a minute has passed. c.mu must be
// held.
func (c *perMinuteCount) startMinute(now time.Time) {
	if c.counts == nil || !now.Before(c.started.Add(time.Minute)) {
		c.started, c.counts = now, map[string]int{}
	}
}

// scanCommandCount counts the scan commands generated in the current minute.
// The zero value is ready to use.
type scanCommandCount struct{ perMinuteCount }

// take counts one scan command of connectionID in ouID at now. It fails with
// utils.ErrShadowScanCommandLimit, counting nothing, when the connection or
// the organization has generated its scan commands for this minute.
func (c *scanCommandCount) take(ouID string, connectionID uuid.UUID, now time.Time) error {
	return c.takeWithin(scanCommandsPerConnection, scanCommandsPerOrg, utils.ErrShadowScanCommandLimit,
		ouID, connectionID, now)
}

// sourceTestCount counts the connection tests run in the current minute,
// apart from the scan commands. The zero value is ready to use.
type sourceTestCount struct{ perMinuteCount }

// take counts one test of connectionID in ouID at now. It fails with
// utils.ErrShadowSourceTestLimit, counting nothing, when the connection or
// the organization has run its tests for this minute.
func (c *sourceTestCount) take(ouID string, connectionID uuid.UUID, now time.Time) error {
	return c.takeWithin(sourceTestsPerConnection, sourceTestsPerOrg, utils.ErrShadowSourceTestLimit,
		ouID, connectionID, now)
}

// takeOrg counts one test of a connection that is not saved yet, in ouID at
// now: it has no source to count for, so only the organization's limit holds.
// It fails with utils.ErrShadowSourceTestLimit, counting nothing, when the
// organization has run its tests for this minute.
func (c *sourceTestCount) takeOrg(ouID string, now time.Time) error {
	return c.takeOrgWithin(sourceTestsPerOrg, utils.ErrShadowSourceTestLimit, ouID, now)
}
