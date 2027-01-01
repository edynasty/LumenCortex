import { createContext, useContext, useLayoutEffect, useRef, useState } from "react";
import { ArrowLeft, Bot, RefreshCw, ShieldCheck } from "lucide-react";
import { MuseContext, useMuse, useMuseConnection, useMuseController, useMuseQuery } from "../../app/hooks/useMuse";
import type { MuseAccess } from "../../lib/muse-types";
import { Button } from "../primitives/Button";
import { BotPanel, CreateBot } from "./BotPanel";
import { useChat } from "./ChatPanel";
import { GoalPanel } from "./GoalPanel";
import { SentinelInbox, RoutinePanel } from "./SentinelInbox";
import { DispatchPanel } from "./DispatchPanel";
import { NotificationsPanel } from "./NotificationsPanel";
import { DeliveryPanel } from "./DeliveryPanel";
import { supports } from "./delivery-copy";
import { TargetPanel } from "./TargetPanel";
import { TargetContext, useDeliveryTarget } from "../../app/hooks/useDeliveryTarget";
import { Result } from "./controls";
import { museCopy as t } from "./copy";
import "./muse.css";

type Tab = keyof typeof t.tabs;
type Destination = { tab: Tab; id?: string; objective?: string };

const PageTitle = createContext<string>(t.bot);

export function MuseView({ title = t.bot, workspace, workspaceGeneration, onBack, initialObjective, onObjectiveConsumed }: {
  workspace?: string; workspaceGeneration?: number;
  title?: string;
  onBack?: () => void; initialObjective?: string; onObjectiveConsumed?: () => void;
}) {
  const target = useDeliveryTarget(workspace ?? "", workspaceGeneration);
  const { access, offline, connect } = useMuseConnection();
  // A new handoff may arrive on the already active tab. Only the first connected
  // inventory can take its text; reconnecting can reopen the tab, not the draft.
  const [entry, setEntry] = useState<Destination>({ tab: "bot" });
  useLayoutEffect(() => {
    if (initialObjective !== undefined) setEntry({ tab: "goals", objective: initialObjective });
    else setEntry(current => current.objective === undefined ? current : { tab: "goals" });
  }, [initialObjective]);
  useLayoutEffect(() => {
    if (!access || entry.objective === undefined || entry.objective !== initialObjective) return;
    setEntry({ tab: "goals" });
    onObjectiveConsumed?.();
  }, [access, entry, initialObjective, onObjectiveConsumed]);
  return <section className="muse-surface" aria-label={title}>
    {onBack && <div className="muse-back"><Button variant="ghost" icon={<ArrowLeft size={15} />} onClick={onBack}>{t.back}</Button></div>}
    <TargetContext.Provider value={target}>
    {workspace && <TargetPanel target={target} />}
    {access ? <PageTitle.Provider value={title}><Connected key={access.generation} access={access} connect={connect} entry={entry} /></PageTitle.Provider> : (
      <div className="muse-empty"><Bot size={30} /><h1>{title}</h1><p role="status">{offline ? t.offline : t.connection}</p>
        {offline && <Button onClick={connect} icon={<RefreshCw size={15} />}>{t.refresh}</Button>}
      </div>
    )}
    </TargetContext.Provider>
  </section>;
}

function Connected({ access, connect, entry }: { access: MuseAccess; connect: () => Promise<void>; entry: Destination }) {
  const controller = useMuseController(access, connect);
  return <MuseContext.Provider value={controller}><Inventory entry={entry} /></MuseContext.Provider>;
}

function Header({ status }: { status?: string }) {
  const { access, busy, pending, reconcile, error, notice, changed, reload } = useMuse();
  const title = useContext(PageTitle);
  const [permissions, showPermissions] = useState(false);
  const blocked = !!access.missing.BotList;
  const grants = [...new Set(Object.values(access.missing).flat())];
  return <>
    <header className="muse-header">
      <Bot size={23} /><h1>{title}</h1>
      {status ? <div role="status" className="muse-state">{status}</div> : <span>{t.global}</span>}
      <div className="muse-actions">
        <Button variant="ghost" size="sm" icon={<ShieldCheck size={15} />} aria-expanded={permissions} onClick={() => showPermissions(!permissions)}>{t.access}</Button>
        <Button size="sm" icon={<RefreshCw size={14} />} onClick={() => { changed(); reload(); }}>{t.refresh}</Button>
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
  </>;
}

