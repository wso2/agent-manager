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


/** Characters a radar axis label keeps on one line before it wraps at a space. */
const LINE_CHARS = 12;

/**
 * An axis label as up to two lines, broken at spaces, so a long evaluator name fits beside
 * the chart instead of running past its edge. A second line that is still too long ends in "…".
 */
export function radarLabelLines(label: string, lineChars = LINE_CHARS): string[] {
  // A trailing status, such as "(no scores)", keeps its own line; the name is shortened instead.
  const status = /^(.+?)\s+(\([^()]+\))$/.exec(label.trim());
  if (status) {
    const name = status[1];
    return [name.length > lineChars ? `${name.slice(0, lineChars - 1).trimEnd()}…` : name, status[2]];
  }
  const words = label.trim().split(/\s+/).filter(Boolean);
  const lines: string[] = [];
  for (const word of words) {
    const last = lines.length - 1;
    if (last >= 0 && `${lines[last]} ${word}`.length <= lineChars) lines[last] += ` ${word}`;
    else lines.push(word);
  }
  if (lines.length <= 2) return lines;
  const second = lines.slice(1).join(" ");
  return [lines[0], second.length > lineChars + 3 ? `${second.slice(0, lineChars)}…` : second];
}

type TickProps = {
  x?: number;
  y?: number;
  textAnchor?: "start" | "middle" | "end" | "inherit";
  payload?: { value?: unknown };
};

/** A polar angle axis tick that wraps its label (see radarLabelLines). */
export function RadarAxisTick({ x = 0, y = 0, textAnchor = "middle", payload, fill }: TickProps & { fill: string }) {
  const label = String(payload?.value ?? "");
  const lines = radarLabelLines(label);
  // Centred on the tick point: a two-line label starts half a line above it.
  const firstDy = lines.length > 1 ? "-0.35em" : "0.35em";
  return (
    <text x={x} y={y} textAnchor={textAnchor} fill={fill} fontSize={12}>
      <title>{label}</title>
      {lines.map((line, i) => (
        <tspan key={i} x={x} dy={i === 0 ? firstDy : "1.2em"}>
          {line}
        </tspan>
      ))}
    </text>
  );
}
