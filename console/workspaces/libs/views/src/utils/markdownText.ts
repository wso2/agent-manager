/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs LLC licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

// Code is kept as written: each piece is swapped for a placeholder while the other marks are
// removed, then put back.
const KEEP = "\uE000";
const KEPT = /\uE000(\d+)\uE000/g;

/** Fenced code blocks: their lines kept as code, the fences dropped. */
function keepFencedCode(markdown: string, keep: (code: string) => string): string {
  const out: string[] = [];
  let fence: { char: string; length: number } | null = null;
  for (const line of markdown.split("\n")) {
    const m = /^[ \t]{0,3}(`{3,}|~{3,})(.*)$/.exec(line);
    if (!fence) {
      // An info string after a backtick fence may not hold a backtick.
      if (m && !(m[1][0] === "`" && m[2].includes("`"))) {
        fence = { char: m[1][0], length: m[1].length };
      } else {
        out.push(line);
      }
    } else if (m && m[1][0] === fence.char && m[1].length >= fence.length && !m[2].trim()) {
      // It closes only with its own character, at least as long, and nothing after.
      fence = null;
    } else {
      out.push(keep(line));
    }
  }
  return out.join("\n");
}

/** Links and images as their text, the destination dropped even when it holds parentheses. */
function dropLinkDestinations(text: string): string {
  const opener = /!?\[([^\]\n]*)\]\(/g;
  let out = "";
  let from = 0;
  for (let m = opener.exec(text); m; m = opener.exec(text)) {
    let i = opener.lastIndex;
    let depth = 1;
    for (; i < text.length && depth > 0 && text[i] !== "\n"; i++) {
      if (text[i] === "(") depth++;
      else if (text[i] === ")") depth--;
    }
    if (depth !== 0) continue;
    out += text.slice(from, m.index) + m[1];
    from = i;
    opener.lastIndex = i;
  }
  return out + text.slice(from);
}

/**
 * A Markdown description as plain text, for places that show it as a summary (a page header,
 * a card): images become their alt text, links their text, autolinks their address, and
 * heading, quote, list, emphasis and code marks and HTML tags are dropped; code is kept as
 * written, and so is a "<" that starts no tag. Line breaks are kept; `oneLine` joins them.
 */
export function markdownToPlainText(markdown: string, { oneLine = false } = {}): string {
  const kept: string[] = [];
  const keep = (code: string) => `${KEEP}${kept.push(code) - 1}${KEEP}`;
  let text = keepFencedCode(markdown.replace(/\uE000/g, ""), keep)
    // A code span: as many backticks close it as opened it.
    .replace(/(?<!`)(`+)(?!`)([\s\S]*?[^`])\1(?!`)/g, (_, _ticks, code: string) => keep(code))
    // An autolink keeps its address; a tag goes. Neither scans past the next "<".
    .replace(
      /<((?:https?|mailto|ftp):[^\s<>]*|[^\s<>@]+@[^\s<>@]+\.[^\s<>]+)>/gi,
      (_, link: string) => keep(link),
    )
    .replace(/<\/?[A-Za-z][A-Za-z0-9-]*(?:\s[^<>]*)?\/?>|<!--[^<>]*-->/g, "");
  text = dropLinkDestinations(text)
    .replace(/^[ \t]{0,3}#{1,6}[ \t]+/gm, "")
    .replace(/^[ \t]{0,3}>[ \t]?/gm, "")
    .replace(/^[ \t]*(?:[-*+]|\d+[.)])[ \t]+/gm, "")
    .replace(/^[ \t]*([-*_])([ \t]*\1){2,}[ \t]*$/gm, "")
    .replace(/(\*\*|__)(.+?)\1/g, "$2")
    .replace(/(^|[^\w*])([*_])(?!\s)([^*_\n]+?)(?<!\s)\2(?=[^\w*]|$)/g, "$1$3")
    .replace(/~~(.+?)~~/g, "$1")
    .replace(/\n{3,}/g, "\n\n")
    .trim()
    .replace(KEPT, (_, i: string) => kept[Number(i)]);
  return oneLine ? text.replace(/\s+/g, " ").trim() : text;
}
