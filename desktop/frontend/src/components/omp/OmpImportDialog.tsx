import { useEffect, useState } from "react";
import { useOmpImport } from "../../app/hooks/useOmpImport";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { railPlugins } from "../../lib/plugins";
import { useHiddenPluginIds } from "../../lib/rail-plugins";
import type { PluginInfo } from "../../types";
import { Button } from "../primitives/Button";
import { EmptyState } from "../primitives/EmptyState";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { LoadingState } from "../primitives/LoadingState";
import { Modal } from "../primitives/Modal";
import { SegmentedControl } from "../primitives/SegmentedControl";
import { DesktopSelect } from "../primitives/Select";
import { importCopy } from "./import-copy";
import { OmpImportPreviewPane } from "./OmpImportPreviewPane";
import { OmpSessionList } from "./OmpSessionList";
import "./omp-import.css";

type Props = {
  open: boolean;
  labels: AppCopy;
  locale: Locale;
  workspace?: string;
  workspaceGeneration?: number;
  plugins?: PluginInfo[];
  pluginsLoading?: boolean;
  /** Empty for the combined rail entry. Settings and external plugins name their own source. */
  initialSourceId?: string;
  onClose: () => void;
  onImported: (sessionId: string) => void;
  onOpenPlugins?: () => void;
};

type Scope = "workspace" | "all";

// A closed sheet owns neither history nor an outstanding scan. A change of workspace must not
// turn an old user gesture into permission to look through a new project's sessions.
export function OmpImportDialog(props: Props) {
  return props.open ? <OpenImportDialog {...props} /> : null;
}

function OpenImportDialog(props: Props) {
  const { workspace, workspaceGeneration, plugins, pluginsLoading, labels, initialSourceId, onClose } = props;
  const hidden = useHiddenPluginIds();
  const [owner] = useState({ workspace, workspaceGeneration });
  const changed = workspace !== owner.workspace || workspaceGeneration !== owner.workspaceGeneration;
  useEffect(() => { if (changed) onClose(); }, [changed, onClose]);
  if (changed) return null;
  if (pluginsLoading) return (
    <Modal label={labels.importTitle} onClose={onClose} className="omp-import-sheet">
      <LoadingState label={labels.pluginsLoading} />
      <Button variant="secondary" onClick={onClose}>{labels.cancel}</Button>
    </Modal>
  );
  // Visibility is a rail preference, not a prohibition on explicitly opening a hidden plugin
  // through Settings. Third-party entries are opt-in, never scanned beside the built-ins.
  const eligible = plugins && railPlugins(plugins, initialSourceId ? new Set() : hidden, labels)
    .filter(({ plugin, sourceId }) => sourceId === initialSourceId || (plugin.builtin && !hidden.has(plugin.manifest.id)))
    .map(({ sourceId }) => sourceId);
  return <ImportSheet key={JSON.stringify([initialSourceId, eligible])} {...props} eligible={eligible} />;
}

