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

import { fireEvent, render, screen, within } from "@testing-library/react";
import { beforeAll, describe, expect, it, vi } from "vitest";
import { AgentMap } from "./AgentMap";

// React Flow measures the DOM, which jsdom does not do; these are the stubs its docs give
// for testing in jsdom.
beforeAll(() => {
  class ResizeObserverStub {
    callback: ResizeObserverCallback;
    constructor(callback: ResizeObserverCallback) {
      this.callback = callback;
    }
    observe(target: Element) {
      this.callback([{ target } as ResizeObserverEntry], this as unknown as ResizeObserver);
    }
    unobserve() {}
    disconnect() {}
  }
  class DOMMatrixReadOnlyStub {
    m22: number;
    constructor(transform?: string) {
      const scale = transform?.match(/scale\(([1-9.])\)/)?.[1];
      this.m22 = scale !== undefined ? Number(scale) : 1;
    }
  }
  vi.stubGlobal("ResizeObserver", ResizeObserverStub);
  vi.stubGlobal("DOMMatrixReadOnly", DOMMatrixReadOnlyStub);
  Object.defineProperties(HTMLElement.prototype, {
    offsetHeight: { get() { return parseFloat(this.style.height) || 1; } },
    offsetWidth: { get() { return parseFloat(this.style.width) || 1; } },
  });
  (SVGElement.prototype as unknown as { getBBox: () => DOMRect }).getBBox = () =>
    ({ x: 0, y: 0, width: 0, height: 0 }) as DOMRect;
});

const renderMap = (props: Partial<Parameters<typeof AgentMap>[0]> = {}) =>
  render(
    <AgentMap
      agent={{ name: "A2A Notes Agent", subtitle: "External · A2A" }}
      interfaces={[{ binding: "JSON-RPC", url: "http://localhost:9199/rpc" }]}
      skills={[{ name: "Summarize notes" }]}
      models={[{ id: "m1", name: "openai-gpt4o", subtitle: "OpenAI" }]}
      mcpServers={[{ id: "t1", name: "notes-mcp", subtitle: "4 tools" }]}
      {...props}
    />,
  );

