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

import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import type { ExternalComponentModule } from "@agent-management-platform/views";
import { PLUGIN_MOUNT_POINTS } from "@agent-management-platform/types";

const panelsByMount: Record<string, ExternalComponentModule[]> = {};
vi.mock("@agent-management-platform/views", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@agent-management-platform/views")>()),
  useExternalComponentModulesByMountPoint: (mount: string) => panelsByMount[mount] ?? [],
}));

import { DonutIcon, getDonutColorForPercent } from "./DonutIcon";
import { OverviewPanels } from "./OverviewPanels";
import { useAgentOverviewActions } from "./AgentOverviewActions";
import type { AgentOverviewActionProps } from "./panelProps";
import { useSetupAgentDrawer } from "../setupAgent";
import { SectionHeader, UppercaseCaptionLabel } from "./SectionHeader";

const panel = (
  name: string,
  width?: "half" | "full" | "main" | "side",
  row?: string,
  card?: string,
): ExternalComponentModule =>
  ({
    moduleName: name,
    kind: "component",
    width,
    row,
    card,
    component: ((props: { agentId: string }) => (
      <div data-testid="panel">{`${name}:${props.agentId}`}</div>
    )) as never,
  }) as unknown as ExternalComponentModule;

describe("OverviewPanels", () => {
  it("pairs consecutive half-width panels into rows and passes props", () => {
    panelsByMount.overview = [
      panel("a", "half"),
      panel("b", "half"),
      panel("c", "full"),
      panel("d", "half"),
      panel("e"),
    ];
    const { container } = render(<OverviewPanels mountPoint="overview" props={{ agentId: "ag" }} />);
    expect(screen.getAllByTestId("panel").map((p) => p.textContent)).toEqual([
      "a:ag",
      "b:ag",
      "c:ag",
      "d:ag",
      "e:ag",
    ]);
    // a+b share a row at half width; the lone half panel d gets a full row.
    const halfCells = container.querySelectorAll(".MuiGrid-grid-md-6");
    expect(halfCells).toHaveLength(2);
    expect(halfCells[0]).toHaveTextContent("a:ag");
    expect(container.querySelectorAll(".MuiGrid-grid-md-12")[0]).toHaveTextContent("d:ag");
    // Full-width panels render without a grid wrapper.
    expect(screen.getByText("c:ag").parentElement).toBe(container);
  });

  it("puts a run of main panels and the side panels after it in one row", () => {
    panelsByMount.overview = [
      panel("cost", "main"),
      panel("id", "side"),
      panel("checklist", "main"),
      panel("map", "main"),
      panel("evals", "side"),
      panel("traces", "side"),
      panel("other", "side"),
      panel("last"),
    ];
    const { container } = render(<OverviewPanels mountPoint="overview" props={{ agentId: "ag" }} />);
    const rows = screen.getAllByTestId("overview-split-row");
    // cost | id, then checklist+map | evals+traces, then a side-only row for "other".
    expect(rows).toHaveLength(2);
    const text = (el: Element, id: string) =>
      Array.from(el.querySelectorAll(`[data-testid="${id}"] [data-testid="panel"]`)).map(
        (p) => p.textContent,
      );
    expect(text(rows[0], "overview-main-column")).toEqual(["cost:ag"]);
    expect(text(rows[0], "overview-side-column")).toEqual(["id:ag"]);
    expect(text(rows[1], "overview-main-column")).toEqual(["checklist:ag", "map:ag"]);
    expect(text(rows[1], "overview-side-column")).toEqual(["evals:ag", "traces:ag", "other:ag"]);
    expect(screen.getByText("last:ag").parentElement).toBe(container);
  });

  it("keeps named rows apart when one of their panels is missing", () => {
    // No Agent ID panel: Cost keeps its own row instead of joining the checklist's.
    panelsByMount.overview = [
      panel("cost", "main", "summary"),
      panel("checklist", "main", "activity"),
      panel("map", "main", "activity"),
      panel("evals", "side", "activity"),
      panel("traces", "side", "activity"),
    ];
    render(<OverviewPanels mountPoint="overview" props={{ agentId: "ag" }} />);
    const rows = screen.getAllByTestId("overview-split-row");
    expect(rows).toHaveLength(2);
    expect(rows[0]).toHaveTextContent("cost:ag");
    expect(rows[0].querySelector('[data-testid="overview-side-column"]')).toBeNull();
    expect(rows[1]).toHaveTextContent("checklist:agmap:agevals:agtraces:ag");
  });

  it("gives each side panel a card, and shares one among those naming it", () => {
    panelsByMount.overview = [
      panel("cost", "side", "activity"),
      panel("id", "side", "activity"),
      panel("map", "main", "activity"),
      panel("evals", "side", "activity", "signals"),
      panel("traces", "side", "activity", "signals"),
    ];
    render(<OverviewPanels mountPoint="overview" props={{ agentId: "ag" }} />);
    expect(screen.getAllByTestId("overview-split-row")).toHaveLength(1);
    expect(screen.getByTestId("overview-main-column")).toHaveTextContent("map:ag");
    const cards = screen.getAllByTestId("overview-side-card").map((c) => c.textContent);
    expect(cards).toEqual(["cost:ag", "id:ag", "evals:agtraces:ag"]);
  });

  it("starts a new row when a main panel follows side panels", () => {
    panelsByMount.overview = [panel("a", "side"), panel("b", "main"), panel("c", "side")];
    render(<OverviewPanels mountPoint="overview" props={{ agentId: "ag" }} />);
    const rows = screen.getAllByTestId("overview-split-row");
    expect(rows).toHaveLength(2);
    expect(rows[0].querySelector('[data-testid="overview-main-column"]')).toBeNull();
    expect(rows[1]).toHaveTextContent("b:agc:ag");
  });

  it("renders nothing for an empty mount point", () => {
    const { container } = render(<OverviewPanels mountPoint="nothing" props={{}} />);
    expect(container).toBeEmptyDOMElement();
  });
});

