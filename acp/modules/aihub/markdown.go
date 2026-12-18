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

package aihub

import (
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

// markdownAutolink matches the Markdown autolinks <https://…>, <http://…>,
// <mailto:…> and <user@example.com>. Other schemes (javascript:, data:, …)
// are not matched, so they are removed like any other tag.
var markdownAutolink = regexp.MustCompile(
	`(?i)^<(?:(?:https?://|mailto:)[^\s<>]+|[a-z0-9.!#$%&'*+/=?^_{|}~-]+@[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)+)>$`,
)

// dropContentTags lose their content as well as their tags, as on Platform API.
var dropContentTags = map[string]bool{"script": true, "style": true}

// rawTextTags are other elements whose content the HTML tokenizer returns as
// plain text, markup included (<textarea><script>… is one text token; an
// unclosed <title> or <plaintext> runs to the end of the input). Their text
// is stripped in turn, so it keeps its words but loses its tags.
var rawTextTags = map[string]bool{
	"textarea": true, "title": true, "xmp": true, "iframe": true,
	"noembed": true, "noframes": true, "noscript": true, "plaintext": true,
}

// maxStripDepth bounds the nesting of raw-text elements stripped in turn.
const maxStripDepth = 8

// stripEmbeddedHTML removes HTML embedded in a landing page's Markdown before
// it is stored, as Platform API does: tags go and their text stays, the
// content of <script> and <style> goes too, comments go, and Markdown syntax
// and autolinks stay. It is defense in depth: the portal encodes what it
// renders as well.
func stripEmbeddedHTML(markdown string) string {
	for range maxStripPasses {
		stripped := stripHTML(markdown, 0)
		if stripped == markdown {
			return stripped
		}
		// Text on both sides of a removed tag can join into a new one
		// (<<b>script> becomes <script>), so it is read again.
		markdown = stripped
	}
	// Only markup built to survive gets here: none of it stays a tag.
	return strings.ReplaceAll(markdown, "<", "&lt;")
}

// maxStripPasses bounds how often a page is read again for tags its own stripping made.
const maxStripPasses = 8

func stripHTML(markdown string, depth int) string {
	if !strings.ContainsAny(markdown, "<>") {
		return markdown
	}
	if depth > maxStripDepth {
		return ""
	}
	var b strings.Builder
	tokenizer := html.NewTokenizer(strings.NewReader(markdown))
	skipDepth := 0
	skipTag := ""
	rawText := false
	for {
		tokenType := tokenizer.Next()
		if (tokenType == html.StartTagToken || tokenType == html.SelfClosingTagToken) && skipDepth == 0 {
			if raw := string(tokenizer.Raw()); markdownAutolink.MatchString(raw) {
				b.WriteString(raw)
				continue
			}
		}
		afterRawTag := rawText
		rawText = false
		switch tokenType {
		case html.ErrorToken:
			return b.String()
		case html.TextToken:
			switch {
			case skipDepth > 0:
			case afterRawTag:
				b.WriteString(stripHTML(string(tokenizer.Raw()), depth+1))
			default:
				b.Write(tokenizer.Raw())
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			// A self-closing <script/> still opens a raw-text block in HTML.
			name, _ := tokenizer.TagName()
			tag := string(name)
			switch {
			case dropContentTags[tag]:
				if skipDepth == 0 {
					skipTag = tag
				}
				skipDepth++
			case rawTextTags[tag] && skipDepth == 0:
				rawText = true
			}
		case html.EndTagToken:
			name, _ := tokenizer.TagName()
			if skipDepth > 0 && string(name) == skipTag {
				skipDepth--
			}
		default:
			// Comments and doctypes are dropped.
		}
	}
}
