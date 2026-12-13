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

package iostreams

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestReadSecretLine(t *testing.T) {
	cases := []struct {
		name, in, want string
		wantErr        error
	}{
		{"newline terminated", "s3cret\n", "s3cret", nil},
		{"CRLF", "s3cret\r\n", "s3cret", nil},
		{"no newline", "s3cret", "s3cret", nil},
		{"keeps spaces", "  pass word \n", "  pass word ", nil},
		{"only first line", "first\nsecond\n", "first", nil},
		{"empty input", "", "", io.ErrUnexpectedEOF},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ReadSecretLine(strings.NewReader(tc.in))
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReadPassword_NonTerminalReadsLineAndPrompts(t *testing.T) {
	ios, in, _, errOut := Test()
	in.WriteString("hunter2\n")
	got, err := ios.ReadPassword("Password: ")
	if err != nil {
		t.Fatalf("ReadPassword: %v", err)
	}
	if got != "hunter2" {
		t.Errorf("got %q", got)
	}
	if errOut.String() != "Password: " {
		t.Errorf("prompt = %q, want it on stderr", errOut.String())
	}
}
