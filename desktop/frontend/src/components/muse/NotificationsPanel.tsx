import { useEffect, useRef, useState, type FormEvent } from "react";
import { useMuse, useMuseQuery } from "../../app/hooks/useMuse";
import type { NotificationChannelView, NotificationView, SentinelResult } from "../../lib/muse-types";
import { Button } from "../primitives/Button";
import { ActionButton, Facts, Field, Pages, Result } from "./controls";
import { museCopy as t } from "./copy";
import { notificationCopy as n } from "./notificationCopy";

// Mirror public() in internal/notify/transport.go for literals only. Core
// resolves DNS and checks every address again when dialing.
function publicIPv4(a: number, b: number, c: number, d: number) {
  if (a === 0 || a === 10 || a === 127 || a >= 224) return false;
  if (a === 100 && b >= 64 && b < 128) return false;
  if (a === 168 && b === 63 && c === 129 && d === 16) return false;
  if (a === 169 && b === 254 || a === 172 && b >= 16 && b < 32) return false;
  if (a === 192 && (b === 168 || b === 0 && (c === 0 || c === 2) || b === 88 && c === 99)) return false;
  if (a === 198 && (b === 18 || b === 19 || b === 51 && c === 100)) return false;
  return !(a === 203 && b === 0 && c === 113);
}

function publicIPv6(address: string) {
  // URL serializes IPv4-mapped literals as two hexadecimal words.
  const mapped = /^\[::ffff:([0-9a-f]+):([0-9a-f]+)\]$/.exec(address);
  if (mapped) {
    const hi = parseInt(mapped[1], 16), lo = parseInt(mapped[2], 16);
    return publicIPv4(hi >> 8, hi & 255, lo >> 8, lo & 255);
  }
  // All IPv6 exclusions within 2000::/3 fit in the first two words. A
  // compressed second word (e.g. 2001::1) is zero, not a missing prefix.
  const [first, second] = address.slice(1, -1).split(":", 2);
  const a = parseInt(first, 16), b = parseInt(second || "0", 16);
  return a >= 0x2000 && a < 0x4000 && a !== 0x2002
    && !(a === 0x2001 && (b < 0x200 || b === 0xdb8))
    && !(a === 0x3fff && b < 0x1000);
}

// Check the original text, before a URL parser can normalize away a credential,
// an escaped path or a dot segment. Core checks actual network destinations.
function validEndpoint(value: string) {
  if (value.length > 2048) return false;
  const parts = /^[Hh][Tt][Tt][Pp][Ss]:\/\/(\[[0-9a-fA-F:.]+\]|[A-Za-z0-9.-]+)(?::([0-9]+))?(?:\/[a-z][a-z0-9-]{0,23}){0,8}\/?$/.exec(value);
  if (!parts || (parts[2] && (Number(parts[2]) < 1 || Number(parts[2]) > 65535))) return false;
  const host = parts[1].toLowerCase();
  if (host.startsWith("[") || /^\d+\.\d+\.\d+\.\d+$/.test(host)) {
    let address: string;
    try { address = new URL(value).hostname; } catch { return false; }
    if (address.startsWith("[")) return publicIPv6(address);
    if (address !== host) return false;
    const [a, b, c, d] = address.split(".").map(Number);
    return publicIPv4(a, b, c, d);
  }
  return host.length <= 253 && /\.[a-z][^.]*$/.test(host) && !/\.(?:localhost|local)$/.test(host)
    && host.split(".").every(label => /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(label));
}

type Editor = NotificationChannelView | "new";

