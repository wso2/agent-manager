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
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/events"
	"github.com/wso2/agent-manager/agent-manager-service/services/eventdestinations"
)

// capture answers every request as the service would and keeps the last body
// that is not Zulip's register call.
type capture struct{ body string }

func (c *capture) Do(req *http.Request) (*http.Response, error) {
	if req.Body == nil {
		req.Body = http.NoBody
	}
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) != req.ContentLength {
		return nil, io.ErrUnexpectedEOF
	}
	if !strings.HasSuffix(req.URL.Path, "/register") {
		c.body = string(raw)
	}
	status, reply := http.StatusOK, `{"ok":true,"success":true,"result":"success"}`
	switch {
	case req.URL.Host == "hooks.slack.com":
		reply = "ok"
	case strings.Contains(req.URL.Host, "discord"):
		status, reply = http.StatusNoContent, ""
	}
	return &http.Response{
		StatusCode: status, Status: http.StatusText(status), Request: req,
		Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(reply)),
	}, nil
}

const teamsURL = "teams://?host=https%3A%2F%2Fsynthetic.logic.azure.com%2Fworkflows%2Ftest%2Ftriggers%2Fmanual%2Fpaths%2Finvoke%3Fsig%3Dx"

// sent delivers a monitor event with the given name and message to service, and
// returns the request body and the text the notification was rendered as.
func sent(t *testing.T, service, rawURL, name, message string) (string, eventdestinations.Text) {
	t.Helper()
	evt := events.New("evt_1", events.TypeMonitorRunFailed, events.ScopeAgent, "org-1", "default", "hr_agent",
		time.Date(2026, 10, 16, 9, 0, 0, 0, time.UTC))
	evt.Data = map[string]any{"monitorName": name, "message": message}
	body, err := json.Marshal(evt)
	require.NoError(t, err)
	msg := eventdestinations.Message{ID: evt.ID, Type: evt.Type, Body: body}

	var c capture
	d := &Driver{client: &c, allowPrivate: true}
	config, err := json.Marshal(Config{Service: service})
	require.NoError(t, err)
	res := d.Deliver(t.Context(), eventdestinations.Destination{Config: config, Secret: rawURL}, msg)
	require.NoError(t, res.Err)
	return c.body, eventdestinations.Render(msg)
}

func jsonBody(t *testing.T, body string) map[string]any {
	t.Helper()
	var payload map[string]any
	require.NoError(t, json.Unmarshal([]byte(body), &payload), body)
	return payload
}

const (
	trickyName    = "*nightly*_run_ <!channel> @all & ~x~ `y`"
	trickyMessage = "bad [link](http://x.io/a_b) <b>\n```\n# @here :smile: a@b.io"
)

func TestOfferedChatServicesEncodeTheirText(t *testing.T) {
	for _, s := range offered {
		assert.Equal(t, s.Category == "Chat", s.encode != nil,
			"%s: a chat service reads markup, so it needs an encoder", s.ID)
	}
}

func TestDeliver_Slack(t *testing.T) {
	body, text := sent(t, "slack", sampleURLs["slack"], trickyName, trickyMessage)
	payload := jsonBody(t, body)
	plain := func(blocks any) string {
		list := objects(blocks)
		require.Len(t, list, 1)
		assert.Equal(t, "section", list[0]["type"])
		field, _ := list[0]["text"].(map[string]any)
		assert.Equal(t, "plain_text", field["type"], "Slack does not format plain_text")
		assert.Equal(t, false, field["emoji"])
		shown, _ := field["text"].(string)
		return shown
	}
	assert.Contains(t, plain(payload["blocks"]), "*nightly*_run_ &lt;!channel&gt; @all &amp; ~x~ `y`")
	assert.Equal(t, plain(payload["blocks"]), payload["text"], "the notification preview")
	assert.Equal(t, false, payload["mrkdwn"])

	var lines []string
	for _, a := range objects(payload["attachments"]) {
		assert.NotContains(t, a, "text", "attachment text is formatted")
		lines = append(lines, html.UnescapeString(plain(a["blocks"])))
	}
	assert.Equal(t, text.Title+"\n"+text.Body, strings.Join(lines, "\n"))
}