function ImportSheet({ labels, locale, workspace, initialSourceId, eligible, onClose, onImported, onOpenPlugins }: Props & { eligible?: string[] }) {
  const words = importCopy[locale];
  const [scope, setScope] = useState<Scope>("workspace");
  const [search, setSearch] = useState("");
  // The key above owns the source set. Parent renders must not trigger another scan.
  const [ids] = useState(eligible);
  const all = scope === "all";
  const data = useOmpImport({ all, query: search.trim(), initialSourceId, eligible: ids });
  const { sources, sourcesError, importing, groups, selection, preview } = data;
  const unavailable = !!sourcesError || sources?.length === 0;
  const close = () => { if (!importing) onClose(); };
  const changeScope = (value: Scope) => {
    if (scope === value) return;
    data.select(null);
    setScope(value);
  };
  const options = (sources ?? []).map(({ id, name }) => {
    const group = !data.sourceId && !data.loading && groups.find((row) => row.source.id === id);
    return {
      value: id, label: name,
      group: !group ? undefined : group.error ? words.unavailable : group.sessions.length ? words.found : words.noMatches,
    };
  });
  const order = [words.found, words.noMatches, words.unavailable];
  options.sort((a, b) => order.indexOf(a.group ?? "") - order.indexOf(b.group ?? ""));

  async function submit() {
    const sessionId = await data.runImport();
    if (sessionId) onImported(sessionId);
  }

  return (
    <Modal label={labels.importTitle} onClose={close} className="omp-import-sheet">
      <header className="omp-import-head">
        <div className="omp-import-titles">
          <h2 className="dialog-title">{labels.importTitle}</h2>
          <p className="dialog-lede">{labels.importLede}</p>
          {workspace && (
            <p className="omp-destination">
              <Icon name="folder" size={14} />{words.destination}
              <bdi className="path" title={workspace}>{workspace}</bdi>
            </p>
          )}
        </div>
        <IconButton icon={<Icon name="close" size={14} />} label={labels.close} size="sm" disabled={importing} onClick={close} />
      </header>
      {unavailable ? (
        <div className="omp-import-body is-empty">
          {sourcesError ? (
            <EmptyState icon={<Icon name="failed" size={18} />} title={labels.importSourcesError} body={sourcesError}
              action={<Button variant="secondary" size="sm" onClick={data.retrySources}>{labels.retry}</Button>} />
          ) : (
            <EmptyState icon={<Icon name="plugin" size={18} />} title={labels.importSourcesEmpty} body={labels.importSourcesEmptyHint}
              action={onOpenPlugins && <Button variant="secondary" size="sm" onClick={onOpenPlugins}>{labels.importOpenPlugins}</Button>} />
          )}
        </div>
      ) : (
        <>
          <div className="omp-import-controls">
            {options.length > 1 && (
              <DesktopSelect
                ariaLabel={labels.importSource} value={data.sourceId} placeholder={labels.importSource} disabled={importing}
                options={[{ value: "", label: words.allSources }, ...options]}
                onChange={data.chooseSource} popoverPlacement="bottom" className="omp-import-source"
              />
            )}
            <label className="search-field">
              <Icon name="search" size={13} />
              <input data-autofocus value={search} disabled={importing} placeholder={labels.ompImportSearch} aria-label={labels.ompImportSearch}
                onChange={(event) => { data.select(null); setSearch(event.target.value); }} />
            </label>
            <SegmentedControl<Scope>
              value={scope} ariaLabel={labels.ompImportScope} size="sm"
              options={[
                { value: "workspace", label: labels.ompImportThisWorkspace, disabled: importing },
                { value: "all", label: labels.ompImportAllWorkspaces, disabled: importing },
              ]}
              onChange={changeScope}
            />
          </div>
          <div className="omp-import-body">
            <OmpSessionList
              groups={groups} loading={data.loading} total={data.sourceId ? 1 : sources?.length ?? 0} all={all}
              selected={selection} labels={labels} locale={locale} disabled={importing} query={search.trim()}
              onSelect={data.select} onRetry={data.retryList} onShowAll={() => changeScope("all")}
            />
            <OmpImportPreviewPane
              preview={preview} state={data.previewState} error={data.previewError} labels={labels}
              sourceName={selection?.source.name} onRetry={() => selection && data.select({ ...selection })}
            />
          </div>
          {data.importError && <p className="omp-import-error" role="alert">{data.importError}</p>}
        </>
      )}
      <footer className="dialog-actions omp-import-actions">
        {!unavailable && <p className="omp-safety">{labels.ompImportSafety}</p>}
        <div className="omp-import-buttons">
          <Button variant="secondary" disabled={importing} onClick={close}>{labels.cancel}</Button>
          {!unavailable && (
            <Button variant="primary" disabled={!preview || importing} onClick={submit}>
              {importing ? labels.ompImportImporting : preview?.source.imported?.sessionId ? labels.ompImportOpen : labels.ompImportAction}
            </Button>
          )}
        </div>
      </footer>
    </Modal>
  );
}
