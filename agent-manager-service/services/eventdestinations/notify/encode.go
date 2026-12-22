// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

package notify

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf16"

	"github.com/nicholas-fedor/shoutrrr/pkg/types"
)

// Names and error messages are plain text, but chat services read what they
// are sent as markup: "*", "_" or "<" would change how a name looks, and
// "@all" would notify a channel. The encoders below make each service show
// the text as it was entered.
//
// They rewrite the request Shoutrrr is about to send, not the text it is
// given, because it splits a message by length and by line first: an escape
// added earlier could be cut in half.

// encodingClient passes each request body through encode before sending it.
// A body encode does not recognise is sent unchanged.
type encodingClient struct {
	next   types.HTTPClient
	encode func(body []byte) ([]byte, bool)
}

func (c encodingClient) Do(req *http.Request) (*http.Response, error) {
	if req.Body == nil {
		return c.next.Do(req)
	}
	body, err := io.ReadAll(req.Body)
	_ = req.Body.Close()
	if err != nil {
		return nil, err
	}
	if encoded, ok := c.encode(body); ok {
		body = encoded
	}
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	req.ContentLength = int64(len(body))
	return c.next.Do(req)
}

// jsonEncoder returns an encoder that changes a JSON object body in place.
func jsonEncoder(change func(payload map[string]any)) func([]byte) ([]byte, bool) {
	return func(body []byte) ([]byte, bool) {
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber() // IDs and colours go back exactly as they came
		var payload map[string]any
		if err := dec.Decode(&payload); err != nil || payload == nil {
			return nil, false
		}
		change(payload)
		var out bytes.Buffer
		enc := json.NewEncoder(&out)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(payload); err != nil {
			return nil, false
		}
		return bytes.TrimSpace(out.Bytes()), true
	}
}

// objects returns the objects in the list v.
func objects(v any) []map[string]any {
	list, _ := v.([]any)
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		if o, ok := item.(map[string]any); ok {
			out = append(out, o)
		}
	}
	return out
}

// slackSectionLimit is the longest text of a Slack section block.
const slackSectionLimit = 3000

// encodeSlack shows the title and each line in plain_text blocks, which Slack
// does not format. The message's own text stays as the notification preview,
// with its formatting off. Blank attachments, which space the lines, are kept.
var encodeSlack = jsonEncoder(func(payload map[string]any) {
	if title, ok := payload["text"].(string); ok && title != "" {
		payload["blocks"] = slackPlainText(title)
		payload["text"], _ = escapeWithin(title, -1, slackEntity)
		payload["mrkdwn"] = false
	}
	for _, a := range objects(payload["attachments"]) {
		if line, ok := a["text"].(string); ok && strings.TrimSpace(line) != "" {
			delete(a, "text")
			a["blocks"] = slackPlainText(line)
		}
	}
})

func slackPlainText(text string) []any {
	var blocks []any
	for text != "" {
		var part string
		part, text = escapeWithin(text, slackSectionLimit, slackEntity)
		blocks = append(blocks, map[string]any{
			"type": "section",
			"text": map[string]any{"type": "plain_text", "text": part, "emoji": false},
		})
	}
	return blocks
}

// slackEntity encodes the three characters Slack reserves in any text.
func slackEntity(r rune) string {
	switch r {
	case '&':
		return "&amp;"
	case '<':
		return "&lt;"
	case '>':
		return "&gt;"
	default:
		return string(r)
	}
}

// encodeTeams turns each TextBlock, which reads Markdown, into a RichTextBlock
// whose TextRun does not. The style stays the same.
var encodeTeams = jsonEncoder(func(payload map[string]any) {
	for _, a := range objects(payload["attachments"]) {
		card, _ := a["content"].(map[string]any)
		for _, block := range objects(card["body"]) {
			if block["type"] != "TextBlock" {
				continue
			}
			run := map[string]any{"type": "TextRun"}
			for _, key := range []string{"text", "color", "weight", "size"} {
				if v, ok := block[key]; ok {
					run[key] = v
				}
			}
			clear(block) // "wrap" goes too: a RichTextBlock always wraps
			block["type"], block["inlines"] = "RichTextBlock", []any{run}
		}
	}
})

// encodeGoogleChat escapes the text as Markdown. Google Chat's own markup, the
// default for webhooks, has no escape; the message's markupSyntax selects
// Markdown, which has.
var encodeGoogleChat = jsonEncoder(func(payload map[string]any) {
	text, ok := payload["text"].(string)
	if !ok {
		return
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		// Markdown drops leading spaces, or makes a code block of them.
		content := strings.TrimLeft(line, " \t")
		indent := strings.ReplaceAll(line[:len(line)-len(content)], "\t", "    ")
		escaped, _ := escapeWithin(content, -1, markdownEscape)
		lines[i] = strings.Repeat("\u00a0", len(indent)) + escaped
	}
	// Two spaces before it make a line break of a newline inside a paragraph.
	payload["text"] = strings.Join(lines, "  \n")
	payload["markupSyntax"] = "MARKUP_SYNTAX_MARKDOWN"
})

