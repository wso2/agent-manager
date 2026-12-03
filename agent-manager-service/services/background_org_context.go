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
	"context"
	"sync"
)

// BackgroundOrgContext derives the context of background work done for one organization,
// such as fetching an A2A agent's card. A request names its organization through its token;
// background work has no token, so a deployment whose OpenChoreo API attributes every call
// to an organization supplies a BackgroundOrgContext that names it.
//
// It must derive the returned context from ctx: ctx carries the batch's lease deadline and the
// deployment's background markers, which a fresh context would drop. A nil return leaves ctx as it is.
type BackgroundOrgContext func(ctx context.Context, ouID string) context.Context

// backgroundOrgContextSetting is the process-wide choice made once at startup, as with
// SetOrgClientAuthProviderFactory: reading it per call keeps wire's construction order out of
// the picture.
var backgroundOrgContextSetting struct {
	mu sync.RWMutex
	fn BackgroundOrgContext
}

// SetBackgroundOrgContext chooses how background work names its organization.
// nil restores the default, which leaves the context unchanged.
func SetBackgroundOrgContext(fn BackgroundOrgContext) {
	backgroundOrgContextSetting.mu.Lock()
	defer backgroundOrgContextSetting.mu.Unlock()
	backgroundOrgContextSetting.fn = fn
}

func backgroundOrgContext(ctx context.Context, ouID string) context.Context {
	backgroundOrgContextSetting.mu.RLock()
	fn := backgroundOrgContextSetting.fn
	backgroundOrgContextSetting.mu.RUnlock()

	if fn == nil {
		return ctx
	}
	if derived := fn(ctx, ouID); derived != nil {
		return derived
	}
	return ctx
}
