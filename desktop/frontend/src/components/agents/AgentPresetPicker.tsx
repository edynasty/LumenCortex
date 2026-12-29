import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { AgentEntry } from "../../types";
import { GlideList } from "../primitives/GlideList";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import "./agents.css";

type Props = {
  labels: AppCopy;
  /** null until the presets have been read; [] means Core has none. */
  presets: AgentEntry[] | null;
  loading: boolean;
  error: string;
  onPick: (preset: AgentEntry) => void;
  onClose: () => void;
};

/**
 * The compiled-in specialists (ADR-0009 A4). Picking one opens an unsaved draft in the editor; the
 * preset itself is never added to the catalog until the user saves the draft. A preset whose model
 * list came from an oh-my-pi model role says so, so the source of the models is visible.
 */
export function AgentPresetPicker({ labels, presets, loading, error, onPick, onClose }: Props) {
  return (
    <section className="agents-presets" aria-label={labels.agentsPresetsTitle}>
      <header className="agents-editor-head">
        <strong className="agents-editor-title">{labels.agentsPresetsTitle}</strong>
        <IconButton size="sm" icon={<Icon name="close" size={14} />} label={labels.agentsPresetsClose} onClick={onClose} />
      </header>
      <p className="agents-note">{labels.agentsPresetsHint}</p>
      {loading && <p className="setting-waiting" role="status">{labels.agentsPresetsLoading}</p>}
      {error && <p className="agents-error" role="alert"><Icon name="failed" size={13} /><span>{error}</span></p>}
      {!loading && !error && presets?.length === 0 && <p className="agents-note">{labels.agentsPresetsEmpty}</p>}
      {presets && presets.length > 0 && (
        <GlideList row=".agents-preset">
          <ul>
            {presets.map((preset) => (
              <li key={preset.id}>
                <button type="button" className="agents-preset" onClick={() => onPick(preset)}>
                  <strong>{preset.name}</strong>
                  <span className="agents-note">
                    {preset.description}
                    {preset.ompRole && preset.models?.length ? <span className="agents-preset-role">{fill(labels.agentsPresetsModelsFromRole, { role: preset.ompRole })}</span> : null}
                  </span>
                </button>
              </li>
            ))}
          </ul>
        </GlideList>
      )}
    </section>
  );
}
