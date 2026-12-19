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
import { describe, expect, it } from "vitest";
import { markdownToPlainText } from "./markdownText";

describe("markdownToPlainText", () => {
  it("drops heading, emphasis, code and list marks", () => {
    expect(
      markdownToPlainText("# Travel planner\n\nBooks **flights** and _hotels_ with `search`.\n\n- fast\n- cheap"),
    ).toBe("Travel planner\n\nBooks flights and hotels with search.\n\nfast\ncheap");
  });

  it("keeps a link's text and an image's alt text", () => {
    expect(markdownToPlainText("See [the docs](https://x.test) ![logo](a.png)")).toBe("See the docs logo");
  });

  it("drops HTML tags, quotes and fences", () => {
    expect(markdownToPlainText("> quoted <b>bold</b>\n```js\ncode()\n```")).toBe("quoted bold\ncode()");
  });

  it("leaves snake_case and arithmetic alone", () => {
    expect(markdownToPlainText("Uses my_tool_name and 2 * 3 * 4")).toBe("Uses my_tool_name and 2 * 3 * 4");
  });

  it("keeps code as written", () => {
    expect(markdownToPlainText("Call `__init__` or ``a `b` c``")).toBe("Call __init__ or a `b` c");
    expect(markdownToPlainText("```\n~~~literal\n**bold**\n```\nafter")).toBe("~~~literal\n**bold**\nafter");
  });

  it("keeps a destination's parentheses out of the text", () => {
    expect(markdownToPlainText("See [docs](https://x.test/a_(b)) and ![logo](a(1).png)")).toBe("See docs and logo");
  });

  it("keeps a \"<\" that starts no tag, and an autolink's address", () => {
    expect(markdownToPlainText("2 < 3 and 4 > 1")).toBe("2 < 3 and 4 > 1");
    expect(markdownToPlainText("Visit <https://x.test/my_docs> or <ops@x.test>")).toBe(
      "Visit https://x.test/my_docs or ops@x.test",
    );
  });

  it("respects escapes, <...> destinations and quoted titles in a link", () => {
    expect(markdownToPlainText("See [docs](a\\)b) now")).toBe("See docs now");
    expect(markdownToPlainText('See [docs](https://x.test "a (title") now')).toBe("See docs now");
    expect(markdownToPlainText("See [docs](<a b)c>) now")).toBe("See docs now");
    expect(markdownToPlainText("See [docs](u (a title)) now")).toBe("See docs now");
    // As in CommonMark, a title needs a destination before it; <> is an empty one.
    expect(markdownToPlainText('See [docs]( "a title") now')).toBe('See [docs]( "a title") now');
    expect(markdownToPlainText('See [docs](<> "a title") now')).toBe("See docs now");
    expect(markdownToPlainText('[x](a(b) "t") and [y](a(b "t")')).toBe('x and [y](a(b "t")');
    expect(markdownToPlainText("[![logo](a.png)](https://x.test) and [a [b] c](u)")).toBe("logo and a [b] c");
  });

  it("leaves no placeholder when a code span runs around a fenced block", () => {
    const text = markdownToPlainText("`before\n```\nmy_tool\n```\nafter`");
    expect(text).toBe("before\nmy_tool\nafter");
    expect(text).not.toMatch(/\uE000/);
  });

  it("keeps the text of nested links", () => {
    expect(markdownToPlainText("[[[x](u)](v)](w) and [a ![b](i.png) c](u)")).toBe("x and a b c");
  });

  it("keeps a code span inside an autolink, and an autolink inside code, as written", () => {
    expect(markdownToPlainText("<https://x.test/`my_tool`>")).toBe("https://x.test/`my_tool`");
    expect(markdownToPlainText("`<https://x.test>`")).toBe("<https://x.test>");
  });

  it.each([
    ["unmatched \"<\"", "<a ".repeat(20000)],
    ["unmatched \"[\"", "[".repeat(20000)],
    ["an email autolink with no \">\"", `<ops@${".".repeat(20000)}`],
    ["unclosed code spans", "``x ".repeat(20000)],
    ["link openers with no close", "[a](b".repeat(5000)],
    ["deeply nested links", `${"[".repeat(5000)}x${"](u)".repeat(5000)}`],
    ["link openers with long runs and no close", `[a](${"b".repeat(100)}`.repeat(200)],
    ["unclosed backtick runs of many lengths", Array.from({ length: 400 }, (_, k) => "`".repeat(k + 1)).join(" ")],
  ])("reads %s quickly", (_, input) => {
    const started = performance.now();
    markdownToPlainText(input);
    expect(performance.now() - started).toBeLessThan(500);
  });

  it("joins lines when asked", () => {
    expect(markdownToPlainText("## Title\n\nLine one\nLine two", { oneLine: true })).toBe("Title Line one Line two");
  });
});
