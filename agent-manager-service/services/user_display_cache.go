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

	"golang.org/x/sync/singleflight"
)

const (
	// userDisplayCacheTTL is how long a looked-up user name is reused. A renamed
	// user may show the old name for this long.
	userDisplayCacheTTL = 5 * time.Minute
	// userDisplayCacheMaxEntries bounds the cache. When it is full, expired
	// entries are dropped; if it is still full, a new name is not kept.
	userDisplayCacheMaxEntries = 10000
	// userDisplayLookupTimeout bounds one lookup of a user in the identity
	// provider. The lookup does not end with the request that started it.
	userDisplayLookupTimeout = 10 * time.Second
)

// userDisplayKey keys a cached name by organization and user, so nothing is
// shared across organizations.
type userDisplayKey struct {
	ouID   string
	userID string
}

type cachedUserDisplay struct {
	display string
	expires time.Time
}

// userDisplayCache keeps the names of agent creators looked up in the identity
// provider, in this process, so repeated Agent Registry requests do not look up
// the same user each time. Only successful lookups are kept. Concurrent
// lookups of the same user make one call. The zero value is ready to use.
type userDisplayCache struct {
	mu      sync.Mutex
	entries map[userDisplayKey]cachedUserDisplay
	calls   singleflight.Group
	// now returns the current time. Nil means time.Now; tests set it.
	now func() time.Time
	// maxEntries overrides userDisplayCacheMaxEntries when above zero; tests set it.
	maxEntries int
}

// get returns the cached name of userID in ouID, or calls lookup and keeps its
// result when ok is true. A failed lookup is not kept, so the next request
// tries again.
func (c *userDisplayCache) get(ouID, userID string, lookup func() (display string, ok bool)) string {
	key := userDisplayKey{ouID: ouID, userID: userID}
	if display, ok := c.cached(key); ok {
		return display
	}
	// The NUL byte cannot appear in either ID, so the key is unambiguous.
	v, _, _ := c.calls.Do(ouID+"\x00"+userID, func() (any, error) {
		// Another call may have kept the name while this one waited.
		if display, ok := c.cached(key); ok {
			return display, nil
		}
		display, ok := lookup()
		if ok {
			c.store(key, display)
		}
		return display, nil
	})
	display, _ := v.(string)
	return display
}

func (c *userDisplayCache) cached(key userDisplayKey) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || !c.timeNow().Before(entry.expires) {
		return "", false
	}
	return entry.display, true
}

func (c *userDisplayCache) store(key userDisplayKey, display string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.timeNow()
	if c.entries == nil {
		c.entries = make(map[userDisplayKey]cachedUserDisplay)
	}
	limit := c.maxEntries
	if limit <= 0 {
		limit = userDisplayCacheMaxEntries
	}
	if _, exists := c.entries[key]; !exists && len(c.entries) >= limit {
		for k, entry := range c.entries {
			if !now.Before(entry.expires) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= limit {
			return
		}
	}
	c.entries[key] = cachedUserDisplay{display: display, expires: now.Add(userDisplayCacheTTL)}
}

func (c *userDisplayCache) timeNow() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}
