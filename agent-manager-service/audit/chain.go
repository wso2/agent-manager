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

package audit

import (
	"context"

	"github.com/google/uuid"
)

type chainKey struct{}

// StartChain returns ctx carrying a new chain ID. Every record written from
// that context, and from work it starts, carries the same chainId, so one
// operation's records (the route's own, a key it issued, the build it
// triggered, the restart it caused) can be shown together.
//
// The ID is generated here, never taken from the request, so a caller cannot
// put their records into someone else's chain. correlationId is different: it
// comes from the caller's x-correlation-id header when one is sent.
func StartChain(ctx context.Context) context.Context {
	return context.WithValue(ctx, chainKey{}, uuid.NewString())
}

// ContinueChain returns ctx carrying chainID, for work that runs later outside
// the request that started it, such as a reconciler retry. A context already in
// a chain keeps it, and an empty chainID leaves ctx as it is.
func ContinueChain(ctx context.Context, chainID string) context.Context {
	if chainID == "" || ChainID(ctx) != "" {
		return ctx
	}
	return context.WithValue(ctx, chainKey{}, chainID)
}

// ChainID returns the chain ID on ctx, or "" when there is none.
func ChainID(ctx context.Context) string {
	id, _ := ctx.Value(chainKey{}).(string)
	return id
}