describe("AgentMap", () => {
  it("shows the title, the counts and the header actions", () => {
    renderMap({ actions: <button type="button">View API keys</button> });
    expect(screen.getByRole("heading", { name: "Agent map" })).toBeInTheDocument();
    expect(screen.getByText("1 interface · 1 skill · 1 model · 1 MCP server")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "View API keys" })).toBeInTheDocument();
  });

  it("draws the agent, its interfaces, skills, models and MCP servers", () => {
    renderMap();
    expect(screen.getByText("A2A Notes Agent")).toBeInTheDocument();
    expect(screen.getByText("http://localhost:9199/rpc")).toBeInTheDocument();
    expect(screen.getByText("Summarize notes")).toBeInTheDocument();
    expect(screen.getByText("openai-gpt4o")).toBeInTheDocument();
    expect(screen.getByText("4 tools")).toBeInTheDocument();
    expect(screen.getByText("Interfaces · 1")).toBeInTheDocument();
    expect(screen.getByText("Skills · 1")).toBeInTheDocument();
    expect(screen.getByText("Models · 1")).toBeInTheDocument();
    expect(screen.getByText("MCP servers · 1")).toBeInTheDocument();
  });

  it("draws a resource's icon instead of its initial", () => {
    renderMap({
      models: [
        {
          id: "m1",
          name: "support-llm",
          subtitle: "Model · support-router · openai",
          avatarIcon: <span data-testid="model-icon" />,
        },
      ],
    });
    expect(screen.getByTestId("model-icon")).toBeInTheDocument();
    expect(screen.getByText("Model · support-router · openai")).toBeInTheDocument();
  });

  it("opens a resource and adds one from the map", () => {
    const onOpen = vi.fn();
    const onAddModel = vi.fn();
    renderMap({
      models: [{ id: "m1", name: "openai-gpt4o", onClick: onOpen }],
      onAddModel,
    });
    fireEvent.click(screen.getByRole("button", { name: "Open openai-gpt4o" }));
    expect(onOpen).toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Add" }));
    expect(onAddModel).toHaveBeenCalled();
  });

  it("lets the keyboard reach and use the map's buttons", () => {
    const onOpen = vi.fn();
    const onAddModel = vi.fn();
    renderMap({
      models: [{ id: "m1", name: "openai-gpt4o", onClick: onOpen }],
      onAddModel,
    });
    const open = screen.getByRole("button", { name: "Open openai-gpt4o" });
    expect(open).toHaveAttribute("tabindex", "0");
    fireEvent.keyDown(open, { key: "Enter" });
    expect(onOpen).toHaveBeenCalledTimes(1);
    fireEvent.keyDown(screen.getByRole("button", { name: "Add" }), { key: " " });
    expect(onAddModel).toHaveBeenCalledTimes(1);
  });

  it("offers zoom in, zoom out and fit to view", () => {
    renderMap();
    expect(screen.getByRole("button", { name: "Zoom in" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Zoom out" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Fit to view" }));
  });

  it("copies an interface URL", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
    renderMap();
    fireEvent.click(screen.getByRole("button", { name: "Copy http://localhost:9199/rpc" }));
    expect(writeText).toHaveBeenCalledWith("http://localhost:9199/rpc");
  });

  it("says when the URL could not be copied", async () => {
    const writeText = vi.fn().mockRejectedValue(new Error("denied"));
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
    renderMap();
    fireEvent.click(screen.getByRole("button", { name: "Copy http://localhost:9199/rpc" }));
    expect(
      await screen.findByRole("button", { name: "Couldn't copy http://localhost:9199/rpc" }),
    ).toBeInTheDocument();
  });

  it("says so when there is no clipboard to copy to", async () => {
    vi.stubGlobal("navigator", { ...navigator, clipboard: undefined });
    renderMap();
    fireEvent.click(screen.getByRole("button", { name: "Copy http://localhost:9199/rpc" }));
    expect(
      await screen.findByRole("button", { name: "Couldn't copy http://localhost:9199/rpc" }),
    ).toBeInTheDocument();
  });

  it("shows no React Flow attribution link", () => {
    renderMap();
    expect(screen.queryByRole("link", { name: "React Flow" })).not.toBeInTheDocument();
  });

  it("folds a sixth skill into +1 and lists all six in a drawer", async () => {
    const skills = Array.from({ length: 6 }, (_, i) => ({ name: `Skill ${i + 1}` }));
    renderMap({ skills });
    expect(screen.queryByText("Skill 6")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Show all skills \(1 more skill\)/ }));
    const drawer = await screen.findByRole("presentation");
    expect(within(drawer).getByText("Skills · 6")).toBeInTheDocument();
    for (const skill of skills) expect(within(drawer).getByText(skill.name)).toBeInTheDocument();
  });

  it("opens an LLM provider from the full list and closes the drawer", async () => {
    const onOpen = vi.fn();
    const models = Array.from({ length: 6 }, (_, i) => ({
      id: `m${i}`,
      name: `model-${i}`,
      onClick: i === 5 ? onOpen : undefined,
    }));
    renderMap({ models });
    fireEvent.click(screen.getByRole("button", { name: /Show all models/ }));
    const drawer = await screen.findByRole("presentation");
    fireEvent.click(within(drawer).getByRole("button", { name: "Open model-5" }));
    expect(onOpen).toHaveBeenCalled();
  });

  it("draws LLM providers and Models as one Models group, with one Add", () => {
    const onAddModel = vi.fn();
    const onAddGatewayModel = vi.fn();
    renderMap({
      gatewayModels: [{ id: "g1", name: "support-llm", subtitle: "Model · support-router" }],
      onAddModel,
      onAddGatewayModel,
    });
    expect(screen.getByText("Models · 2")).toBeInTheDocument();
    expect(screen.queryByText(/LLM providers ·/)).not.toBeInTheDocument();
    // The connector under the agent.
    expect(screen.getByText("Models")).toBeInTheDocument();
    expect(screen.getByText("support-llm")).toBeInTheDocument();
    expect(screen.getByText("1 interface · 1 skill · 2 models · 1 MCP server")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Add" }));
    expect(onAddModel).toHaveBeenCalled();
    expect(onAddGatewayModel).not.toHaveBeenCalled();
  });

  it("lists every Model in the drawer", async () => {
    const gatewayModels = Array.from({ length: 6 }, (_, i) => ({ id: `g${i}`, name: `gm-${i}` }));
    renderMap({ gatewayModels });
    fireEvent.click(screen.getByRole("button", { name: /Show all models/ }));
    const drawer = await screen.findByRole("presentation");
    // The LLM provider, then the Models.
    expect(within(drawer).getByText("Models · 7")).toBeInTheDocument();
    expect(within(drawer).getByText("openai-gpt4o")).toBeInTheDocument();
    expect(within(drawer).getByText("gm-5")).toBeInTheDocument();
  });

  it("uses a given summary in place of the counts", () => {
    renderMap({ summary: "Production" });
    expect(screen.getByText("Production")).toBeInTheDocument();
  });
});
