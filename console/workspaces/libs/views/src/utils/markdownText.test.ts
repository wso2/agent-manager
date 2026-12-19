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
    expect(markdownToPlainText("> quoted <b>bold</b>\n```js\ncode()\n```")).toBe("quoted bold\n\ncode()");
  });

  it("leaves snake_case and arithmetic alone", () => {
    expect(markdownToPlainText("Uses my_tool_name and 2 * 3 * 4")).toBe("Uses my_tool_name and 2 * 3 * 4");
  });

  it("joins lines when asked", () => {
    expect(markdownToPlainText("## Title\n\nLine one\nLine two", { oneLine: true })).toBe("Title Line one Line two");
  });
});
