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

package modhost

import "errors"

// ResolveError is a user-facing error about the module set: a module that is
// not compiled in, or off.
type ResolveError struct {
	Msg  string `json:"error"`
	Hint string `json:"hint,omitempty"`
}

func (e *ResolveError) Error() string {
	if e.Hint != "" {
		return e.Msg + " (" + e.Hint + ")"
	}
	return e.Msg
}

// IsResolveError reports whether err is a user-facing module-set error.
func IsResolveError(err error) bool {
	var re *ResolveError
	return errors.As(err, &re)
}
