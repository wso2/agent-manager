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

/** The longest link destination looked for: longer runs are left as written. */
const MAX_DESTINATION = 1000;
/** How deep a destination may nest parentheses, as in CommonMark: deeper is not a link. */
const MAX_PAREN_DEPTH = 32;

/**
 * Where a link's "(...)" that starts at `start` (just after its "(") ends, just past its ")",
 * or -1. As in CommonMark: a destination is a <...> run, or a run with no unescaped space
 * whose parentheses balance, nested at most 32 deep; a quoted or parenthesised title may
 * follow it after a space.
 */
function destinationEnd(line: string, start: number): number {
  const limit = Math.min(line.length, start + MAX_DESTINATION);
  const isSpace = (c: string | undefined) => c === " " || c === "\t";
  let i = start;
  while (i < limit && isSpace(line[i])) i++;
  // A quote after a space is a title with no destination before it.
  const titleFirst = i > start && (line[i] === '"' || line[i] === "'");
  if (titleFirst) {
    // Nothing to read: the title is read below.
  } else if (line[i] === "<") {
    while (++i < limit && line[i] !== ">" && line[i] !== "<") if (line[i] === "\\") i++;
    if (line[i] !== ">") return -1;
    i++;
  } else {
    let depth = 0;
    for (; i < limit && !isSpace(line[i]); i++) {
      const c = line[i];
      if (c === "\\") {
        i++;
      } else if (c === "(") {
        if (++depth > MAX_PAREN_DEPTH) return -1;
      } else if (c === ")") {
        if (depth === 0) break;
        depth--;
      }
    }
    // A bare destination's parentheses must balance before any title.
    if (depth !== 0) return -1;
  }
  while (i < limit && isSpace(line[i])) i++;
  const close = { '"': '"', "'": "'", "(": ")" }[line[i] ?? ""];
  if (close && isSpace(line[i - 1])) {
    while (++i < limit && line[i] !== close) if (line[i] === "\\") i++;
    if (line[i] !== close) return -1;
    i++;
    while (i < limit && isSpace(line[i])) i++;
  }
  return line[i] === ")" ? i + 1 : -1;
}

/**
 * One line's links and images as their text, in one pass: each "]" closes the latest open "[",
 * so a run of unmatched brackets is read once. A link's marks (its "[" or "![" and its
 * "](...)") are dropped and its text kept, so a link around others keeps their text too,
 * without reading it again.
 */
function dropLineLinks(line: string): string {
  const opens: number[] = [];
  const marks: { from: number; to: number }[] = [];
  for (let i = 0; i < line.length; i++) {
    const c = line[i];
    if (c === "\\") {
      i++;
    } else if (c === "[") {
      opens.push(i);
    } else if (c === "]" && opens.length > 0) {
      const open = opens.pop() as number;
      const end = line[i + 1] === "(" ? destinationEnd(line, i + 2) : -1;
      if (end < 0) continue;
      marks.push({ from: line[open - 1] === "!" ? open - 1 : open, to: open + 1 });
      marks.push({ from: i, to: end });
      i = end - 1;
    }
  }
  marks.sort((a, b) => a.from - b.from);
  let out = "";
  let from = 0;
  for (const mark of marks) {
    out += line.slice(from, mark.from);
    from = mark.to;
  }
  return out + line.slice(from);
}

/** Links and images as their text, the destination dropped. */
function dropLinkDestinations(text: string): string {
  return text.split("\n").map(dropLineLinks).join("\n");
}

/** An autolink's address: a URL with a scheme, or an email address. */
function isAutolink(address: string): boolean {
  return /^(?:https?|mailto|ftp):\S*$/i.test(address) ||
    /^[^@\s]+@[^@\s.]+(?:\.[^@\s.]+)+$/.test(address);
}

/**
 * Code spans and autolinks swapped for placeholders, in one left-to-right pass, so whichever
 * starts first wins and neither is read again inside the other. A code span closes on a run of
 * as many backticks as opened it; an autolink is the text up to the next ">", with no space
 * or "<" before it.
 */
function keepCodeAndAutolinks(text: string, keep: (kept: string) => string): string {
  let out = "";
  // Every backtick run's start, by its length, read once: a run is closed by the next run of
  // its length, found by moving that length's cursor forward, so no lookup scans the text.
  const runs = new Map<number, number[]>();
  for (let j = text.indexOf("`"); j >= 0; j = text.indexOf("`", j)) {
    let m = 1;
    while (text[j + m] === "`") m++;
    const starts = runs.get(m) ?? [];
    starts.push(j);
    runs.set(m, starts);
    j += m;
  }
  const cursor = new Map<number, number>();
  const nextRun = (length: number, after: number) => {
    const starts = runs.get(length) ?? [];
    let k = cursor.get(length) ?? 0;
    while (k < starts.length && starts[k] <= after) k++;
    cursor.set(length, k);
    return k < starts.length ? starts[k] : -1;
  };
  let i = 0;
  while (i < text.length) {
    const c = text[i];
    if (c === "`") {
      let n = 1;
      while (text[i + n] === "`") n++;
      const close = nextRun(n, i);
      if (close >= 0) {
        out += keep(text.slice(i + n, close));
        i = close + n;
      } else {
        out += text.slice(i, i + n);
        i += n;
      }
    } else if (c === "<") {
      let end = i + 1;
      while (end < text.length && !/[\s<>]/.test(text[end])) end++;
      const address = text.slice(i + 1, end);
      if (text[end] === ">" && isAutolink(address)) {
        out += keep(address);
        i = end + 1;
      } else {
        out += c;
        i++;
      }
    } else {
      out += c;
      i++;
    }
  }
  return out;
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
  let text = keepCodeAndAutolinks(keepFencedCode(markdown.replace(/\uE000/g, ""), keep), keep)
    // A tag goes; its scan stops at the next "<".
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
    .trim();
  // A kept piece may hold one kept before it (a code span around a fenced block), so restore
  // until none is left; each pass only puts back earlier pieces, so it ends.
  for (let before = ""; before !== text; ) {
    before = text;
    text = text.replace(KEPT, (_, i: string) => kept[Number(i)]);
  }
  return oneLine ? text.replace(/\s+/g, " ").trim() : text;
}
