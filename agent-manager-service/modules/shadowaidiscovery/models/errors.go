// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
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

package models

import "errors"

// The errors of Shadow AI Discovery. On main they are in the core's
// utils/errors.go; a module cannot import the core, so they live here.
var (
	// ErrInvalidInput is a request the caller must change: the message after
	// it says what is wrong. Maps to 400.
	ErrInvalidInput                 = errors.New("invalid input")
	ErrShadowConnectionNotFound     = errors.New("shadow agent discovery connection not found")
	ErrShadowConnectionNameTaken    = errors.New("a connection with this name already exists")
	ErrShadowScanNotFound           = errors.New("shadow agent discovery scan not found")
	ErrShadowScanInProgress         = errors.New("a scan is already queued or running for this organization")
	ErrShadowNoConnections          = errors.New("no platform connection to scan")
	ErrShadowFindingNotFound        = errors.New("shadow agent finding not found")
	ErrShadowScanCommandUnavailable = errors.New("source code scans are not set up on this server")
	ErrShadowAlreadyOnboarded       = errors.New("the agent is already onboarded")
	// ErrAgentNotFound is an onboarding that names an agent the project does
	// not have, or one deleted meanwhile. Maps to 404.
	ErrAgentNotFound = errors.New("the agent was not found in the project")
	// ErrShadowScanNotPending is a publish to, or a cancel of, a source code
	// scan that is no longer waiting for results: it was published already,
	// cancelled, or it expired (before pending scans stopped expiring).
	ErrShadowScanNotPending = errors.New("the scan is not waiting for results")
	// ErrShadowScanFinished is a cancel of a scan that has already finished:
	// it succeeded, was partial, or failed.
	ErrShadowScanFinished = errors.New("the scan has already finished")
	// ErrShadowScanActive is a delete of a scan that is pending, queued or
	// running: it must be cancelled first.
	ErrShadowScanActive = errors.New("the scan is still pending, queued or running; cancel it before deleting it")
	// ErrShadowScanNotRunning is a cloud scan's connection result saved after
	// the scan stopped running: the user cancelled it, or another worker took
	// it over.
	ErrShadowScanNotRunning = errors.New("the scan is no longer running")
	// ErrShadowScanTokenExpired is a publish with a scan token to a scan
	// created longer ago than a scan token lives: its own token has expired,
	// so its results file must be uploaded from the console.
	ErrShadowScanTokenExpired = errors.New(
		"the scan token of this scan has expired; upload the results file from the console")
	// ErrShadowScanSuperseded is a publish to a source code scan after a
	// newer scan of the same connection published its results.
	ErrShadowScanSuperseded = errors.New("a newer scan of this platform has already published results")
	// ErrShadowScanTokenNotForScan is a publish with a scan token that was
	// not issued for the scan it publishes to. Maps to 403.
	ErrShadowScanTokenNotForScan = errors.New("the scan token was not issued for this scan")
)
