import { describe, expect, it } from "vitest";
import { versionSummary } from "./build-info";
import { copy } from "./i18n/app-copy";

const privatePath = "/private/state/lumencortex.db";

describe.each([
  { locale: "en" as const, label: "Database", available: "Workspace database" },
  { locale: "zh-CN" as const, label: "数据库", available: "工作区数据库" },
])("versionSummary database status ($locale)", ({ locale, label, available }) => {
  it("prints the symbolic database label and discards any path on the response", () => {
    const database = { kind: "workspace_store" as const, path: privatePath };
    const text = versionSummary(null, copy[locale], locale, "/repo", database);
    expect(text.split("\n")).toContain(`${label}: ${available}`);
    expect(text).not.toContain(privatePath);
  });

  it("prints a dash for an unavailable, missing, or closed workspace database", () => {
    const unavailable = { kind: "unavailable" as const, path: privatePath };
    const workspaceStore = { kind: "workspace_store" as const, path: privatePath };
    for (const [workspace, database] of [["/repo", unavailable], ["/repo", undefined], ["", workspaceStore]] as const) {
      const text = versionSummary(null, copy[locale], locale, workspace, database);
      expect(text.split("\n")).toContain(`${label}: —`);
      expect(text).not.toContain(privatePath);
    }
  });
});
