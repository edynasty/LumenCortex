import { useLayoutEffect, useRef, useState } from "react";
import { MessageSquarePlus, Wrench } from "lucide-react";
import { useMuse, useMuseQuery, type MuseQuery } from "../../app/hooks/useMuse";
import type { BotBindingView, BotChatHistoryView, BotChatListView, BotChatView, BotView } from "../../lib/muse-types";
import { Button } from "../primitives/Button";
import { ActionButton, Pages, Result } from "./controls";
import { museCopy as t } from "./copy";

const titleOf = (v: BotChatView) => v.chatId === "main" ? t.main : v.title;
const encoder = new TextEncoder();
export interface ChatState {
  page: MuseQuery<BotChatListView>;
  history: MuseQuery<BotChatHistoryView>;
  chatId: string; after: string; before: number; activity: string; idle: boolean;
  move(after: string): void; older(before: number): void; select(id: string): void;
  draft: string; edit(text: string): void; sent(): void; deleted(): void;
}

type Draft = { text: string; version: symbol };
// Home survives Muse tab changes, but not a Bot or generation change.
export function useChat(botId: string, botInvalidated: boolean): ChatState {
  const [local, set] = useState({ after: "", before: 0, selected: "", drafts: {} as Record<string, Draft> });
  const { after, before, selected, drafts } = local;
  const page = useMuseQuery("BotChatList", botId ? { botId, after, limit: 50 } : null, 5000);
  // The slot can resolve before BotList confirms the revision that owns these drafts.
  const slot = botInvalidated || page.invalidated ? undefined : page.data;
  const running = slot?.runningChat;
  const chatId = selected || running?.chatId || "main";
  if (!selected && page.data) set({ ...local, selected: chatId }); // Pin once; background work must not redirect a draft.
  const history = useMuseQuery("BotChatHistory", botId && (selected || page.data) ? { botId, chatId, before, limit: 40 } : null, 3000);
  const h = history.invalidated ? undefined : history.data;
  // Never attribute a previous Turn's step or tool to an anonymous reservation.
  const sameTurn = running && running.chatId === chatId && running.turnId && running.turnId === h?.chat.turnId && h.chat.state === "running";
  const idle = slot?.busy === false && !!h && h.chat.state !== "running";
  const activity = slot?.busy
    ? sameTurn ? [t.executing, h.step ? t.step(h.step) : "", h.tool].filter(Boolean).join(" · ")
      : running ? `${t.executing} · ${titleOf(running)}` : t.executing
    : !idle ? t.statusUnknown : h.chat.state === "awaiting_card" ? t.decisionPending : "";

  const version = drafts[chatId]?.version;
  const edit = (text: string) => set(prev => {
    const next = { ...prev.drafts };
    if (text) next[chatId] = { text, version: Symbol() };
    else delete next[chatId];
    return { ...prev, drafts: next };
  });
  // A delayed receipt can arrive after another edit or a change of conversation.
  const clear = (deleted: boolean) => set(prev => {
    if (!deleted && prev.drafts[chatId]?.version !== version) return prev;
    const next = { ...prev.drafts };
    delete next[chatId];
    const reset = deleted && prev.selected === chatId;
    return reset ? { after: "", before: 0, selected: "main", drafts: next } : { ...prev, drafts: next };
  });
  return {
    page, after, before, history, chatId, activity, idle,
    move: after => set(prev => ({ ...prev, after })), older: before => set(prev => ({ ...prev, before })),
    select: selected => set(prev => ({ ...prev, selected, before: 0 })),
    draft: drafts[chatId]?.text ?? "", edit, sent: () => clear(false), deleted: () => clear(true),
  };
}

export type ChatProps = {
  chat: ChatState;
  onCard: (id: string) => void;
  onRoutine: (id: string) => void;
  onGoal: (objective: string) => void;
  waiting?: string;
  onWaiting: (id: string) => void;
};

// Each loaded page gets its own scroll intent. A historical page starts at the
// top and never follows a refresh; the latest page starts at the bottom.
function ChatLog({ history, latest, children }: React.PropsWithChildren<{ history: BotChatHistoryView; latest: boolean }>) {
  const thread = useRef<HTMLDivElement>(null);
  const pinned = useRef(true);
  useLayoutEffect(() => {
    const node = thread.current;
    if (node && latest && pinned.current) node.scrollTop = node.scrollHeight;
  }, [latest, history.messages]);
  return <div role="log" aria-label={titleOf(history.chat)} className="muse-thread" ref={thread} tabIndex={0}
    onScroll={latest ? ({ currentTarget: node }) => {
      // Capture the gap before a poll adds height, not after React commits it.
      pinned.current = node.scrollHeight - node.clientHeight - node.scrollTop <= 24;
    } : undefined}>
    {children}
  </div>;
}

