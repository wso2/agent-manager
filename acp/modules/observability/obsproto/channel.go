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

import "encoding/json"

// PathChannel is where acp-api serves the channel, the one WebSocket observability-controller opens to it.
const PathChannel = "/api/internal/v1/ws/observability/connect"

// Headers of the request that opens the channel, beside Authorization, which holds the credential.
const (
	HeaderInstance = "Acp-Instance"
	HeaderProtocol = "Acp-Protocol"
	HeaderVersion  = "Acp-Version"
)

// SharedPlane is the ID of the plane every organization uses.
const SharedPlane = "shared"

// MaxPlaneMessageBytes is the largest message acp-api reads from a plane; a larger one closes the channel.
const MaxPlaneMessageBytes = 64 << 10

// Message is one JSON text frame on the channel; one with an ID is kept by its sender until confirmed.
type Message struct {
	ID   string `json:"id,omitempty"`
	Kind string `json:"kind"`
	// Seq is the message's place among those acp-api made for the plane.
	Seq  int64           `json:"seq,omitempty"`
	Body json.RawMessage `json:"body,omitempty"`
}

// Message kinds.
const (
	// KindCopy, from acp-api, is a piece of the full copy, which every connection starts with; its body is a Copy.
	KindCopy = "copy"
	// KindAgentDeleted, from acp-api, asks for an agent's spans to be deleted; its body is an AgentDeleted.
	KindAgentDeleted = "agent.deleted"
	// KindHealthReport, from the plane, is its view of the trace store; its body is a Report.
	KindHealthReport = "health.report"
	// KindKeySign, from acp-api, asks for a span key or a gateway key to be signed; its body is a KeySign.
	KindKeySign = "key.sign"
	// KindKeySigned, from the plane, answers a key.sign; its body is a KeySigned.
	KindKeySigned = "key.signed"
	// KindRunReport, from the plane, says how a monitor's run ended; its body is a RunReport and its ID the run's.
	KindRunReport = "run.report"
	// KindRunRerun, from acp-api, asks for a new run over an ended run's window; its body is a RunRerun.
	KindRunRerun = "run.rerun"
	// KindNamesLookup, from the plane, asks for a project's and an agent's IDs by name; its body is a NamesLookup.
	KindNamesLookup = "names.lookup"
	// KindNamesFound, from acp-api, answers a names.lookup on the same connection; its body is a NamesFound.
	KindNamesFound = "names.found"
	// KindKeyCancel, from acp-api, cancels gateway keys; its body is a KeyCancel.
	KindKeyCancel = "key.cancel"
	// KindPlaneOrgs, from acp-api, is the new list of the organizations a connected plane serves; its body is a PlaneOrgs.
	KindPlaneOrgs = "plane.orgs"
	// KindConfirm, either way, says the message with the same ID was handled.
	KindConfirm = "confirm"
)

// PartOrgs is the full copy's part that says which organizations the plane serves; its value is a PlaneOrgs.
const PartOrgs = "orgs"

// PlaneOrgs are the organizations a plane serves: every one without a connected plane, for the shared plane.
type PlaneOrgs struct {
	All  bool     `json:"all,omitempty"`
	Orgs []string `json:"orgs,omitempty"`
}

// Copy is one message of the full copy of what a plane must hold, which replaces what it holds of each part. The full
// copy is as many messages as it takes to keep each small; the last has More unset.
type Copy struct {
	// Plane is the ID of the plane the connection is.
	Plane string `json:"plane"`
	// Seq is the newest message made for the plane when the copy was read.
	Seq int64 `json:"seq"`
	// Parts is a piece of the copy, by part name.
	Parts map[string]json.RawMessage `json:"parts,omitempty"`
	// More is set when the full copy goes on in the next message.
	More bool `json:"more,omitempty"`
}

// AgentDeleted names a deleted agent.
type AgentDeleted struct {
	OrgID   string `json:"orgId"`
	AgentID string `json:"agentId"`
}

// Refusal is the JSON body acp-api refuses a connection with.
type Refusal struct {
	// Error is CredentialRefused, ProtocolRefused or another code.
	Error   string `json:"error"`
	Message string `json:"message"`
}
