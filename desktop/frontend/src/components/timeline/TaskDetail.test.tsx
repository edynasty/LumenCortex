import { render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { HubTask } from "../../lib/hub-types";
import { TaskDetail } from "./TaskDetail";

// HB-D06 / HBS08-NEON-F03: the task detail (also the narrow layout's) shows the Stop's outcome and the
// action's error where the Stop button is.
const task = { id: "t1", goal: "build", state: "running", workerId: "w1" } as HubTask;

it("shows a Stop outcome that needs saying, as an alert when the state is unknown", () => {
  const props = { task, agents: [], busy: false, labels: copy.en, onStart: vi.fn(), onCancelWorker: vi.fn(), onSelectAgent: vi.fn() };
  const view = render(<TaskDetail {...props} stopNotice={{ tone: "info", text: "1 run in another process" }} />);
  expect(screen.getByRole("status")).toHaveTextContent("1 run in another process");
  view.rerender(<TaskDetail {...props} stopNotice={{ tone: "danger", text: "state unknown" }} error="Error: transport" />);
  expect(screen.getAllByRole("alert").map(node => node.textContent)).toEqual(["state unknown", "Error: transport"]);
});