// Discord's limits, counted after escaping.
const (
	discordTitleLimit       = 256
	discordDescriptionLimit = 4096
	discordMessageLimit     = 6000
)

// encodeDiscord escapes the embeds as Markdown and lets no mention notify
// anyone. Text that escaping makes too long is cut rather than refused.
var encodeDiscord = jsonEncoder(func(payload map[string]any) {
	left := discordMessageLimit
	embeds := []any{}
	for _, embed := range objects(payload["embeds"]) {
		for _, field := range []struct {
			key   string
			limit int
		}{{"title", discordTitleLimit}, {"description", discordDescriptionLimit}} {
			text, ok := embed[field.key].(string)
			if !ok {
				continue
			}
			escaped, _ := escapeWithin(text, min(field.limit, left), markdownEscape)
			embed[field.key] = escaped
			left -= textLength(escaped)
			if escaped == "" {
				delete(embed, field.key)
			}
		}
		// Discord refuses a message with an empty embed.
		if embed["title"] != nil || embed["description"] != nil {
			embeds = append(embeds, embed)
		}
	}
	payload["embeds"] = embeds
	payload["allowed_mentions"] = map[string]any{"parse": []any{}}
})

// markdownEscape puts a backslash before the punctuation Markdown, mentions,
// emoji and links are written with. Escaping one that needs none is harmless.
func markdownEscape(r rune) string {
	if strings.ContainsRune("\\`*_{}[]()#+-.!|~<>&=:@$^", r) {
		return `\` + string(r)
	}
	return string(r)
}

// encodeTelegram stops "@name" from mentioning anyone. The rest is escaped by
// Shoutrrr, which sends HTML: see the service's parsemode in offered.
var encodeTelegram = jsonEncoder(func(payload map[string]any) {
	if text, ok := payload["text"].(string); ok {
		payload["text"] = breakMentions(text)
	}
})

// slackSyntax matches the Slack notation Mattermost converts in a webhook's
// text wherever it is, code blocks included: <!channel>, <@id>, <url|name>.
var slackSyntax = regexp.MustCompile(`<([!@#]|[^\n<|>]+\|[^\n|>]+>)`)

// encodeMattermost sends the message as a code block: Mattermost's Markdown
// cannot escape every character, and in a code block nothing needs it and
// nobody is mentioned.
var encodeMattermost = jsonEncoder(func(payload map[string]any) {
	if text, ok := payload["text"].(string); ok {
		payload["text"] = codeBlock(slackSyntax.ReplaceAllString(text, "<"+zeroWidthSpace+"$1"), "")
	}
})

// encodeRocketChat sends the message as a code block, as only a few
// characters have an escape. Rocket.Chat looks for mentions in code blocks
// too, and older versions end one at any three backquotes.
var encodeRocketChat = jsonEncoder(func(payload map[string]any) {
	if text, ok := payload["text"].(string); ok {
		text = strings.ReplaceAll(breakMentions(text), "``", "`"+zeroWidthSpace+"`")
		payload["text"] = codeBlock(text, "")
	}
})

// encodeZulip sends the message as a code block: Zulip has no escapes. The
// topic is plain text already. Shoutrrr's other calls carry no content.
func encodeZulip(body []byte) ([]byte, bool) {
	form, err := url.ParseQuery(string(body))
	if err != nil || !form.Has("content") {
		return nil, false
	}
	// "text" keeps the organization's default code language out of it.
	form.Set("content", codeBlock(form.Get("content"), "text"))
	return []byte(form.Encode()), true
}

// zeroWidthSpace separates characters that mean something only together, where
// a service has no escape for them. It does not show.
const zeroWidthSpace = "\u200b"

// mention matches the "@" of a mention, not the one inside an email address.
var mention = regexp.MustCompile(`(^|[^\pL\pN._-])@`)

func breakMentions(text string) string {
	return mention.ReplaceAllString(text, "${1}@"+zeroWidthSpace)
}

var backquotes = regexp.MustCompile("`+")

// codeBlock fences text with more backquotes than it has in a row, so nothing
// in it ends the block.
func codeBlock(text, language string) string {
	fence := 3
	for _, run := range backquotes.FindAllString(text, -1) {
		fence = max(fence, len(run)+1)
	}
	f := strings.Repeat("`", fence)
	return f + language + "\n" + text + "\n" + f
}

// escapeWithin escapes text up to limit characters (none if negative), never
// cutting an escape, and returns the text left over.
func escapeWithin(text string, limit int, escape func(rune) string) (escaped, rest string) {
	var b strings.Builder
	length := 0
	for i, r := range text {
		e := escape(r)
		length += textLength(e)
		if limit >= 0 && length > limit {
			return b.String(), text[i:]
		}
		b.WriteString(e)
	}
	return b.String(), ""
}

// textLength counts as the services do: characters outside the basic plane,
// such as emoji, take two.
func textLength(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}
