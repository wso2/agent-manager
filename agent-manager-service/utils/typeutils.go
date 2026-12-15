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
	"fmt"
	"strconv"

	"github.com/google/uuid"
)

func StrPointerAsStr(v *string, defaultValue string) string {
	if v == nil {
		return defaultValue
	}
	return *v
}

func StrAsStrPointer(v string) *string {
	return &v
}

// StrAsStrPointerIfNotEmpty is StrAsStrPointer, but nil for an empty string.
func StrAsStrPointerIfNotEmpty(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func ParseUUID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, fmt.Errorf("invalid UUID %q: %w", s, err)
	}
	return id, nil
}

func BoolAsString(v bool) string {
	return strconv.FormatBool(v)
}

func BoolPointerAsBool(v *bool, defaultValue bool) bool {
	if v == nil {
		return defaultValue
	}
	return *v
}

func IntPointerAsInt(v *int32, defaultValue int32) int32 {
	if v == nil {
		return defaultValue
	}
	return *v
}

func IntAsIntPointer(i int) *int {
	return &i
}