export function ChatPanel({ bot, bindings, project, chat, onCard, onRoutine, onGoal, waiting, onWaiting }: ChatProps & {
  bot: BotView; bindings: BotBindingView[]; project: (id: string) => string;
}) {
  const { botId } = bot;
  const m = useMuse();
  const { page, history, chatId, select, before, older } = chat;
  const [creating, create] = useState(false);
  const [topic, name] = useState("");
  const [binding, bind] = useState("");
  const { draft, edit } = chat;
  const oversized = draft.length > 2048 && encoder.encode(draft).length > 8192;
  const longTopic = topic.length > 40 && encoder.encode(topic.trim()).length > 160;
  const h = history.data;
  const current = h?.chat;
  const blocked = current?.bindingState === "blocked" || page.data?.chats.some(c => c.chatId === chatId && c.bindingState === "blocked");
  const running = current?.state === "running";
  const awaitingCard = current?.state === "awaiting_card";
  const locked = running || awaitingCard || history.refreshing;
  const control = { botId, chatId, expectedRevision: current?.revision ?? 0 };
  const available = page.data?.chats ?? [];
  return <section className="muse-section" aria-label={t.talk}>
    <div className="muse-actions">
      <select aria-label={t.talk} disabled={m.busy} value={chatId} onChange={e => select(e.target.value)}>
        {!available.some(c => c.chatId === chatId) && <option value={chatId}>{current ? titleOf(current) : t.unknown}</option>}
        {available.map(c => <option key={c.chatId} value={c.chatId}>{titleOf(c)}{c.bindingState === "blocked" && ` · ${t.bindingLost}`}{c.archived && ` · ${t.archived}`}</option>)}
      </select>
      <Button icon={<MessageSquarePlus size={15} />} size="sm" disabled={m.busy || !!m.missing("BotChatCreate")} aria-expanded={creating} onClick={() => create(!creating)}>{t.side}</Button>
      {current && chatId !== "main" && <>
        <ActionButton op="BotChatArchive" body={{ ...control, archived: !current.archived }} disabled={locked || (blocked && current.archived)}>{current.archived ? t.restore : t.archive}</ActionButton>
        {current.archived && <ActionButton danger op="BotChatDelete" body={control} disabled={locked} confirm={t.purgeHint} committed={chat.deleted}>{t.purge}</ActionButton>}
      </>}
    </div>
    <Result query={page} />
    <Pages after={chat.after} next={page.data?.next} move={chat.move} />
    {creating && <div className="muse-stack">
      <div className="muse-actions">
        <input aria-label={t.topic} placeholder={t.topic} disabled={m.busy} value={topic} onChange={e => name(e.target.value)} />
        <select aria-label={t.workspace} disabled={m.busy} value={binding} onChange={e => bind(e.target.value)}>
          <option value="">{t.noBinding}</option>{bindings.map(b => <option key={b.bindingId} value={b.bindingId}>{project(b.workspaceId)}</option>)}
        </select>
        <ActionButton op="BotChatCreate" primary body={{ botId, title: topic.trim(), bindingId: binding || undefined }}
          disabled={!topic.trim() || longTopic || (!!binding && !bindings.some(b => b.bindingId === binding))}
          done={v => { select(v.chatId); create(false); name(""); bind(""); }}>{t.confirm}</ActionButton>
      </div>
      <p className="muse-note">{longTopic ? t.topicSize : t.threadHint}</p>
    </div>}
    <Result query={history} />
    {blocked && <p role="status" className="muse-note">{t.bindingLostHint}</p>}
    {h && <>
      <div className="muse-actions">
        {h.chat.bindingId && <span className="muse-state">{t.workspace} · {project(bindings.find(b => b.bindingId === h.chat.bindingId)?.workspaceId ?? h.chat.bindingId)}</span>}
        {h.chat.state && <span className="muse-note">{t.state(h.chat.state)}</span>}
        {h.next !== undefined && h.next > 0 && <Button size="sm" onClick={() => older(h.next!)}>{t.older}</Button>}
        {before > 0 && <Button size="sm" onClick={() => older(0)}>{t.latest}</Button>}
        {waiting && <Button size="sm" disabled={m.busy} onClick={() => onWaiting(waiting)}>{t.dispatchPending} · {waiting}</Button>}
        {running && h.chat.turnId && <ActionButton op="BotTurnCancel" body={{ botId, turnId: h.chat.turnId }} confirm={t.cancelling}>{t.cancel}</ActionButton>}
      </div>
      {!blocked && (h.messages.length > 0 ? <ChatLog key={`${botId}:${chatId}:${before}`} history={h} latest={!before}>
        {h.messages.map(row => <div className="muse-message" key={row.seq} data-owner={row.role}>
          <strong>{row.role === "user" ? t.you : bot.displayName}</strong>
          {row.text && <p>{row.text}</p>}{row.truncated && <p className="muse-note">{t.omitted}</p>}
          {row.tool && <div className="muse-actions">
            <span className="muse-state"><Wrench size={12} /> {row.tool}</span>
            {row.cardId && <Button size="sm" disabled={m.busy} onClick={() => onCard(row.cardId!)}>{t.cardLink}</Button>}
            {row.routineId && <Button size="sm" disabled={m.busy} onClick={() => onRoutine(row.routineId!)}>{t.routineLink}</Button>}
          </div>}
        </div>)}
      </ChatLog> : <p className="muse-note">{t.threadHint}</p>)}
      {!h.chat.archived && !before && <>
        <textarea rows={3} aria-label={t.compose} placeholder={t.compose} value={draft} disabled={m.busy || blocked} onChange={e => edit(e.target.value)} />
        {oversized && <p className="muse-error" role="alert">{t.chatSize}</p>}
        <div className="muse-actions">
          <ActionButton op="BotChatSend" body={{ botId, chatId, input: draft }} disabled={awaitingCard || blocked || !chat.idle || !draft.trim() || oversized} committed={chat.sent} primary>{t.send}</ActionButton>
          <Button size="sm" disabled={m.busy || !!m.missing("GoalCreate")} onClick={() => onGoal(draft.trim())}>{t.goalLink}</Button>
        </div>
      </>}
    </>}
  </section>;
}
