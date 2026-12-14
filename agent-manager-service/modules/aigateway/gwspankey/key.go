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

// Package gwspankey makes, lists and cancels gateway keys: the pass a gateway
// sends with its spans. The observability module signs each key and serves
// its public half to the collector; this package keeps the list of keys.
package gwspankey

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Key is a gateway key as listed; the key itself is stored nowhere. SentSeq
// orders the keys made to send over the gateway's connection; it is 0 for
// every other key.
type Key struct {
	ID        string    `gorm:"column:id;primaryKey"`
	OrgID     string    `gorm:"column:org_id"`
	GatewayID string    `gorm:"column:gateway_id"`
	CreatedAt time.Time `gorm:"column:created_at"`
	SentSeq   int64     `gorm:"column:sent_seq"`
}

// TableName is the module's gateway keys table.
func (Key) TableName() string { return "mod_ai_gateway_gateway_span_keys" }

// keyID reads the kid of a gateway key's header without checking the key.
func keyID(token string) (string, error) {
	header, _, ok := strings.Cut(token, ".")
	if !ok {
		return "", errors.New("not a gateway key")
	}
	raw, err := base64.RawURLEncoding.DecodeString(header)
	if err != nil {
		return "", fmt.Errorf("gateway key header: %w", err)
	}
	var h struct {
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(raw, &h); err != nil {
		return "", fmt.Errorf("gateway key header: %w", err)
	}
	if h.Kid == "" {
		return "", errors.New("gateway key names no key")
	}
	return h.Kid, nil
}