function ChannelEditor({ botId, editor, stale, close }: { botId: string; editor: Editor; stale: boolean; close: () => void }) {
  const m = useMuse();
  const original = editor === "new" ? undefined : editor;
  const [kind, setKind] = useState(original?.kind ?? "system");
  const [issue, setIssue] = useState<{ field: string; message: string }>();
  const disabled = stale || m.busy || !!m.pending || !!m.missing("NotificationChannelPut");
  async function save(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (disabled) return;
    const form = e.currentTarget;
    const values = new FormData(form);
    const invalid = (field: string, message: string) => {
      setIssue({ field, message });
      (form.elements.namedItem(field) as HTMLInputElement).focus();
    };
    const channelId = original?.id ?? String(values.get("channelId"));
    if (!/^[A-Za-z0-9._:-]{1,128}$/.test(channelId)) return invalid("channelId", n.badId);
    const ref = { botId, channelId, expectedRevision: original?.revision ?? 0, kind };
    let webhook;
    if (kind === "webhook") {
      const endpoint = String(values.get("endpoint"));
      const secretEnv = String(values.get("secretEnv"));
      if (!validEndpoint(endpoint)) return invalid("endpoint", n.badEndpoint);
      if (!/^LCX_NOTIFY_[A-Z][A-Z0-9_]{0,63}$/.test(secretEnv)) return invalid("secretEnv", n.badEnv);
      webhook = { endpoint, secretEnv };
    }
    setIssue(undefined);
    if (await m.act("NotificationChannelPut", { ...ref, ...webhook })) close();
  }
  const input = (name: string, placeholder?: string) => <input name={name} placeholder={placeholder} autoCapitalize="none" spellCheck={false}
    required disabled={m.busy} aria-invalid={issue?.field === name} aria-describedby={issue?.field === name ? "muse-notification-error" : undefined} />;
  return <form className="muse-stack" onSubmit={save} noValidate autoComplete="off" onChange={() => setIssue(undefined)}>
    {original && <><Facts rows={[[n.channelId, original.id], [t.revision, original.revision]]} /><p className="muse-note">{n.replace}</p></>}
    <div className="muse-grid">
      {!original && <Field title={n.channelId}>{input("channelId")}</Field>}
      <Field title={n.kind}><select value={kind} disabled={m.busy} onChange={e => setKind(e.target.value)}>
        <option value="system">{n.system}</option><option value="webhook">{n.webhook}</option>
      </select></Field>
    </div>
    {kind === "webhook" && <>
      <p className="muse-note">{n.secretHint}</p>
      <div className="muse-grid">
        <Field title={n.endpoint}>{input("endpoint", n.example)}</Field>
        <Field title={n.env}>{input("secretEnv", n.envExample)}</Field>
      </div>
    </>}
    {issue && <p role="alert" id="muse-notification-error" className="muse-error">{issue.message}</p>}
    {stale && <p role="alert" className="muse-error">{n.stale}</p>}
    <div className="muse-actions">
      <Button size="sm" type="submit" variant="primary" disabled={disabled}>{n.save}</Button>
      <Button size="sm" disabled={m.busy} onClick={close}>{t.cancel}</Button>
    </div>
  </form>;
}

function Channels({ botId, queued }: { botId: string; queued: (result: SentinelResult) => void }) {
  const m = useMuse();
  const [after, move] = useState("");
  const [editor, edit] = useState<Editor>();
  const page = useMuseQuery("NotificationChannels", { botId, after, limit: 6 }, 15000);
  const missing = m.missing("NotificationChannelPut");
  const stale = !page.data || (editor && editor !== "new" && !page.data.channels.some(c => c.id === editor.id && c.revision === editor.revision));
  const locked = !!editor || m.busy || !!m.pending || !!missing;
  return <section aria-label={n.channels} className="muse-section">
    <div className="muse-actions"><h2>{n.channels}</h2>
      <Button size="sm" disabled={locked || !page.data} onClick={() => edit("new")}>{n.newChannel}</Button>
    </div>
    <p className="muse-note">{n.hint}</p>
    {missing && <p className="muse-note">{t.missing}{missing}</p>}
    {editor && <ChannelEditor botId={botId} editor={editor} stale={!!stale} close={() => edit(undefined)} />}
    <Result query={page} empty={!editor && !page.data?.channels.length} />
    {page.data?.channels.map(c => {
      const ref = { botId, channelId: c.id, expectedRevision: c.revision };
      return <div className="muse-row" key={c.id}>
        <div><strong>{c.id}</strong> · {c.kind === "webhook" ? n.webhook : n.system} <span className="muse-state">{t.state(c.state)}</span>
          <small>{t.revision} {c.revision}{c.reason && ` · ${n.reason(c.reason)}`}</small>
        </div>
        <div className="muse-actions">
          {c.state === "enabled" && <ActionButton op="NotificationChannelTest" body={ref} disabled={!!editor} confirm={n.testConfirm(c.id)} done={queued}>{n.test}</ActionButton>}
          <Button size="sm" disabled={locked} onClick={() => edit(c)}>{n.edit}</Button>
          {c.state !== "disabled" && <ActionButton op="NotificationChannelDisable" body={ref} disabled={!!editor} danger confirm={n.disableConfirm(c.id)}>{n.disable}</ActionButton>}
        </div>
      </div>;
    })}
    {!editor && <Pages after={after} next={page.data?.next} move={move} />}
  </section>;
}

