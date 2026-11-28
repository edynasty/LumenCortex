import { describe, expect, it } from "vitest";
import { carriesInspector, routePage, routeSessionId, showsConversation, type WorkspaceRoute } from "./workspace-route";

describe("workspace routes", () => {
  it("binds the loaded session only to thread routes", () => {
    expect(routeSessionId({ kind: "new-task" })).toBe("");
    expect(routeSessionId({ kind: "thread", sessionId: "s1" })).toBe("s1");
    expect(routeSessionId({ kind: "thread", sessionId: "s2", view: "timeline" })).toBe("s2");
    // A worktree selected in Source Control does not load that session's transcript.
    expect(routeSessionId({ kind: "scm", checkout: "s3" })).toBe("");
    expect(routeSessionId({ kind: "context" })).toBe("");
    expect(routeSessionId({ kind: "settings", pane: "agents" })).toBe("");
  });

  it("maps every route to its rail page", () => {
    const routes: WorkspaceRoute[] = [
      { kind: "new-task" },
      { kind: "thread", sessionId: "s1" },
      { kind: "thread", sessionId: "s1", view: "changes" },
      { kind: "scm", checkout: "main" },
      { kind: "context" },
      { kind: "settings", pane: "plugins" },
    ];
    expect(routes.map(routePage)).toEqual(["threads", "threads", "threads", "scm", "context", "threads"]);
  });
});

describe("the page a route shows", () => {
  // A tab left on the Notebook shows the conversation while Core's execution runtimes are off
  // (DESIGN §15.1), and the conversation is what carries the Agents inspector.
  it("counts a notebook-positioned tab as a conversation only while execution is off", () => {
    const route: WorkspaceRoute = { kind: "thread", sessionId: "s1", view: "notebook" };
    expect(showsConversation(route, false)).toBe(true);
    expect(showsConversation(route, true)).toBe(false);
    expect(showsConversation({ kind: "thread", sessionId: "s1" }, true)).toBe(true);
    expect(showsConversation({ kind: "new-task" }, true)).toBe(false);
  });

  it("carries the inspector on the new task and on a conversation", () => {
    expect(carriesInspector({ kind: "new-task" }, true)).toBe(true);
    expect(carriesInspector({ kind: "thread", sessionId: "s1" }, true)).toBe(true);
    expect(carriesInspector({ kind: "thread", sessionId: "s1", view: "notebook" }, true)).toBe(false);
    expect(carriesInspector({ kind: "thread", sessionId: "s1", view: "notebook" }, false)).toBe(true);
    expect(carriesInspector({ kind: "thread", sessionId: "s1", view: "timeline" }, true)).toBe(false);
    expect(carriesInspector({ kind: "settings", pane: "general" }, true)).toBe(false);
  });
});
