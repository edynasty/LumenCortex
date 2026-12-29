import { useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { PluginContribution, PluginDeclarativePage } from "../../types";
import { SettingSection } from "../settings/SettingRow";
import "./plugin-contributions.css";

const button = "btn btn-sm btn-secondary";

function contributionKey(item: PluginContribution) {
  return JSON.stringify([item.pluginId, item.contributionId, item.pluginInstanceGeneration]);
}

export function PluginContributions({ labels }: { labels: AppCopy }) {
  const [catalog, setCatalog] = useState<PluginContribution[]>([]);
  const [selected, setSelected] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    let disposed = false;
    bridge.pluginDeclarativeCatalog().then(
      ({ contributions }) => {
        if (!disposed) {
          setCatalog(contributions);
          setError("");
        }
      },
      (err) => {
        if (!disposed) {
          setCatalog([]);
          setError(String(err));
        }
      },
    );
    return () => { disposed = true; };
  }, []);

  const item = catalog.find((row) => contributionKey(row) === selected);
  if (!catalog.length && !error) return null;
  return (
    <SettingSection
      title={labels.pluginsContributions}
      actions={catalog.length > 0 && (
        <select className="plugin-contribution-select" aria-label={labels.pluginsContributions} value={item ? selected : ""} onChange={(event) => setSelected(event.target.value)}>
          <option value="">{labels.pluginsContributionSelect}</option>
          {catalog.map((row) => <option key={contributionKey(row)} value={contributionKey(row)}>{row.pluginId} · {row.contributionId}</option>)}
        </select>
      )}
    >
      {error && <p className="setting-empty plugin-error" role="alert">{error}</p>}
      {item ? <Contribution key={selected} item={item} labels={labels} /> : !error && <p className="setting-empty">{labels.pluginsContributionSelect}</p>}
    </SettingSection>
  );
}

function Contribution({ labels, item }: { labels: AppCopy; item: PluginContribution }) {
  const [page, setPage] = useState<PluginDeclarativePage | null>(null);
  const [dataAction, setDataAction] = useState("");
  const [loading, setLoading] = useState(false);
  const [writing, setWriting] = useState(false);
  const [applied, setApplied] = useState(false);
  const [error, setError] = useState("");
  const request = useRef(0);
  const actionLock = useRef(false);
  useEffect(() => () => { request.current++; }, []);

  const target = (actionId: string) => ({
    pluginId: item.pluginId, contributionId: item.contributionId,
    pluginInstanceGeneration: item.pluginInstanceGeneration, actionId,
  });
  const cancel = () => {
    // Wails promises cannot be aborted. Revoke this read before allowing another and
    // keep the last completed page. A late fulfillment or rejection cannot update it.
    request.current++;
    setLoading(false);
  };
  const read = async (action: string, cursor = "") => {
    const ticket = ++request.current;
    if (!cursor) {
      setPage(null);
      setDataAction(action);
    }
    setLoading(true);
    setError("");
    setApplied(false);
    try {
      const value = await bridge.pluginDeclarativeData(target(action), cursor);
      if (request.current !== ticket || value.pluginInstanceGeneration !== item.pluginInstanceGeneration) return;
      setPage((previous) => cursor && previous ? {
        ...value, rows: [...previous.rows, ...value.rows], omitted: previous.omitted || value.omitted,
      } : value);
    } catch (err) {
      if (request.current === ticket) setError(String(err));
    } finally {
      if (request.current === ticket) setLoading(false);
    }
  };
  const run = async (action: string) => {
    if (actionLock.current) return;
    actionLock.current = true;
    const ticket = ++request.current;
    setPage(null); // Core invalidates the old data snapshot even if an admitted action faults.
    setWriting(true);
    setApplied(false);
    setError("");
    try {
      const result = await bridge.pluginDeclarativeAction(target(action), {});
      if (request.current === ticket && result.pluginInstanceGeneration === item.pluginInstanceGeneration) setApplied(result.applied);
    } catch (err) {
      if (request.current === ticket) setError(String(err));
    } finally {
      actionLock.current = false;
      if (request.current === ticket) setWriting(false);
    }
  };

  if (!item.available || item.contributionApiVersion !== 1 || item.requiredContributionVersion !== 1 ||
      !["table", "key_value", "status_list"].includes(item.renderer)) {
    return <p className="setting-empty">{labels.pluginsContributionUnavailable}</p>;
  }

  const cursor = page?.nextCursor;
  return (
    <div className="plugin-contribution-content">
      <div className="plugin-contribution-actions">
        {item.actions.map((action) => action.kind === "data" || action.kind === "action" ? (
          <button key={action.id} type="button" className={button} disabled={writing || (action.kind === "action" && loading)}
            onClick={() => void (action.kind === "data" ? read(action.id) : run(action.id))}>{action.id}</button>
        ) : null)}
      </div>
      {error && <p className="plugin-error" role="alert">{error}</p>}
      {applied && <p role="status">{labels.pluginsContributionActionDone}</p>}
      <div className="plugin-contribution-page" aria-busy={loading || writing}>
        {page && (page.rows.length ? <ContributionRows renderer={item.renderer} rows={page.rows} /> : <p>{labels.pluginsContributionEmpty}</p>)}
        {page?.omitted && <p className="setting-quiet">{labels.pluginsContributionOmitted}</p>}
      </div>
      {(cursor || loading) && <div className="plugin-contribution-actions">
        {cursor && <button type="button" className={button} disabled={loading || writing} onClick={() => void read(dataAction, cursor)}>{labels.pluginsContributionMore}</button>}
        {loading && <button type="button" className={button} onClick={cancel}>{labels.pluginsContributionCancel}</button>}
      </div>}
    </div>
  );
}

function ContributionRows({ renderer, rows }: { renderer: string; rows: PluginDeclarativePage["rows"] }) {
  // React text nodes are the only projection of plugin strings: no HTML, URLs or callbacks.
  switch (renderer) {
    case "table": {
      const columns = [...new Set(rows.flatMap((row) => Object.keys(row)))].sort();
      return <table><thead><tr>{columns.map((key) => <th key={key} scope="col">{key}</th>)}</tr></thead>
        <tbody>{rows.map((row, index) => <tr key={index}>{columns.map((key) => <td key={key}>{Object.hasOwn(row, key) ? row[key] : ""}</td>)}</tr>)}</tbody>
      </table>;
    }
    case "key_value":
      return <dl>{rows.flatMap((row, index) => Object.entries(row).map(([key, value]) => (
        <div key={`${index}:${key}`}><dt>{key}</dt><dd>{value}</dd></div>
      )))}</dl>;
    case "status_list":
      return <ul>{rows.map((row, index) => <li key={index}>{Object.entries(row).map(([key, value]) => (
        <div key={key}><strong>{key}: </strong>{value}</div>
      ))}</li>)}</ul>;
    default:
      return null;
  }
}