type Selection = { id: string; queuedRevision?: number };

function Delivery({ botId, selected, listed, queued, close }: {
  botId: string; selected: Selection; listed?: NotificationView; queued: (result: SentinelResult) => void; close: () => void;
}) {
  const ref = { botId, deliveryId: selected.id };
  const query = useMuseQuery("NotificationGet", ref, 5000);
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => { heading.current?.focus(); }, [selected.id]);
  // Both reads return the same projection. A slow detail response must not
  // re-enable retry after the queue has observed a newer attempt.
  const d = query.data && listed && listed.revision > query.data.revision ? listed : query.data;
  const refreshing = !!d && !!selected.queuedRevision && d.revision < selected.queuedRevision;
  const retryable = d && ["unavailable", "permanent_failure", "exhausted"].includes(d.state);
  return <section className="muse-section" aria-label={n.detail}>
    <div className="muse-actions"><h2 tabIndex={-1} ref={heading}>{n.detail}</h2><Button size="sm" onClick={close}>{t.close}</Button></div>
    <p>{n.deliveryId} · {selected.id}</p>
    {selected.queuedRevision && <p role="status" className="muse-note">{n.queued}</p>}
    <Result query={query} />
    {d && !refreshing && <>
      <Facts rows={[[t.stateLabel, n.state(d.state)], [t.reason, n.reason(d.reason)], [n.channelId, d.channelId], [t.event, n.event(d.kind)],
        [n.eventId, d.eventId], [t.attempts, d.attempts], [t.revision, d.revision],
        [d.state === "delivering" ? n.reclaim : n.due, d.dueMs ? new Date(d.dueMs).toLocaleString() : undefined]]} />
      {retryable && (d.attempts < 7
        ? <ActionButton op="NotificationRetry" body={{ ...ref, expectedRevision: d.revision }} confirm={n.retryConfirm(d.id)} done={queued}>{n.retry}</ActionButton>
        : <p className="muse-note">{n.exhausted}</p>)}
    </>}
  </section>;
}

export function NotificationsPanel({ botId }: { botId: string }) {
  const [after, move] = useState("");
  const [selected, select] = useState<Selection>();
  const page = useMuseQuery("NotificationList", { botId, after, limit: 12 }, 10000);
  function queued(result: SentinelResult) {
    select({ id: result.deliveryId ?? result.id, queuedRevision: result.state === "queued" ? result.revision : undefined });
  }
  return <>
    <Channels botId={botId} queued={queued} />
    {selected && <Delivery botId={botId} selected={selected} listed={page.data?.deliveries.find(d => d.id === selected.id)}
      queued={queued} close={() => select(undefined)} />}
    <section className="muse-section" aria-label={n.queue}>
      <h2>{n.queue}</h2>
      <Result query={page} empty={!page.data?.deliveries.length} />
      {page.data?.deliveries.map(d => (
        <button type="button" key={d.id} className="muse-row" aria-pressed={selected?.id === d.id} onClick={() => select({ id: d.id })}>
          <span>{n.event(d.kind)} · {d.channelId}<small>{d.id} · {t.attempts} {d.attempts}</small></span>
          <span className="muse-state">{n.state(d.state)}</span>
        </button>
      ))}
      <Pages after={after} next={page.data?.next} move={cursor => { move(cursor); select(undefined); }} />
    </section>
  </>;
}
