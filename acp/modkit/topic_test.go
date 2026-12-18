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

package modkit

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type thingChanged struct {
	ID string `json:"id"`
}

// topicRuntime is a Runtime that records what is published and subscribed.
type topicRuntime struct {
	Runtime
	published map[string]any
	handlers  map[string]EventHandler
}

func (r *topicRuntime) PublishTx(_ context.Context, _ *gorm.DB, eventType string, data any) error {
	r.published[eventType] = data
	return nil
}

func (r *topicRuntime) Subscribe(eventType string, h EventHandler) { r.handlers[eventType] = h }

var thingTopic = ContractTopic[thingChanged]("test-contract.thing_changed")

func TestContractTopicIsRegistered(t *testing.T) {
	assert.Equal(t, "test-contract.thing_changed", thingTopic.Name())
	assert.True(t, IsContractTopic(thingTopic.Name()))
	assert.False(t, IsContractTopic("test-contract.other"))
	assert.Contains(t, ContractTopics(), thingTopic.Name())
}

// A contract topic's name follows the rules for event names, checked when the
// contract package loads.
func TestContractTopicRefusesABadName(t *testing.T) {
	for _, name := range []string{"", "nodot", "Upper.case", "a.b c", "a..b"} {
		assert.Panics(t, func() { ContractTopic[thingChanged](name) }, name)
	}
}

// A publisher and a subscriber share the topic, and its payload type.
func TestTopicPublishAndHandleTyped(t *testing.T) {
	rt := &topicRuntime{published: map[string]any{}, handlers: map[string]EventHandler{}}
	require.NoError(t, PublishTx(rt, context.Background(), nil, thingTopic, thingChanged{ID: "t-1"}))
	assert.Equal(t, thingChanged{ID: "t-1"}, rt.published[thingTopic.Name()])

	var got thingChanged
	On(rt, thingTopic, func(_ context.Context, e Event, d thingChanged) error {
		got = d
		assert.Equal(t, "org-1", e.OrgID)
		return nil
	})
	data, err := json.Marshal(thingChanged{ID: "t-2"})
	require.NoError(t, err)
	h := rt.handlers[thingTopic.Name()]
	require.NotNil(t, h)
	require.NoError(t, h(context.Background(), Event{Type: thingTopic.Name(), OrgID: "org-1", Data: data}))
	assert.Equal(t, thingChanged{ID: "t-2"}, got)

	err = h(context.Background(), Event{Type: thingTopic.Name(), Data: []byte(`{"id":`)})
	assert.ErrorContains(t, err, "decoding test-contract.thing_changed")
}

// Only a capability contract declares a contract topic: a module that called
// ContractTopic could make any name pass the boot check, in any namespace.
func TestOnlyContractsDeclareTopics(t *testing.T) {
	root := ".."
	var outside []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "spec" || d.Name() == "localdata" || strings.HasPrefix(d.Name(), ".")) && path != root {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		if strings.HasPrefix(rel, filepath.Join("modkit", "contracts")+string(filepath.Separator)) || rel == filepath.Join("modkit", "topic.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(src), "ContractTopic[") {
			outside = append(outside, rel)
		}
		return nil
	})
	require.NoError(t, err)
	assert.Empty(t, outside, "declare contract topics in a modkit/contracts package")
}
