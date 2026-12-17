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

// Package backends lists the trace stores the observability data plane can
// use, and the settings each reads.
package backends

import (
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsinit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// Setting documents one data-plane setting: Key as the data plane reads it,
// set as MODULE_OBSERVABILITY_<KEY> (EnvName) or in the settings file of the
// command that reads it.
type Setting struct {
	Key         string
	Default     string
	Description string
	// Secret settings are set through MODULE_OBSERVABILITY_<KEY>_FILE.
	Secret bool
}

// Backend is a trace store the data plane can use. Name, Key and Settings
// are required; every other part is optional.
type Backend struct {
	// Name names the store in logs, errors and health.
	Name string
	// Key is the setting that selects the backend when it is set.
	Key string
	// Unencrypted returns a warning when the settings send the store's
	// passwords unencrypted, or "".
	Unencrypted func(config func(string) string) string
	// Settings document the keys the backend reads.
	Settings []Setting
	// Open returns the store traces are read from, as the reader login. It
	// does not connect.
	Open func(config func(string) string) (store.TraceStore, error)
	// Cleaner returns what deletes a deleted agent's spans and scores, as the
	// cleaner login, or nil when no cleaner login is configured. It does not
	// connect.
	Cleaner func(config func(string) string) (store.Cleaner, error)
	// Scorer returns the score store as the login that may only insert
	// scores. It does not connect.
	Scorer func(config func(string) string) (store.ScoreStore, error)
	// SchemaReader returns the store's schema as the reader login, to check
	// what was applied.
	SchemaReader func(config func(string) string) (store.Schema, error)
	// Migrator returns the store's schema, as the login that applies it.
	Migrator func(config func(string) string) (store.Schema, error)
	// Init returns what `amp-observability init` writes for the store.
	Init func(config func(string) string) (obsinit.Store, error)
	// Retention returns how long the store keeps spans and scores, from the
	// setting that sets it.
	Retention func(config func(string) string) (time.Duration, error)
}

// list holds the backends; the first whose key is set is used.
var list = []Backend{clickHouse}

// Pick returns the backend config selects, or nil when none is.
func Pick(config func(string) string) *Backend {
	for i := range list {
		if config(list[i].Key) != "" {
			return &list[i]
		}
	}
	return nil
}

// Settings are the settings of every backend.
func Settings() []Setting {
	var out []Setting
	for _, b := range list {
		out = append(out, b.Settings...)
	}
	return out
}

// Keys names the variables that select a backend, for messages.
func Keys() string {
	names := make([]string, len(list))
	for i, b := range list {
		names[i] = EnvName(b.Key)
	}
	return strings.Join(names, " or ")
}

// EnvName is a data-plane setting's environment variable.
func EnvName(key string) string {
	return "MODULE_OBSERVABILITY_" + strings.ToUpper(strings.NewReplacer(".", "_", "-", "_").Replace(key))
}
