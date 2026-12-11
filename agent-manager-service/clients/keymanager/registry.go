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

package keymanager

import (
	"fmt"
	"slices"
)

// The key manager driver registry.
//
// Extension model: built-in drivers. Every driver ships in the binary and registers itself here in
// init (see the drivers package). Callers do not add code; they configure a key manager that
// activates a built-in driver and supplies its endpoints and credentials. The driver set is closed;
// the instance configuration is open.

// Factory builds a driver for one configured key manager. It must not dial anything or touch a
// credential: TypeOptions builds every driver with an empty Config and a nil Requester to read its
// metadata.
type Factory func(cfg Config, request Requester) KeyManager

type driver struct {
	create Factory
	label  string
}

// drivers holds the built-in drivers. It is filled by init functions and only read afterwards.
var drivers = map[string]driver{}

// Register adds a built-in driver under a type. label is how the type is named in the UI; it is
// declared on the same line as the type it names so the two cannot drift, and it exists because a
// type is a token chosen to be typed into configuration, not a product name: capitalizing "wso2is"
// gives "Wso2is", which is nobody's product.
//
// Register panics on a duplicate type, since whichever driver registered second would silently
// never be used, and on an empty label.
func Register(typ, label string, create Factory) {
	if _, ok := drivers[typ]; ok {
		panic(fmt.Sprintf("keymanager: driver type %q already registered", typ))
	}
	if label == "" {
		panic(fmt.Sprintf("keymanager: driver type %q registered without a display label", typ))
	}
	if create == nil {
		panic(fmt.Sprintf("keymanager: driver type %q registered without a factory", typ))
	}
	drivers[typ] = driver{create: create, label: label}
}

// New builds the typ driver for one key manager, or returns false when this build has no such
// driver (a stored type can become unknown after a downgrade or a driver rename).
func New(typ string, cfg Config, request Requester) (KeyManager, bool) {
	d, ok := drivers[typ]
	if !ok {
		return nil, false
	}
	return d.create(cfg, request), true
}

// Types lists the registered driver types, sorted.
func Types() []string {
	types := make([]string, 0, len(drivers))
	for typ := range drivers {
		types = append(types, typ)
	}
	slices.Sort(types)
	return types
}

// TypeOption describes a registered driver for a type selector.
//
// KeyCreation lets a caller split the list by what a driver does rather than by naming a particular
// driver, which would go stale the moment a second one of either kind is added.
type TypeOption struct {
	Type        string
	Label       string
	KeyCreation string
	// Properties are what the driver's key form offers.
	Properties []Property
}

// TypeOptions describes every registered driver, sorted by type. Each is read from a driver built
// with no configuration: its properties are a fact about the driver, not about a configured key
// manager, and nothing is dialled until a key operation runs.
func TypeOptions() []TypeOption {
	options := make([]TypeOption, 0, len(drivers))
	for _, typ := range Types() {
		km := drivers[typ].create(Config{}, nil)
		options = append(options, TypeOption{
			Type:        typ,
			Label:       drivers[typ].label,
			KeyCreation: km.KeyCreation(),
			Properties:  km.Properties(),
		})
	}
	return options
}
