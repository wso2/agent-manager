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

package services

import (
	"sync"
	"time"
)

const (
	// releaseBasePathMissTTL is how long a release no build produced is remembered: a few drift intervals, so the
	// drift check doesn't list every build of the agent on each pass, while a build that turns up is still found.
	releaseBasePathMissTTL = 15 * time.Minute
	// releaseBasePathCacheLimit bounds the cache; a hosted A2A agent holds one entry per environment.
	releaseBasePathCacheLimit = 4096
)

// releaseBasePathCache holds the base path resolved for a release, keyed by organization and release name. A
// release's image and the parameters of the build that produced it never change, so a found base path is kept until
// evicted; a release no build produced is asked about again after releaseBasePathMissTTL. Errors are never stored.
type releaseBasePathCache struct {
	mu      sync.Mutex
	entries map[string]releaseBasePathEntry
	limit   int
	now     func() time.Time
}

type releaseBasePathEntry struct {
	basePath  string
	found     bool
	checkedAt time.Time
}

func newReleaseBasePathCache(limit int) *releaseBasePathCache {
	return &releaseBasePathCache{entries: map[string]releaseBasePathEntry{}, limit: limit, now: time.Now}
}

// get is the release's base path and whether a build was found for it; cached is false when the release must be
// looked up.
func (c *releaseBasePathCache) get(key string) (basePath string, found, cached bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || (!entry.found && c.expired(entry)) {
		return "", false, false
	}
	return entry.basePath, entry.found, true
}

func (c *releaseBasePathCache) storeFound(key, basePath string) {
	c.store(key, releaseBasePathEntry{basePath: basePath, found: true})
}

// storeMiss remembers that no build produced the release; first is true unless it was already known, so its warning is
// logged once.
func (c *releaseBasePathCache) storeMiss(key string) (first bool) {
	return !c.store(key, releaseBasePathEntry{checkedAt: c.now()})
}

// store sets the release's entry; known is true when it replaced one.
func (c *releaseBasePathCache) store(key string, entry releaseBasePathEntry) (known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, known = c.entries[key]; !known && len(c.entries) >= c.limit {
		c.evict()
	}
	c.entries[key] = entry
	return known
}

// evict makes room for one entry: expired misses first, else any entry, all of which can be looked up again.
func (c *releaseBasePathCache) evict() {
	for key, entry := range c.entries {
		if !entry.found && c.expired(entry) {
			delete(c.entries, key)
		}
	}
	for key := range c.entries {
		if len(c.entries) < c.limit {
			return
		}
		delete(c.entries, key)
	}
}

func (c *releaseBasePathCache) expired(entry releaseBasePathEntry) bool {
	return c.now().Sub(entry.checkedAt) >= releaseBasePathMissTTL
}