describe("useAgentOverviewActions", () => {
  const actionProps: AgentOverviewActionProps = {
    orgId: "o", projectId: "p", agentId: "a", envId: "dev", external: true, variant: "outlined",
  };
  const action = (name: string): ExternalComponentModule =>
    ({
      moduleName: name,
      kind: "component",
      component: ((props: AgentOverviewActionProps) => (
        <button type="button">{`${name}:${props.agentId}:${props.variant}`}</button>
      )) as never,
    }) as unknown as ExternalComponentModule;
  const Host = () => <div data-testid="host">{useAgentOverviewActions(actionProps) ?? "none"}</div>;

  it("renders the contributed buttons in order, with the header's props", () => {
    panelsByMount[PLUGIN_MOUNT_POINTS.agentOverviewActions] = [action("x"), action("y")];
    render(<Host />);
    expect(screen.getAllByRole("button").map((b) => b.textContent)).toEqual([
      "x:a:outlined",
      "y:a:outlined",
    ]);
  });

  it("is null when no module contributes one", () => {
    panelsByMount[PLUGIN_MOUNT_POINTS.agentOverviewActions] = [];
    render(<Host />);
    expect(screen.getByTestId("host")).toHaveTextContent("none");
  });

  it("is null for a platform-hosted agent", () => {
    panelsByMount[PLUGIN_MOUNT_POINTS.agentOverviewActions] = [action("x")];
    const Internal = () => (
      <div data-testid="host">
        {useAgentOverviewActions({ ...actionProps, external: false }) ?? "none"}
      </div>
    );
    render(<Internal />);
    expect(screen.getByTestId("host")).toHaveTextContent("none");
  });
});

