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

package shadowagents

import (
	"context"
	"fmt"
	"sync/atomic"
)

// MaxScanAgents is the most agents one scan keeps, across all its sources.
// Kept agents take about 0.7 to 1.4 KB each, so this is about 30 to 56 MB.
const MaxScanAgents = 40000

// AgentLimit counts the agents a scan keeps. A scan makes one with
// NewAgentLimit and gives each source its own share with ForSource: the
// count is shared, and each share remembers whether its source was refused
// an agent.
type AgentLimit struct {
	left    *atomic.Int64
	reached atomic.Bool
}

// NewAgentLimit returns a limit of n agents.
func NewAgentLimit(n int64) *AgentLimit {
	l := &AgentLimit{left: new(atomic.Int64)}
	l.left.Store(n)
	return l
}

// ForSource returns a share of l for one source.
func (l *AgentLimit) ForSource() *AgentLimit {
	return &AgentLimit{left: l.left}
}

// Reached reports whether this source was refused an agent: some of its
// agents were not kept, so its results are partial.
func (l *AgentLimit) Reached() bool { return l.reached.Load() }

// take takes one agent, or reports false when none is left.
func (l *AgentLimit) take() bool {
	if l.left.Add(-1) >= 0 {
		return true
	}
	l.left.Add(1)
	l.reached.Store(true)
	return false
}

// giveBack returns one agent taken earlier.
func (l *AgentLimit) giveBack() { l.left.Add(1) }

type agentLimitKey struct{}

// WithAgentLimit returns ctx carrying l. Findings made with NewFindingsFor(ctx)
// keep no more agents than l allows.
func WithAgentLimit(ctx context.Context, l *AgentLimit) context.Context {
	return context.WithValue(ctx, agentLimitKey{}, l)
}

// agentLimitOf returns the limit ctx carries, or nil.
func agentLimitOf(ctx context.Context) *AgentLimit {
	l, _ := ctx.Value(agentLimitKey{}).(*AgentLimit)
	return l
}

// MaxReplyObjects is the most JSON objects one reply may hold. A real page
// holds far fewer: 100 agents with hundreds of tools each is under 100,000.
// Decoding this many small objects takes tens of MB.
const MaxReplyObjects = 250000

// ErrTooManyObjects is the error reading a reply returns once it holds more
// than MaxReplyObjects objects.
var ErrTooManyObjects error = tooManyObjects{}

// tooManyObjects is ErrTooManyObjects. The Azure SDK does not retry it
// (NonRetriable), since the same reply would hold as many again.
type tooManyObjects struct{}

func (tooManyObjects) Error() string {
	return fmt.Sprintf("the response holds more than %d items, so it was not read", MaxReplyObjects)
}
func (tooManyObjects) NonRetriable() {}

// objectCounter counts the JSON objects of a reply read in chunks: each {
// outside a string. It remembers whether a chunk ended inside a string.
type objectCounter struct {
	n                 int
	inString, escaped bool
}

func (c *objectCounter) add(b []byte) {
	for _, ch := range b {
		switch {
		case c.escaped:
			c.escaped = false
		case c.inString && ch == '\\':
			c.escaped = true
		case ch == '"':
			c.inString = !c.inString
		case !c.inString && ch == '{':
			c.n++
		}
	}
}
