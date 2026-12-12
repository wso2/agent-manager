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

package app

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// countingScanner records the scanner calls. A scanner that is started polls
// the shadow tables; one that is not never touches them.
type countingScanner struct {
	starts, stops, runs int
	startErr            error
}

func (s *countingScanner) Start(context.Context) error { s.starts++; return s.startErr }
func (s *countingScanner) Stop() error                 { s.stops++; return nil }
func (s *countingScanner) RunOnce(context.Context)     { s.runs++ }

func TestStartShadowAgentScanner_OffStartsNothing(t *testing.T) {
	scanner := &countingScanner{}
	stop, err := startShadowAgentScanner(context.Background(), false, scanner)
	require.NoError(t, err)
	stop()
	assert.Zero(t, scanner.starts, "the scanner must not start while SHADOW_AGENTS_ENABLED is off")
	assert.Zero(t, scanner.stops)
	assert.Zero(t, scanner.runs)
}

func TestStartShadowAgentScanner_OnStartsAndStops(t *testing.T) {
	scanner := &countingScanner{}
	stop, err := startShadowAgentScanner(context.Background(), true, scanner)
	require.NoError(t, err)
	assert.Equal(t, 1, scanner.starts)
	stop()
	assert.Equal(t, 1, scanner.stops)
}

func TestStartShadowAgentScanner_StartErrorIsReturned(t *testing.T) {
	scanner := &countingScanner{startErr: errors.New("boom")}
	_, err := startShadowAgentScanner(context.Background(), true, scanner)
	require.Error(t, err)
}
