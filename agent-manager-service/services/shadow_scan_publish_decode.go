// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package services

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	sa "github.com/wso2/agent-manager/agent-manager-service/services/shadowagents"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// What a refusal of results past the publish limits tells the user to do.
const shadowPublishSplitAdvice = "Split the repositories across more than one GitHub source."

// shadowPublishLimitError refuses results whose list has n items, more than
// limit. what names the items. It matches utils.ErrInvalidInput, and its
// message is plain, for the user.
func shadowPublishLimitError(what string, n, limit int) error {
	msg := fmt.Sprintf("These results list %d %s. One scan can take at most %d. %s", n, what, limit,
		shadowPublishSplitAdvice)
	return utils.NewInvalidInputError(msg, msg)
}

// shadowPublishEvidenceError refuses an agent with n pieces of evidence.
func shadowPublishEvidenceError(label string, n int) error {
	msg := fmt.Sprintf("%s has %d pieces of evidence; at most %d are accepted per agent. Keep the first %d, "+
		"as the scan command does.", strings.ToUpper(label[:1])+label[1:], n, maxShadowPublishEvidence,
		maxShadowPublishEvidence)
	return utils.NewInvalidInputError(msg, msg)
}

// DecodeShadowScanPublish decodes the body of a source code scan publish
// from r and returns it with the SHA-256 of the whole body, as
// sha256.Sum256 of the raw body gives it. The agents, the repository lists
// and each agent's evidence are read one element at a time. Past a publish
// limit nothing more of that list is built, but its elements are still
// counted, so the refusal (a *utils.ValidationError matching
// utils.ErrInvalidInput) states the real count. Unknown fields are skipped
// through the encoding/json scanner, so its nesting limit applies and any
// valid number is accepted. Keys match as encoding/json matches them, and
// anything but white space after the object fails the decode. Unlike
// encoding/json, a repeated "agents", "scannedRepositories",
// "failedRepositories" or "evidence" key (in any case) replaces the earlier
// list instead of decoding into its elements; a list over its limit still
// refuses the body when a later key replaces it. A read error, such as the
// *http.MaxBytesError of a body over its limit, is returned as it is.
func DecodeShadowScanPublish(r io.Reader) (*models.PublishShadowScanRequest, [sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	h := sha256.New()
	body := io.TeeReader(r, h)
	dec := &shadowJSONDecoder{Decoder: json.NewDecoder(body)}
	req := &models.PublishShadowScanRequest{}
	if err := decodeShadowPublishRequest(dec, req); err != nil {
		return nil, sum, err
	}
	// The decoder may have read past the object, and may not have read to
	// the end of the body: both must be white space, and the hash covers
	// them too (what the decoder has buffered is hashed already).
	if err := onlyJSONSpace(io.MultiReader(dec.Buffered(), body)); err != nil {
		return nil, sum, err
	}
	h.Sum(sum[:0])
	return req, sum, nil
}

// errShadowTrailingData is data after the request body's object.
var errShadowTrailingData = errors.New("unexpected data after the request body")

// onlyJSONSpace reads r to its end and fails at the first byte that is not
// JSON white space.
func onlyJSONSpace(r io.Reader) error {
	buf := make([]byte, 4<<10)
	for {
		n, err := r.Read(buf)
		for _, b := range buf[:n] {
			if b != ' ' && b != '\t' && b != '\r' && b != '\n' {
				return errShadowTrailingData
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// shadowJSONDecoder is a json.Decoder that skips values into one reused
// buffer, so skipping holds at most the largest single value skipped.
type shadowJSONDecoder struct {
	*json.Decoder
	skipped json.RawMessage
	// detailValues counts the JSON values decodeDetail has decoded.
	detailValues int
}

// decodeDetail decodes one agent's attributes, or one piece of its
// evidence, into v. It reads the value into the reused buffer first and
// counts its JSON values, so the values all agents' details hold are bounded
// before any is decoded into a map.
func (dec *shadowJSONDecoder) decodeDetail(v any) error {
	if err := dec.Decode(&dec.skipped); err != nil {
		return err
	}
	dec.detailValues += sa.CountJSONValues(dec.skipped)
	if dec.detailValues > maxShadowPublishDetailValues {
		msg := fmt.Sprintf("These results hold more than %d values in their agents' attributes and evidence. %s",
			maxShadowPublishDetailValues, shadowPublishSplitAdvice)
		return utils.NewInvalidInputError(msg, msg)
	}
	return json.Unmarshal(dec.skipped, v)
}

// skip reads past one JSON value without decoding it.
func (dec *shadowJSONDecoder) skip() error {
	return dec.Decode(&dec.skipped)
}

func decodeShadowPublishRequest(dec *shadowJSONDecoder, req *models.PublishShadowScanRequest) error {
	open, err := dec.Token()
	if err != nil || open == nil { // null leaves the request empty, as Decode does
		return err
	}
	if open != json.Delim('{') {
		return errors.New("the request body is not a JSON object")
	}
	// Too much evidence is refused after the list limits, as
	// checkShadowPublishLimits does, so a body over both limits gets the
	// agent count first.
	var tooMuchEvidence error
	for dec.More() {
		key, err := shadowJSONKey(dec)
		if err != nil {
			return err
		}
		switch {
		case strings.EqualFold(key, "complete"):
			err = dec.Decode(&req.Complete)
		case strings.EqualFold(key, "part"):
			err = dec.Decode(&req.Part)
		case strings.EqualFold(key, "parts"):
			err = dec.Decode(&req.Parts)
		case strings.EqualFold(key, "resultsId"):
			err = dec.Decode(&req.ResultsID)
		case strings.EqualFold(key, "scannedRepositories"):
			err = decodeShadowJSONList(dec, &req.ScannedRepositories, maxShadowPublishRepositories,
				func(_ int, v *string) error { return dec.Decode(v) },
				func(n int) error {
					return shadowPublishLimitError("scanned repositories", n, maxShadowPublishRepositories)
				})
		case strings.EqualFold(key, "failedRepositories"):
			err = decodeShadowJSONList(dec, &req.FailedRepositories, maxShadowPublishRepositories,
				func(_ int, v *models.PublishShadowScanFailedRepository) error { return dec.Decode(v) },
				func(n int) error {
					return shadowPublishLimitError("repositories that could not be scanned", n,
						maxShadowPublishRepositories)
				})
		case strings.EqualFold(key, "agents"):
			err = decodeShadowJSONList(dec, &req.Agents, maxShadowPublishAgents,
				func(i int, a *models.PublishShadowScanAgent) error {
					evidence, err := decodeShadowPublishAgent(dec, i, a)
					if err == nil && evidence > maxShadowPublishEvidence && tooMuchEvidence == nil {
						tooMuchEvidence = shadowPublishEvidenceError(shadowAgentLabel(i, a.ExternalID), evidence)
					}
					return err
				},
				func(n int) error { return shadowPublishLimitError("agents", n, maxShadowPublishAgents) })
		default:
			err = dec.skip()
		}
		if err != nil {
			return err
		}
	}
	if _, err := dec.Token(); err != nil {
		return err
	}
	return tooMuchEvidence
}

// decodeShadowPublishAgent decodes agent i, reading its evidence one piece
// at a time, and returns how much evidence it lists. The caller refuses too
// much evidence once the whole agent is read, so the refusal can name it by
// its externalId wherever that key is.
func decodeShadowPublishAgent(dec *shadowJSONDecoder, i int, a *models.PublishShadowScanAgent) (int, error) {
	open, err := dec.Token()
	if err != nil || open == nil {
		return 0, err
	}
	if open != json.Delim('{') {
		return 0, fmt.Errorf("agent %d is not a JSON object", i)
	}
	evidence := 0
	for dec.More() {
		key, err := shadowJSONKey(dec)
		if err != nil {
			return 0, err
		}
		switch {
		case strings.EqualFold(key, "externalId"):
			err = dec.Decode(&a.ExternalID)
		case strings.EqualFold(key, "name"):
			err = dec.Decode(&a.Name)
		case strings.EqualFold(key, "repository"):
			err = dec.Decode(&a.Repository)
		case strings.EqualFold(key, "attributes"):
			err = dec.decodeDetail(&a.Attributes)
		case strings.EqualFold(key, "evidence"):
			evidence = 0
			err = decodeShadowJSONList(dec, &a.Evidence, maxShadowPublishEvidence,
				func(_ int, s *models.PublishShadowScanSignal) error { return dec.decodeDetail(s) },
				func(n int) error {
					evidence = n
					return nil
				})
		default:
			err = dec.skip()
		}
		if err != nil {
			return 0, err
		}
	}
	if _, err := dec.Token(); err != nil {
		return 0, err
	}
	return evidence, nil
}

// decodeShadowJSONList decodes a JSON array (or null) into list one element
// at a time with one, which gets the element's index. The array replaces
// what list held. Elements past limit are skipped without being decoded,
// and once the array ends over(n), with the array's length, gives the error
// to return; a nil error keeps the first limit elements.
func decodeShadowJSONList[T any](
	dec *shadowJSONDecoder, list *[]T, limit int, one func(int, *T) error, over func(n int) error,
) error {
	open, err := dec.Token()
	if err != nil {
		return err
	}
	if open == nil {
		*list = nil
		return nil
	}
	if open != json.Delim('[') {
		return errors.New("expected a JSON array")
	}
	out := []T{}
	n := 0
	for ; dec.More(); n++ {
		if n >= limit {
			if err := dec.skip(); err != nil {
				return err
			}
			continue
		}
		var v T
		if err := one(n, &v); err != nil {
			return err
		}
		out = append(out, v)
	}
	if _, err := dec.Token(); err != nil {
		return err
	}
	*list = out
	if n > limit {
		return over(n)
	}
	return nil
}

func shadowJSONKey(dec *shadowJSONDecoder) (string, error) {
	t, err := dec.Token()
	if err != nil {
		return "", err
	}
	key, ok := t.(string)
	if !ok {
		return "", errors.New("expected an object key")
	}
	return key, nil
}