func TestDeliver_SlackSplitsLongLinesBetweenEscapes(t *testing.T) {
	long := strings.Repeat("&", 1500)
	body, _ := sent(t, "slack", sampleURLs["slack"], "n", long)
	var shown string
	for _, a := range objects(jsonBody(t, body)["attachments"]) {
		for _, block := range objects(a["blocks"]) {
			field, _ := block["text"].(map[string]any)
			part, _ := field["text"].(string)
			assert.LessOrEqual(t, len(part), slackSectionLimit)
			if strings.HasPrefix(part, "&") {
				shown += html.UnescapeString(part)
			}
		}
	}
	assert.Equal(t, long, shown)
}

func TestDeliver_Teams(t *testing.T) {
	body, text := sent(t, "teams", teamsURL, trickyName, trickyMessage)
	attachments := objects(jsonBody(t, body)["attachments"])
	require.Len(t, attachments, 1)
	card, _ := attachments[0]["content"].(map[string]any)
	var lines []string
	for i, block := range objects(card["body"]) {
		assert.Equal(t, "RichTextBlock", block["type"], "a TextBlock reads Markdown")
		runs := objects(block["inlines"])
		require.Len(t, runs, 1)
		assert.Equal(t, "TextRun", runs[0]["type"])
		if i == 0 {
			assert.Equal(t, "Bolder", runs[0]["weight"], "the title keeps its style")
		}
		line, _ := runs[0]["text"].(string)
		lines = append(lines, line)
	}
	assert.Equal(t, text.Title+"\n"+text.Title+"\n"+text.Body, strings.Join(lines, "\n"))
}

func TestDeliver_GoogleChat(t *testing.T) {
	body, _ := sent(t, "googlechat", sampleURLs["googlechat"], trickyName, trickyMessage+"\n  indented")
	payload := jsonBody(t, body)
	assert.Equal(t, "MARKUP_SYNTAX_MARKDOWN", payload["markupSyntax"])
	shown, _ := payload["text"].(string)
	assert.Contains(t, shown, "\\*nightly\\*\\_run\\_ \\<\\!channel\\> \\@all \\& \\~x\\~ \\`y\\`  \n")
	assert.Contains(t, shown, "\\[link\\]\\(http\\://x\\.io/a\\_b\\) \\<b\\>  \n\\`\\`\\`  \n\\# \\@here")
	assert.Contains(t, shown, "\n\u00a0\u00a0indented")
}

func TestDeliver_Discord(t *testing.T) {
	body, text := sent(t, "discord", sampleURLs["discord"], trickyName, trickyMessage)
	payload := jsonBody(t, body)
	assert.Equal(t, map[string]any{"parse": []any{}}, payload["allowed_mentions"], "nobody is notified")
	embeds := objects(payload["embeds"])
	require.NotEmpty(t, embeds)
	title, _ := embeds[0]["title"].(string)
	assert.Contains(t, title, "\\*nightly\\*\\_run\\_ \\<\\!channel\\> \\@all \\& \\~x\\~ \\`y\\`")
	var lines []string
	for _, e := range embeds {
		line, _ := e["description"].(string)
		lines = append(lines, line)
	}
	shown := strings.TrimSpace(strings.Join(lines, "\n"))
	assert.Contains(t, shown, "\\[link\\]\\(http\\://x\\.io/a\\_b\\) \\<b\\>\n\\`\\`\\`\n\\# \\@here \\:smile\\:")
	assert.Equal(t, text.Title+"\n"+text.Body, regexp.MustCompile(`\\([^0-9A-Za-z])`).ReplaceAllString(shown, "$1"))
}

