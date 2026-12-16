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

// Package nullable represents the three JSON states of an optional nullable field.
package nullable

import (
	"bytes"
	"encoding/json"
	"errors"
)

// Nullable is a map so encoding/json's omitempty can omit an unspecified field.
// A true key holds a value; a false key represents an explicit JSON null.
type Nullable[T any] map[bool]T

func (n Nullable[T]) IsSpecified() bool { return len(n) != 0 }

func (n Nullable[T]) IsNull() bool {
	_, ok := n[false]
	return ok
}

func (n *Nullable[T]) Set(value T) { *n = map[bool]T{true: value} }

func (n *Nullable[T]) SetNull() {
	var zero T
	*n = map[bool]T{false: zero}
}

func (n *Nullable[T]) SetUnspecified() { *n = nil }

func (n Nullable[T]) Get() (T, error) {
	if n.IsNull() {
		var zero T
		return zero, errors.New("value is null")
	}
	if !n.IsSpecified() {
		var zero T
		return zero, errors.New("value is not specified")
	}
	return n[true], nil
}

func (n Nullable[T]) GetOrEmpty() T {
	if !n.IsSpecified() || n.IsNull() {
		var zero T
		return zero
	}
	return n[true]
}

func (n Nullable[T]) MarshalJSON() ([]byte, error) {
	if n.IsNull() {
		return []byte("null"), nil
	}
	return json.Marshal(n[true])
}

func (n *Nullable[T]) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		n.SetNull()
		return nil
	}
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	n.Set(value)
	return nil
}
