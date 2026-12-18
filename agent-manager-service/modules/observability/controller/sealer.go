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

package controller

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/aesgcm"
)

// Sealer encrypts the secrets observability-controller keeps in its database, with a key of its own that never leaves its file and this process.
type Sealer struct{ key []byte }

// LoadSealer reads the encryption key at path, or, when there is none, makes one and saves it there, mode 0600. A file
// others may read, or its group may change, is refused.
func LoadSealer(path string) (*Sealer, error) {
	key, err := readSealKey(path)
	if errors.Is(err, fs.ErrNotExist) {
		key, err = createSealKey(path)
	}
	if err != nil {
		return nil, err
	}
	return &Sealer{key: key}, nil
}

// readSealKey reads the key from path. Errors never hold the key.
func readSealKey(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0o037 != 0 {
		return nil, fmt.Errorf("the encryption key file %s may be read by others or changed by its group: make it mode 0600, or 0440", path)
	}
	b, err := os.ReadFile(path) //nolint:gosec // the operator names the file
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(key) != aesgcm.KeySize {
		return nil, fmt.Errorf("the encryption key file %s is not a base64 key of %d bytes", path, aesgcm.KeySize)
	}
	return key, nil
}

// createSealKey makes a key and links its file into place, so two instances starting together keep one key: the second reads the first's.
func createSealKey(path string) ([]byte, error) {
	key := make([]byte, aesgcm.KeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return nil, fmt.Errorf("saving the encryption key: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	err = tmp.Chmod(0o600)
	if err == nil {
		_, err = tmp.WriteString(base64.StdEncoding.EncodeToString(key) + "\n")
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("saving the encryption key: %w", err)
	}
	if err := os.Link(tmp.Name(), path); errors.Is(err, fs.ErrExist) {
		return readSealKey(path)
	} else if err != nil {
		return nil, fmt.Errorf("saving the encryption key: %w", err)
	}
	return key, nil
}

// Seal encrypts plain for a database column.
func (s *Sealer) Seal(plain string) (string, error) {
	sealed, err := aesgcm.Encrypt([]byte(plain), s.key)
	if err != nil {
		return "", errors.New("sealing a secret failed")
	}
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// Open decrypts what Seal made; it fails for another key's.
func (s *Sealer) Open(sealed string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return "", errors.New("the sealed secret is not readable")
	}
	plain, err := aesgcm.Decrypt(raw, s.key)
	if err != nil {
		return "", errors.New("the sealed secret was not sealed with this encryption key")
	}
	return string(plain), nil
}