func TestDeliver_DiscordStaysWithinItsLimits(t *testing.T) {
	body, _ := sent(t, "discord", sampleURLs["discord"], strings.Repeat("_", 200), strings.Repeat("*", 5500))
	total := 0
	for _, e := range objects(jsonBody(t, body)["embeds"]) {
		title, _ := e["title"].(string)
		description, _ := e["description"].(string)
		assert.LessOrEqual(t, textLength(title), discordTitleLimit)
		assert.LessOrEqual(t, textLength(description), discordDescriptionLimit)
		assert.NotEmpty(t, title+description, "Discord refuses an empty embed")
		for _, part := range []string{title, description} {
			trailing := len(part) - len(strings.TrimRight(part, `\`))
			assert.Zero(t, trailing%2, "an escape was cut in half")
		}
		total += textLength(title) + textLength(description)
	}
	assert.LessOrEqual(t, total, discordMessageLimit)
}

func TestDeliver_TelegramWithEveryParseMode(t *testing.T) {
	for _, mode := range []string{"", "None", "HTML", "Markdown", "MarkdownV2"} {
		t.Run("parsemode="+mode, func(t *testing.T) {
			rawURL := sampleURLs["telegram"]
			if mode != "" {
				rawURL += "&parsemode=" + mode
			}
			body, text := sent(t, "telegram", rawURL, trickyName, trickyMessage)
			payload := jsonBody(t, body)
			assert.Equal(t, "HTML", payload["parse_mode"])
			shown, _ := payload["text"].(string)
			assert.Contains(t, shown, "&lt;!channel&gt; @"+zeroWidthSpace+"all &amp; ~x~ `y`")
			assert.Contains(t, shown, "a@b.io", "an email address is no mention")
			title, rest, ok := strings.Cut(shown, "</b>\n")
			require.True(t, ok)
			plain := func(s string) string {
				return html.UnescapeString(strings.ReplaceAll(s, zeroWidthSpace, ""))
			}
			assert.Equal(t, text.Title, plain(strings.TrimPrefix(title, "<b>")))
			assert.NotRegexp(t, "[<>]", rest)
			assert.Equal(t, text.Title+"\n"+text.Body, plain(rest))
		})
	}
}

func TestDeliver_Mattermost(t *testing.T) {
	body, text := sent(t, "mattermost", sampleURLs["mattermost"], trickyName, trickyMessage)
	shown, _ := jsonBody(t, body)["text"].(string)
	assert.Contains(t, shown, "<"+zeroWidthSpace+"!channel>", "Mattermost expands this even in code")
	assert.Equal(t, "````\n"+text.Title+"\n"+text.Title+"\n"+text.Body+"\n````", strings.ReplaceAll(shown, zeroWidthSpace, ""))
	assert.False(t, slackSyntax.MatchString(shown))
}

func TestDeliver_RocketChat(t *testing.T) {
	body, text := sent(t, "rocketchat", sampleURLs["rocketchat"], trickyName, trickyMessage)
	shown, _ := jsonBody(t, body)["text"].(string)
	assert.Contains(t, shown, "@"+zeroWidthSpace+"all")
	assert.Contains(t, shown, "@"+zeroWidthSpace+"here")
	assert.Equal(t, "```\n"+text.Title+"\n"+text.Body+"\n```", strings.ReplaceAll(shown, zeroWidthSpace, ""))
	assert.Equal(t, 2, strings.Count(shown, "```"), "only the fences")
}

func TestDeliver_Zulip(t *testing.T) {
	body, text := sent(t, "zulip", sampleURLs["zulip"], trickyName, trickyMessage)
	form, err := url.ParseQuery(body)
	require.NoError(t, err)
	content := form.Get("content")
	assert.True(t, strings.HasPrefix(content, "````text\n"), content)
	assert.True(t, strings.HasSuffix(content, "\n"+text.Title+"\n"+text.Body+"\n````"), content)
	assert.Equal(t, "ops", form.Get("to"))
	assert.Equal(t, "amp", form.Get("topic"))
}

func TestDeliver_OtherServicesGetTheTextAsItIs(t *testing.T) {
	body, text := sent(t, "ntfy", sampleURLs["ntfy"], trickyName, trickyMessage)
	assert.Equal(t, text.Title+"\n"+text.Body, body)
}

func TestEncodingClientPassesOnWhatItDoesNotKnow(t *testing.T) {
	for _, s := range offered {
		if s.encode == nil {
			continue
		}
		for _, body := range []string{"", "null", "[1]", "plain%zz"} {
			var c capture
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://chat.example.com/x", strings.NewReader(body))
			require.NoError(t, err)
			res, err := encodingClient{next: &c, encode: s.encode}.Do(req)
			require.NoError(t, err)
			require.NoError(t, res.Body.Close())
			assert.Equal(t, body, c.body, s.ID)
		}
	}
}
