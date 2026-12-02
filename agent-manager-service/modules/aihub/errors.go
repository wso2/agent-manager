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

package aihub

import "errors"

// The module's errors. General ones (invalid input, a conflicting write) are
// httpx's.
var (
	// ErrPortalNotFound means the organization has no API portal with that handle (404).
	ErrPortalNotFound = errors.New("API portal not found")
	// ErrPortalHandleTaken means the organization already has an API portal with that handle (409).
	ErrPortalHandleTaken = errors.New("an API portal with this handle already exists")
	// ErrPortalURLTaken means the organization already has a registration for the portal at that URL (409):
	// registering one portal twice would have the two compete for the same listings.
	ErrPortalURLTaken = errors.New("this API portal is already registered in the organization")
	// ErrPortalNotActive means a portal is still being provisioned or failed to be (409).
	ErrPortalNotActive = errors.New("the API portal is not active")
	// ErrPortalUnavailable means the portal could not be reached, or refused the shared key (503).
	ErrPortalUnavailable = errors.New("the API portal is unavailable")
)

// Machine-readable error codes of the module's responses.
const (
	CodePortalNotFound    = "API_PORTAL_NOT_FOUND"
	CodePortalHandleTaken = "API_PORTAL_HANDLE_TAKEN"
	CodePortalURLTaken    = "API_PORTAL_URL_TAKEN"
	CodePortalNotActive   = "API_PORTAL_NOT_ACTIVE"
	CodePortalUnavailable = "PORTAL_UNAVAILABLE"
)
