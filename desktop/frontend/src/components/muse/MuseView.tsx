import { useState } from "react";
import { ArrowLeft, Bot, RefreshCw, ShieldCheck } from "lucide-react";
import { MuseContext, useMuse, useMuseConnection, useMuseController, useMuseQuery } from "../../app/hooks/useMuse";
import type { MuseAccess } from "../../lib/muse-types";
import { Button } from "../primitives/Button";
import { BotPanel, CreateBot } from "./BotPanel";
import { GoalPanel } from "./GoalPanel";
import { SentinelInbox, RoutinePanel } from "./SentinelInbox";
import { DispatchPanel } from "./DispatchPanel";
import { Result } from "./controls";
import { museCopy as t } from "./copy";
import "./muse.css";

type Tab = keyof typeof t.tabs;

export function MuseView({ onBack }: { onBack?: () => void }) {
  const { access, offline, connect } = useMuseConnection();
  return <section className="muse-surface" aria-label="Muse">
    {onBack && <div className="muse-back"><Button variant="ghost" icon={<ArrowLeft size={15} />} onClick={onBack}>{t.back}</Button></div>}
    {access ? <Connected key={access.generation} access={access} connect={connect} /> : (
      <div className="muse-empty"><Bot size={30} /><h1>Muse</h1><p role="status">{offline ? t.offline : t.connection}</p>
        {offline && <Button onClick={connect} icon={<RefreshCw size={15} />}>{t.refresh}</Button>}
      </div>
    )}
  </section>;
}

function Connected({ access, connect }: { access: MuseAccess; connect: () => Promise<void> }) {
  const controller = useMuseController(access, connect);
  const { error, notice, pending, reconcile, busy } = controller;
  const grants = [...new Set(Object.values(access.missing).flat())];
  const [permissions, showPermissions] = useState(false);
  const blocked = !!access.missing.BotList;
  return <MuseContext.Provider value={controller}>
    <header className="muse-header">
      <Bot size={23} /><h1>Muse</h1><span>{t.global}</span>
      <div className="muse-actions">
        <Button variant="ghost" size="sm" icon={<ShieldCheck size={15} />} aria-expanded={permissions} onClick={() => showPermissions(!permissions)}>{t.access}</Button>
        <Button size="sm" icon={<RefreshCw size={14} />} onClick={() => { void connect(); controller.reload(); }}>{t.refresh}</Button>
      </div>
    </header>
    {(permissions || blocked) && <div className="muse-access">
      <h2>{blocked ? t.unauthorized : t.access}</h2>
      <p>{t.client} · {access.clientId ?? t.unknown} · Host {access.version}</p>
      {!!grants.length && <><p>{t.authHelp}</p><p className="muse-note">{t.missing}{(blocked && !permissions ? access.missing.BotList : grants)?.join(", ")}</p></>}
    </div>}
    {(error || notice || pending) && <div className="muse-feedback" aria-live="polite">
      {pending && !busy && <div className="muse-actions"><span>{t.uncertain}</span><code>{pending.namespace} / {pending.id}</code><Button size="sm" onClick={reconcile}>{t.reconcile}</Button></div>}
      {error && (!pending || error !== t.uncertain) ? <span role="alert" className="muse-error">{error}</span> : !pending && <span>{notice}</span>}
    </div>}
    {!blocked && <Inventory />}
  </MuseContext.Provider>;
}

function Inventory() {
  const m = useMuse();
  const bots = useMuseQuery("BotList", {}, 15000);
  const [selected, select] = useState("");
  const [creating, create] = useState(false);
  const [tab, setTab] = useState<Tab>("bot");
  const all = bots.data?.bots ?? [];
  const bot = all.find(b => b.botId === selected) ?? all[0];
  const active = bot?.enabled && bot.state === "ready" ? tab : "bot";
  const cards = useMuseQuery("CardList", bot?.enabled && bot.state === "ready" ? { botId: bot.botId, limit: 20 } : null, 10000);
  const pending = cards.data?.cards.filter(c => c.state === "pending" && c.expiresMs > Date.now()).length ?? 0;
  if (!bots.data) return <Result query={bots} />;
  return <>
    <div className="muse-nav">
      {bot && <select aria-label={t.bot} value={bot.botId} disabled={m.busy} onChange={e => { select(e.target.value); create(false); setTab("bot"); }}>
        {all.map(b => <option key={b.botId} value={b.botId}>{b.displayName} · {b.botId}</option>)}
      </select>}
      {bot && <nav aria-label={t.global}>{(Object.keys(t.tabs) as Tab[]).map(key => (
        <Button size="sm" variant="ghost" key={key} aria-current={!creating && active === key ? "page" : undefined} disabled={m.busy || (key !== "bot" && bot.state !== "ready")} onClick={() => { setTab(key); create(false); }}>
          {t.tabs[key]}{key === "cards" && pending > 0 && <span className="muse-count">{pending}{cards.data?.next && "+"}</span>}
        </Button>
      ))}</nav>}
      {bot && <Button size="sm" disabled={m.busy || !!m.missing("BotCreate")} onClick={() => create(true)}>{t.newBot}</Button>}
    </div>
    <div className="muse-body" key={bot?.botId}>
      {creating || !bot ? <CreateBot empty={!bot} done={id => { select(id); setTab("bot"); create(false); }} />
        : active === "bot" ? <BotPanel bot={bot} />
        : active === "goals" ? <GoalPanel botId={bot.botId} />
        : active === "cards" ? <SentinelInbox botId={bot.botId} />
        : active === "routines" ? <RoutinePanel botId={bot.botId} />
        : <DispatchPanel botId={bot.botId} />}
    </div>
  </>;
}
