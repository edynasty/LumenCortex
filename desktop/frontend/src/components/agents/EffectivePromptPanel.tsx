import { useEffect, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { bridge } from "../../lib/bridge";
import type { AgentEntry, EffectivePrompt, PromptLayer } from "../../types";
import { groupTools, layerKindLabel, layerScopeLabel, policyLabel, reasonLabel } from "../../app/effective-prompt";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { SettingRow } from "../settings/SettingRow";

export type EffectivePromptPanelProps = {
  labels: AppCopy;
  /** The open workspace, "" when none is: Core has no Engine then, so there is no prompt to show. */
  workspace: string;
  /** The open session, "" for a first run: it adds the Task State block and the session's worktree. */
  sessionId: string;
  /** The agent being edited. Its policy and delegation are the host's grant, which Core narrows. */
  agent: AgentEntry;
  creating: boolean;
  /** The draft differs from the saved agent: Core describes the saved one. */
  dirty: boolean;
  trusted: boolean;
  trusting: boolean;
  onTrust: () => void;
};

/**
 * The prompt a run of this agent would send, as Core assembles it: every layer with its source and
 * whether it is loaded, and every tool grouped by where it comes from. Nothing here is assembled
 * on the Desktop side; the page shows Core's answer and can only refresh it or trust the workspace.
 */
export function EffectivePromptPanel({
  labels, workspace, sessionId, agent, creating, dirty, trusted, trusting, onTrust,
}: EffectivePromptPanelProps) {
  const [result, setResult] = useState<EffectivePrompt | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [reloads, setReloads] = useState(0);
  const agentId = agent.id;

  useEffect(() => {
    if (!workspace || creating || !agentId) {
      setResult(null);
      setError("");
      return;
    }
    let cancelled = false;
    setLoading(true);
    setError("");
    bridge.effectivePrompt({
      sessionId: sessionId || undefined,
      agent: agentId,
      policy: agent.policy,
      delegation: agent.delegation,
      // A delegation-only agent is described as the child it would be, not as a conversation turn.
      interactive: agent.use !== "delegation",
    })
      .then((next) => {
        if (!cancelled) setResult(next);
      })
      .catch((failure) => {
        if (!cancelled) setError(failure instanceof Error ? failure.message : String(failure));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
    // A trusted workspace changes what Core loads, and a different grant changes the tool list.
  }, [workspace, sessionId, agentId, agent.policy, agent.delegation, agent.use, trusted, reloads]);

  if (!workspace) {
    return <p className="agents-note">{labels.promptNoProject}</p>;
  }
  if (creating || !agentId) {
    return <p className="agents-note">{labels.promptSaveFirst}</p>;
  }

  return (
    <div className="agents-prompt">
      <div className="agents-editor-head">
        <p className="agents-note">{labels.promptIntro}</p>
        <IconButton size="sm" icon={<Icon name="retry" size={13} />} label={labels.promptRefresh} disabled={loading} onClick={() => setReloads((count) => count + 1)} />
      </div>

      <div className="setting-rows">
        <SettingRow
          title={trusted ? labels.promptTrusted : labels.promptUntrusted}
          hint={trusted ? <code className="mono">{workspace}</code> : labels.promptUntrustedHint}
        >
          {!trusted && (
            <Button size="sm" variant="secondary" disabled={trusting} onClick={onTrust}>
              {trusting ? labels.configTrusting : labels.configTrustWorkspace}
            </Button>
          )}
        </SettingRow>
        {result && <SettingRow title={labels.promptPolicy}><span className="setting-value">{policyLabel(result.policy, labels)}</span></SettingRow>}
      </div>

      {dirty && <p className="agents-note">{labels.promptDirtyNote}</p>}
      {error && (
        <p className="agents-error" role="alert">
          <Icon name="failed" size={13} />
          <span>{labels.promptLoadFailed}{error}</span>
        </p>
      )}
      {loading && !result && <p className="setting-waiting">{labels.promptLoading}</p>}

      {result && (
        <>
          {result.warnings?.length ? (
            <section className="agents-prompt-warnings" aria-label={labels.promptWarnings}>
              <h5 className="subhead">{labels.promptWarnings}</h5>
              <ul>
                {result.warnings.map((warning, index) => <li key={index}>{warning}</li>)}
              </ul>
            </section>
          ) : null}

          <section>
            <h5 className="subhead">{labels.promptLayers}</h5>
            {result.layers.length === 0 ? <p className="agents-note">{labels.promptEmpty}</p> : (
              <ul className="agents-prompt-list" aria-label={labels.promptLayers}>
                {result.layers.map((layer, index) => (
                  <PromptLayerRow key={`${layer.kind}-${index}`} layer={layer} labels={labels} />
                ))}
              </ul>
            )}
          </section>

          {groupTools(result.tools, labels).map((group) => (
            <section key={group.source} aria-label={group.label}>
              <h5 className="subhead">{labels.promptTools} · {group.label}<span className="setting-count">{group.tools.length}</span></h5>
              <ul className="agents-prompt-list">
                {group.tools.map((tool) => (
                  <li className="agents-prompt-row" key={tool.name}>
                    <code className="mono agents-prompt-name">{tool.name}</code>
                    <span className="agents-note">{tool.permission}</span>
                    <span className="agents-prompt-end">
                      {!tool.included && tool.reason && <span className="agents-note">{reasonLabel(tool.reason, labels)}</span>}
                      <span className={`setting-state${tool.included ? " is-ok" : ""}`}>
                        {tool.included ? labels.promptToolsIncluded : labels.promptToolsExcluded}
                      </span>
                    </span>
                  </li>
                ))}
              </ul>
            </section>
          ))}
        </>
      )}
    </div>
  );
}

/** One layer, collapsed by default: its kind, source, scope and size, then its text. */
function PromptLayerRow({ layer, labels }: { layer: PromptLayer; labels: AppCopy }) {
  return (
    <li>
      <details className={`agents-prompt-layer${layer.included ? "" : " is-excluded"}`}>
        <summary className="agents-prompt-row">
          <Icon name="expand" size={12} className="agents-prompt-caret" />
          <span className="agents-prompt-name">{layerKindLabel(layer.kind, labels)}</span>
          {layer.scope ? <span className="agents-note">{layerScopeLabel(layer.scope, labels)}</span> : null}
          {layer.source ? <code className="mono agents-prompt-source" title={layer.source}>{layer.source}</code> : null}
          <span className="agents-prompt-end">
            <span className="agents-note">{fill(labels.promptBytes, { bytes: layer.bytes })}</span>
            <span className={`setting-state${layer.included ? " is-ok" : ""}`}>
              {layer.included ? labels.promptIncluded : labels.promptNotLoaded}
            </span>
          </span>
        </summary>
        <div className="agents-prompt-layer-body">
          {!layer.included && layer.reason ? <p className="agents-note">{labels.promptReason} · {reasonLabel(layer.reason, labels)}</p> : null}
          {layer.truncated ? <p className="agents-note">{labels.promptTruncated}</p> : null}
          {layer.warning ? <p className="agents-note">{labels.promptWarning} · {layer.warning}</p> : null}
          {layer.included && layer.text ? <pre className="agents-prompt-text">{layer.text}</pre> : null}
        </div>
      </details>
    </li>
  );
}