function useInventory(entry: Destination) {
  const m = useMuse();
  const bots = useMuseQuery("BotList", {}, 15000);
  const [selected, select] = useState("");
  const [creating, create] = useState(false);
  const [route, go] = useState<Destination>(() => m.pending ? { tab: "goals" } : entry);
  const [handoff, advance] = useState(0);
  const lastEntry = useRef(entry);
  useLayoutEffect(() => {
    // The mount already took its entry. Change the form key once per later
    // handoff, never for an effect replay or a receipt state change.
    if (entry === lastEntry.current) return;
    lastEntry.current = entry;
    if (entry.objective === undefined) return;
    create(false);
    go(m.pending ? { tab: "goals" } : entry);
    advance(n => n + 1);
  }, [entry, m.pending]);
  const all = bots.data?.bots ?? [];
  const bot = all.find(b => b.botId === selected) ?? all[0];
  const ready = bot?.enabled && bot.state === "ready" ? bot.botId : "";
  const active = ready ? route.tab : "bot";
  useLayoutEffect(() => {
    // GoalPanel now owns the draft. A bot refresh or remount must not seed it again.
    if (active === "goals" && !creating && route.objective !== undefined) go({ tab: "goals" });
  }, [active, creating, route.objective]);
  const choose = (id: string) => { select(id); create(false); go({ tab: "bot" }); };
  return { bots, all, bot, ready, active, route, go, handoff, creating, create, choose };
}

function Inventory({ entry }: { entry: Destination }) {
  const home = useInventory(entry);
  const { bots, bot, ready } = home;
  const m = useMuse();
  if (!bots.data) return <><Header />{!m.missing("BotList") && <Result query={bots} />}</>;
  // The same botId can acquire a different main Session between two polls.
  // Keep the route above this boundary, but never reuse drafts or query results.
  return <Home key={`${bot?.botId}:${bot?.revision}:${!!ready}`} {...home} />;
}

function Home({ bots, all, bot, ready, active, route, go, handoff, creating, create, choose }: ReturnType<typeof useInventory>) {
  const m = useMuse();
  const chat = useChat(ready, bots.invalidated);
  const cards = useMuseQuery("CardList", ready ? { botId: ready, limit: 50 } : null, 5000);
  const goals = useMuseQuery("GoalList", ready ? { botId: ready, limit: 50 } : null, 6000);
  const currentCards = cards.invalidated ? undefined : cards.data;
  const currentGoals = goals.invalidated ? undefined : goals.data;
  const pending = currentCards?.cards.filter(c => c.state === "pending" && c.expiresMs > Date.now()).length ?? 0;
  const waiting = currentGoals?.goals.find(g => g.state === "waiting_dispatch");
  const partial = !currentGoals || !!currentGoals.next || !currentCards || !!currentCards.next;
  const status = chat.activity || (pending ? t.decisionPending : waiting ? t.dispatchPending : partial ? t.statusUnknown : t.idle);
  const onCard = (id: string) => go({ tab: "cards", id });
  return <>
    <Header status={ready && !creating ? status : undefined} />
    <div className="muse-nav">
      {bot && <select aria-label={t.bot} value={bot.botId} disabled={m.busy} onChange={e => choose(e.target.value)}>
        {all.map(b => <option key={b.botId} value={b.botId}>{b.displayName} · {b.botId}</option>)}
      </select>}
      {bot && <nav aria-label={t.global}>{(Object.keys(t.tabs) as Tab[]).filter(key => key !== "delivery" || supports(m.access.version, 21) && (!m.missing("GoalGetV2") || !m.missing("RosterList") && supports(m.access.version, 25))).map(key => (
        <Button size="sm" variant="ghost" key={key} aria-current={!creating && active === key ? "page" : undefined} disabled={m.busy || (key !== "bot" && !ready)} onClick={() => { go({ tab: key }); create(false); }}>
          {t.tabs[key]}{key === "cards" && pending > 0 && <span className="muse-count">{pending}{currentCards?.next && "+"}</span>}
        </Button>
      ))}</nav>}
      {bot && <Button size="sm" disabled={m.busy || !!m.missing("BotCreate")} onClick={() => create(true)}>{t.newBot}</Button>}
    </div>
    <div className="muse-body">
      {creating || !bot ? <CreateBot empty={!bot} done={choose} />
        : active === "bot" ? <BotPanel bot={bot} chat={chat} onCard={onCard} onRoutine={id => go({ tab: "routines", id })}
          onGoal={objective => go({ tab: "goals", objective })} waiting={waiting?.goalId} onWaiting={id => go({ tab: "goals", id })} />
        : active === "goals" ? <GoalPanel key={route.id ?? handoff} botId={bot.botId} initialObjective={route.objective} initialGoalId={route.id} onCard={onCard} onDispatch={id => go({ tab: "dispatch", id })} />
        : active === "cards" ? <SentinelInbox key={route.id} botId={bot.botId} initialCardId={route.id} />
        : active === "routines" ? <RoutinePanel key={route.id} botId={bot.botId} initialRoutineId={route.id} />
        : active === "delivery" ? <DeliveryPanel botId={bot.botId} onDispatch={id => go({ tab: "dispatch", id })} />
        : active === "notifications" ? <NotificationsPanel botId={bot.botId} />
        : <DispatchPanel key={route.id} botId={bot.botId} initialDispatchId={route.id} />}
    </div>
  </>;
}
