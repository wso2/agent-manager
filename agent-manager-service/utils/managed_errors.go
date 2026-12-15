// Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

package utils

import (
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrManagedFieldLocked is an update that changes a field of a resource a module manages.
	ErrManagedFieldLocked = errors.New("a module manages this resource; only its description can change")
	// ErrManagedByModule is a delete of a resource a module manages.
	ErrManagedByModule = errors.New("a module manages this resource")
	// ErrNotManaged is a release of a resource no module manages.
	ErrNotManaged = errors.New("no module manages this resource")
)

// ManagedFieldLockedError is ErrManagedFieldLocked naming the module and the fields the update changes.
type ManagedFieldLockedError struct {
	Manager string
	Fields  []string
}

func (e *ManagedFieldLockedError) Error() string {
	return fmt.Sprintf("managed by %s: only the description can change, not %s", e.Manager, strings.Join(e.Fields, ", "))
}

func (e *ManagedFieldLockedError) Is(target error) bool { return target == ErrManagedFieldLocked }

// ManagedByModuleError is ErrManagedByModule naming the module.
type ManagedByModuleError struct{ Manager string }

func (e *ManagedByModuleError) Error() string {
	return fmt.Sprintf("managed by %s; remove it there, or release it", e.Manager)
}

func (e *ManagedByModuleError) Is(target error) bool { return target == ErrManagedByModule }
