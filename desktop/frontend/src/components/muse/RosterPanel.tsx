import { useState } from "react";
import { useMuse, useMuseQuery } from "../../app/hooks/useMuse";
import type { RosterSeatSpec, SeatPage } from "../../lib/muse-types";
import { Button } from "../primitives/Button";
import { ActionButton, Facts, Field, Pages, Result } from "./controls";
import { Amount, fieldValue, lines, text } from "./CandidateFields";
import { museCopy as t } from "./copy";
import { d, deliveryState } from "./delivery-copy";

const caps = [
  ["maxRequests", t.requests],
  ["maxTools", t.tools],
  ["maxActiveMs", t.wall],
  ["maxExtDispatches", d.extCount],
  ["maxExtWallMs", d.extTime],
] as const;
type Scope = { botId: string; bindingId: string };

function SeatEditor({ botId, bindingId, item, done }: Scope & { item?: SeatPage["items"][number]; done: () => void }) {
  const m = useMuse();
  const s = item?.spec;
  return (
    <form
      className="muse-stack delivery-group"
      onSubmit={async (event) => {
        event.preventDefault();
        const f = new FormData(event.currentTarget);
        const spec: RosterSeatSpec = {
          bindingId,
          displayName: text(f, "name"),
          profileId: text(f, "profile"),
          originSessionId: text(f, "origin") || undefined,
          paths: lines(f, "paths"),
          maxRequests: 0,
          maxTools: 0,
          maxActiveMs: 0,
          maxExtDispatches: 0,
          maxExtWallMs: 0,
        };
        for (const [field] of caps) spec[field] = Number(f.get(field));
        const result = item
          ? await m.act(
              "RosterUpdate",
              {
                botId,
                bindingId,
                seatId: item.receipt.seatId,
                expectedRevision: item.receipt.revision,
                state: item.receipt.state === "active" ? "active" : "paused",
                spec,
              },
              done
            )
          : await m.act("RosterAppoint", { botId, spec }, done);
        if (result) done();
      }}
    >
      <div className="muse-grid">
        <Field title={d.seatName}>
          <input name="name" required maxLength={160} defaultValue={s?.displayName} />
        </Field>
        <Field title={d.seatProfile}>
          <input name="profile" defaultValue={s?.profileId} placeholder="default" />
        </Field>
        <Field title={d.seatSource}>
          <input name="origin" readOnly={!!item} defaultValue={s?.originSessionId} />
        </Field>
        <Field title={t.paths}>
          <textarea name="paths" defaultValue={fieldValue(s?.paths)} />
        </Field>
        {caps.map(([name, title]) => (
          <Amount key={name} name={name} title={title} value={s?.[name] ?? 0} />
        ))}
      </div>
      <div className="muse-actions">
        <Button
          type="submit"
          disabled={m.busy || !!m.pending || !!m.missing(item ? "RosterUpdate" : "RosterAppoint")}
          variant="primary"
        >
          {t.save}
        </Button>
        <Button disabled={m.busy} onClick={done}>
          {t.cancel}
        </Button>
      </div>
    </form>
  );
}

export function RosterPanel({ botId, bindingId }: Scope) {
  const m = useMuse();
  const [cursor, move] = useState("");
  const [editing, edit] = useState("");
  const page = useMuseQuery("RosterList", { botId, bindingId, cursor, limit: 10 });
  const done = () => {
    edit("");
    move("");
  };
  return (
    <section className="muse-stack">
      <p>{d.seatHelp}</p>
      {editing === "new" ? (
        <SeatEditor botId={botId} bindingId={bindingId} done={done} />
      ) : (
        !m.missing("RosterAppoint") && (
          <Button size="sm" onClick={() => edit("new")}>
            {d.newSeat}
          </Button>
        )
      )}
      <Result query={page} empty={!page.data?.items.length} />
      {page.data?.items.map((item) => {
        const {
          spec,
          receipt: { seatId, revision, state },
        } = item;
        const cas = { botId, bindingId, seatId, expectedRevision: revision };
        const active = state === "active",
          paused = state === "paused";
        const disabled = page.refreshing || !!editing;
        return (
          <section key={seatId} className="muse-section">
            <div className="muse-row">
              <h2>{spec.displayName}</h2>
              <span className="muse-state">{deliveryState(state)}</span>
            </div>
            <Facts
              rows={[
                [t.id, seatId],
                [t.revision, revision],
                [d.seatProfile, spec.profileId || "default"],
                [t.scope, fieldValue(spec.paths) || t.readOnly],
                ...caps.map(([key, label]): [string, number] => [label, spec[key]]),
              ]}
            />
            {editing === seatId ? (
              <SeatEditor key={revision} botId={botId} bindingId={bindingId} item={item} done={done} />
            ) : (
              (active || paused) && (
                <div className="muse-actions">
                  {!m.missing("RosterUpdate") && (
                    <>
                      <Button size="sm" disabled={disabled} onClick={() => edit(seatId)}>
                        {d.edit}
                      </Button>
                      <ActionButton
                        op="RosterUpdate"
                        disabled={disabled}
                        body={{ ...cas, spec, state: active ? "paused" : "active" }}
                        confirm={active ? d.seatPause : t.approvalWarning}
                      >
                        {active ? d.suspend : d.activate}
                      </ActionButton>
                    </>
                  )}
                  <ActionButton op="RosterClone" body={cas} disabled={disabled} done={done}>
                    {d.clone}
                  </ActionButton>
                  <ActionButton op="RosterArchive" body={cas} disabled={disabled} danger confirm={d.seatArchive}>
                    {t.archive}
                  </ActionButton>
                </div>
              )
            )}
          </section>
        );
      })}
      {!editing && <Pages after={cursor} next={page.data?.nextCursor} move={move} />}
    </section>
  );
}
