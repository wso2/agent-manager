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

package obsproto

import (
	"strings"
	"testing"
)

// TestSealedKeyOpensOnlyWithItsPairAndRequest: a sealed key opens with the
// pair it was sealed to and for its request only, and holds the key in no
// readable form.
func TestSealedKeyOpensOnlyWithItsPairAndRequest(t *testing.T) {
	pair, err := NewSealPair()
	if err != nil {
		t.Fatal(err)
	}
	const key = "header.claims.signature"
	sealed, err := Seal(pair.Public(), "r1", []byte(key))
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range strings.Split(key, ".") {
		if strings.Contains(sealed, part) {
			t.Errorf("the sealed key holds %q", part)
		}
	}
	got, err := pair.Open("r1", sealed)
	if err != nil || string(got) != key {
		t.Fatalf("Open = %q, %v", got, err)
	}
	other, err := NewSealPair()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Open("r1", sealed); err == nil {
		t.Error("another pair opened it")
	}
	if _, err := pair.Open("r2", sealed); err == nil {
		t.Error("it opened for another request")
	}
	tampered := []byte(sealed)
	tampered[len(tampered)-2] ^= 1
	if _, err := pair.Open("r1", string(tampered)); err == nil {
		t.Error("a changed sealed key opened")
	}
	if _, err := Seal("not a key", "r1", []byte(key)); err == nil {
		t.Error("sealed to something that is no public key")
	}
	again, err := Seal(pair.Public(), "r1", []byte(key))
	if err != nil || again == sealed {
		t.Errorf("sealing twice gave the same text: %v", err)
	}
}