describe("useSetupAgentDrawer", () => {
  const Probe = () => {
    const drawer = useSetupAgentDrawer();
    const location = useLocation();
    return (
      <>
        <div data-testid="state">{`${drawer.isOpen} ${location.search}`}</div>
        <button type="button" onClick={drawer.open}>open</button>
        <button type="button" onClick={drawer.close}>close</button>
      </>
    );
  };

  it("opens and closes through ?setup=true, keeping the other params", () => {
    render(
      <MemoryRouter initialEntries={["/agent?env=dev"]}>
        <Probe />
      </MemoryRouter>,
    );
    expect(screen.getByTestId("state")).toHaveTextContent("false ?env=dev");
    fireEvent.click(screen.getByRole("button", { name: "open" }));
    expect(screen.getByTestId("state")).toHaveTextContent("true ?env=dev&setup=true");
    fireEvent.click(screen.getByRole("button", { name: "close" }));
    expect(screen.getByTestId("state")).toHaveTextContent("false ?env=dev");
  });
});

describe("SectionHeader", () => {
  it("shows the title, info and view-all link", async () => {
    render(
      <MemoryRouter>
        <SectionHeader title="Capabilities" titleInfo="What the agent can do" viewAllHref="/caps" viewAllLabel="See all" />
      </MemoryRouter>,
    );
    expect(screen.getByText("Capabilities")).toBeInTheDocument();
    fireEvent.mouseOver(screen.getByRole("button", { name: "More information about Capabilities" }));
    expect(await screen.findByRole("tooltip")).toHaveTextContent("What the agent can do");
    expect(screen.getByRole("link", { name: "See all" })).toHaveAttribute("href", "/caps");
  });

  it("can render just the link, or just the title", () => {
    const { rerender } = render(
      <MemoryRouter>
        <SectionHeader viewAllHref="/x" />
      </MemoryRouter>,
    );
    expect(screen.getByRole("link", { name: "View all" })).toBeInTheDocument();
    rerender(
      <MemoryRouter>
        <SectionHeader title="Only title" />
      </MemoryRouter>,
    );
    expect(screen.getByText("Only title")).toBeInTheDocument();
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
  });

  it("renders an uppercase caption label", () => {
    render(<UppercaseCaptionLabel>status</UppercaseCaptionLabel>);
    expect(screen.getByText("status")).toHaveStyle({ textTransform: "uppercase" });
  });

  it("applies a callback or array titleSx over the caption's defaults", () => {
    render(
      <ThemeProvider theme={createTheme()}>
        <MemoryRouter>
          <SectionHeader title="Callback" titleSx={() => ({ textTransform: "none" })} />
          <SectionHeader title="Array" titleSx={[{ textTransform: "none" }, { letterSpacing: 0 }]} />
        </MemoryRouter>
      </ThemeProvider>,
    );
    expect(screen.getByText("Callback")).toHaveStyle({ textTransform: "none" });
    expect(screen.getByText("Array")).toHaveStyle({ textTransform: "none", letterSpacing: "0" });
  });
});

describe("getDonutColorForPercent", () => {
  it.each([
    [null, "primary"],
    [100, "success"],
    [80, "success"],
    [79.9, "warning"],
    [60, "warning"],
    [59, "error"],
    [0, "error"],
  ])("%s -> %s", (percent, color) => expect(getDonutColorForPercent(percent)).toBe(color));
});

describe("DonutIcon", () => {
  const arcOffset = (percent: number, size?: number) => {
    const { container } = render(
      <ThemeProvider theme={createTheme()}>
        <DonutIcon percent={percent} color="success" size={size} />
      </ThemeProvider>,
    );
    const arc = container.querySelectorAll("circle")[1];
    return {
      svg: container.querySelector("svg")!,
      dash: Number(arc.getAttribute("stroke-dasharray")),
      offset: Number(arc.getAttribute("stroke-dashoffset")),
    };
  };

  it("draws the arc proportional to the percent", () => {
    const { svg, dash, offset } = arcOffset(25, 100);
    expect(svg).toHaveAttribute("width", "100");
    expect(offset).toBeCloseTo(dash * 0.75);
  });

  it.each([
    [150, 0],
    [-10, 1],
    [Number.NaN, 1],
  ])("clamps %s", (percent, fraction) => {
    const { dash, offset } = arcOffset(percent);
    expect(offset).toBeCloseTo(dash * fraction);
  });
});
