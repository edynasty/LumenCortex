import { useState, type FormEvent } from "react";
import { useMuse, useMuseQuery } from "../../app/hooks/useMuse";
import type { BotMemoryView, BotView } from "../../lib/muse-types";
import { Button } from "../primitives/Button";
import { ActionButton, Facts, Field, Result } from "./controls";
import { museCopy as t } from "./copy";

export function CreateBot({ empty, done }: { empty: boolean; done: (id: string) => void }) {
  const m = useMuse();
  return <form className="muse-section" onSubmit={async e => {
    e.preventDefault();
    const data = new FormData(e.currentTarget);
    const b = await m.act("BotCreate", { botId: String(data.get("id")).trim(), displayName: String(data.get("name")).trim() });
    if (b) done(b.botId);
  }}>
    <h2>{t.newBot}</h2>{empty && <p>{t.noBot}</p>}
    <Field title={t.botId}><input name="id" defaultValue={empty ? "muse" : ""} required /></Field>
    <Field title={t.displayName}><input name="name" defaultValue={empty ? "Muse" : ""} required /></Field>
    {m.missing("BotCreate") && <p className="muse-note">{t.missing + m.missing("BotCreate")}</p>}
    <Button type="submit" variant="primary" disabled={m.busy || !!m.pending || !!m.missing("BotCreate")}>{t.create}</Button>
  </form>;
}

export function BotPanel({ bot }: { bot: BotView }) {
  const { botId, enabled, state } = bot;
  const ready = enabled && state === "ready";
  const bindings = useMuseQuery("BotBindingList", ready ? { botId } : null);
  const workspaces = useMuseQuery("Workspaces", ready ? {} : null);
  const memory = useMuseQuery("BotMemoryGet", ready ? { botId } : null);
  const [target, choose] = useState("");
  const [turn, setTurn] = useState("");
  const [text, edit] = useState("");
  const [bindingId, bind] = useState("");
  const reply = useMuseQuery("BotTurnGet", ready && turn ? { botId, turnId: turn } : null, 3500);
  const busyTurn = !!turn && (reply.loading || ["running", "admitted", "pending", "queued", "cancelling"].includes(reply.data?.state ?? ""));
  const m = useMuse();
  const active = bindings.data?.bindings.filter(b => b.state === "active") ?? [];
  const choices = workspaces.data?.filter(w => w.state === "ready" && w.trusted && !active.some(b => b.workspaceId === w.id)) ?? [];
  const project = (id: string) => workspaces.data?.find(w => w.id === id)?.name || id;
  return <>
    <section className="muse-section">
      <div className="muse-actions"><h2>{bot.displayName}</h2><span className="muse-state">{t.state(state)}</span>
        <ActionButton op="BotSetEnabled" body={{ botId, enabled: !enabled }} confirm={enabled ? t.stopBot : undefined} primary={!enabled}>{enabled ? t.disable : t.enable}</ActionButton>
      </div>
      <Facts rows={[[t.botId, botId], [t.revision, bot.revision], [t.reason, bot.reason]]} />
    </section>
    {ready && <>
      <section className="muse-section">
        <h2>{t.talk}</h2><p className="muse-note">{t.turnHint}</p>
        <textarea aria-label={t.talk} rows={3} value={text} onChange={e => edit(e.target.value)} disabled={m.busy} />
        <div className="muse-actions">
          <select aria-label={t.workspace} value={bindingId} onChange={e => bind(e.target.value)}><option value="">{t.noBinding}</option>
            {active.map(b => <option key={b.bindingId} value={b.bindingId}>{project(b.workspaceId)}</option>)}
          </select>
          <ActionButton op="BotTurnStart" primary body={{ botId, input: text, bindingId: bindingId || undefined }} disabled={busyTurn || !text.trim() || (!!bindingId && !active.some(b => b.bindingId === bindingId))}
            done={r => { setTurn(r.turnId); edit(""); }}>{t.send}</ActionButton>
        </div>
        <form className="muse-actions" onSubmit={e => { e.preventDefault(); setTurn(String(new FormData(e.currentTarget).get("turn")).trim()); }}>
          <input key={turn} name="turn" aria-label={t.turnId} placeholder={t.turnId} defaultValue={turn} required /><Button size="sm" type="submit">{t.lookup}</Button>
        </form>
        <Result query={reply} />
        {reply.data && <><Facts rows={[[t.stateLabel, t.state(reply.data.state)], [t.reason, reply.data.reason], [t.reply, reply.data.text]]} />
          {["running", "admitted", "pending"].includes(reply.data.state) && <ActionButton op="BotTurnCancel" body={{ botId, turnId: turn }} confirm={t.cancelling}>{t.cancel}</ActionButton>}
        </>}
      </section>
      <section className="muse-section"><h2>{t.bindings}</h2><p className="muse-note">{t.bindingHint}</p>
        <Result query={bindings} empty={!bindings.data?.bindings.length} /><Result query={workspaces} />
        {bindings.data?.bindings.map(b => <div className="muse-row" key={b.bindingId}>
          <div><strong>{project(b.workspaceId)}</strong><p>{b.bindingId} · {t.state(b.state)} {b.reason}</p></div>
          {b.state === "active" && <ActionButton op="BotBindingRevoke" body={{ botId, bindingId: b.bindingId }} confirm={t.removeConfirm}>{t.remove}</ActionButton>}
        </div>)}
        <div className="muse-actions"><select aria-label={t.target} value={target} onChange={e => choose(e.target.value)}><option value="">{t.choose}</option>
          {choices.map(w => <option key={w.id} value={w.id}>{w.name} · {w.id}</option>)}
        </select><ActionButton op="BotBindingPut" body={{ botId, workspaceId: target }} disabled={!choices.some(w => w.id === target)} done={() => choose("")}>{t.bind}</ActionButton></div>
      </section>
      <Result query={memory} />{memory.data && <Memory botId={botId} value={memory.data} />}
    </>}
  </>;
}

function Memory({ botId, value }: { botId: string; value: BotMemoryView }) {
  const [draft, set] = useState<{ base: string; content: string }>();
  const m = useMuse();
  const conflict = draft && draft.base !== value.digest;
  const save = async (e: FormEvent) => {
    e.preventDefault();
    if (!draft || conflict) return;
    const result = await m.act("BotMemoryUpdate", { botId, expectedDigest: draft.base, content: draft.content });
    if (result) set(undefined);
  };
  return <form className="muse-section" onSubmit={save}>
    <h2>{t.memory}</h2><p>{t.stable}</p><code>{value.digest}</code>
    <textarea rows={6} aria-label={t.memory} disabled={m.busy} value={draft?.content ?? value.content} onChange={e => set({ base: draft?.base ?? value.digest, content: e.target.value })} />
    {conflict && <><p role="alert">{t.conflict}</p><pre>{value.content}</pre><div className="muse-actions">
      <Button onClick={() => set(undefined)}>{t.useRemote}</Button><Button onClick={() => set({ ...draft, base: value.digest })}>{t.compare}</Button>
    </div></>}
    <Button type="submit" disabled={!draft || !!conflict || m.busy || !!m.pending || !!m.missing("BotMemoryUpdate")}>{t.save}</Button>
  </form>;
}
