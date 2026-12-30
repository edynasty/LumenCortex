import { useState } from "react";
import { useMuse, useMuseQuery } from "../../app/hooks/useMuse";
import type { BotView } from "../../lib/muse-types";
import { IdentityPanel } from "./IdentityPanel";
import { ChatPanel, type ChatProps } from "./ChatPanel";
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

export function BotPanel({ bot, ...chat }: { bot: BotView } & ChatProps) {
  const { botId, enabled, state } = bot;
  const ready = enabled && state === "ready";
  const bindings = useMuseQuery("BotBindingList", ready ? { botId } : null);
  const workspaces = useMuseQuery("Workspaces", ready ? {} : null);
  const [target, choose] = useState("");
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
      <ChatPanel {...chat} bot={bot} bindings={active} project={project} />
      <IdentityPanel botId={botId} />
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
    </>}
  </>;
}
