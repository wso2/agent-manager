//go:build unix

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

package kvv2

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSecretIDReplacementWithNamedPipe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret-id")
	writeSecretID(t, path, "first")
	_, err := readSecretID(path)
	require.NoError(t, err)
	pipe := path + ".fifo"
	require.NoError(t, syscall.Mkfifo(pipe, 0o600))
	require.NoError(t, os.Rename(pipe, path))
	done := make(chan error, 1)
	go func() { _, err := readSecretID(path); done <- err }()
	select {
	case err := <-done:
		require.ErrorContains(t, err, "regular file")
	case <-time.After(3 * time.Second):
		t.Fatal("reading the replacement FIFO blocked")
	}
}
