import type { Locale } from "../../lib/i18n/app-copy";
import type { SessionRuntimeView } from "../../types";
import { RuntimeIdentity } from "../runtime/RuntimeIdentity";
import { skillLabels } from "../settings/extensions-labels";
import type { ExtensionsLabels } from "./extensions-types";
import { MCPWorkspacePanel } from "./MCPWorkspacePanel";
import { SkillsPanel } from "./SkillsPanel";
import { ToolPermissionsPanel } from "./ToolPermissionsPanel";
import { useMCPWorkspaceController } from "./useMCPWorkspaceController";
import "./extensions.css";

export type ExtensionsTab = "mcp" | "skills" | "permissions";

type Props = {
  /** Which Settings pane shows this workspace's extensions. */
  tab: ExtensionsTab;
  workspace: string;
  sessionId: string;
  runtime: SessionRuntimeView;
  /** The open workspace's trust, from the app's one trust source (ConfigState.trusted). */
  trusted: boolean;
  trusting: boolean;
  onTrust: () => void;
  onConfigChanged?: () => void;
  locale: Locale;
  labels: ExtensionsLabels;
  onError: (message: string) => void;
};

export function ExtensionsWorkspace({
  tab,
  workspace,
  sessionId,
  runtime,
  trusted,
  trusting,
  onTrust,
  onConfigChanged,
  locale,
  labels,
  onError,
}: Props) {
  const mcp = useMCPWorkspaceController({ workspace, sessionId, trusted, onError });

  return (
    <section className="pane">
      {tab === "mcp" ? (
        <MCPWorkspacePanel
          workspace={workspace}
          labels={labels}
          controller={mcp}
          trusted={trusted}
          trusting={trusting}
          onTrust={onTrust}
        />
      ) : tab === "skills" ? (
        <SkillsPanel
          workspace={workspace}
          trusted={trusted}
          labels={skillLabels(labels)}
          onError={onError}
        />
      ) : (
        <ToolPermissionsPanel
          locale={locale}
          workspace={workspace}
          mcpTools={mcp.tools}
          onConfigChanged={onConfigChanged}
          onError={onError}
          labels={{
            title: labels.permissions,
            description: labels.permissionsDescription,
            globalDescription: labels.globalPermissionsDescription,
            global: labels.globalScope,
            project: labels.projectScope,
            builtIn: labels.permissionsBuiltIn,
            language: labels.permissionsLanguage,
            subagents: labels.permissionsSubagents,
            mcp: labels.permissionsMCP,
            other: labels.permissionsOther,
            enabled: labels.enabled,
            disabled: labels.disabled,
            legacyChanged: labels.permissionsLegacyChanged,
            draftBar: labels.draftBar,
            effect: labels.effectNextRun,
          }}
        />
      )}
      {workspace && (
        <p className="extensions-runtime">
          <span>{labels.currentRuntime}</span>
          <RuntimeIdentity runtime={runtime} localLabel={labels.localRuntime} worktreeLabel={labels.worktreeRuntime} unknownLabel={labels.runtimeUnknown} />
        </p>
      )}
    </section>
  );
}
