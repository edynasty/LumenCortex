/*
 * The host conversation's debugging grant (module-4-debug DESIGN §3.3). Without it the view is this
 * card and nothing else, so there is never a launch button that cannot work. With it the three
 * switches live in a collapsed Permissions part; turning one off ends the debug sessions Core started
 * under it, so with live sessions the person is asked first.
 */
import { useId, useState } from "react";
import type { AppCopy } from "../../../lib/i18n/app-copy";
import type { ProgramDebugGrant } from "../../../lib/program-debug-types";
import { Button } from "../../primitives/Button";
import { Dialog } from "../../primitives/Dialog";
import { Icon } from "../../primitives/Icon";
import { fill } from "../../timeline/timeline-copy";
import { DebugSection } from "./DebugSection";

type GrantProps = { title: string; busy: boolean; labels: AppCopy; onGrant: (grant: ProgramDebugGrant) => void };

export function DebugGrantCard({ title, busy, labels, onGrant }: GrantProps) {
  const [attach, setAttach] = useState(false);
  const [evaluate, setEvaluate] = useState(false);
  const ids = useId();
  return (
    <div className="rd-grant" role="region" aria-labelledby={`${ids}-title`}>
      <Icon name="permission" size={18} className="rd-grant-glyph" />
      <h3 id={`${ids}-title`}>{fill(labels.rdGrantTitle, { title })}</h3>
      <p>{labels.rdGrantBody}</p>
      <label className="rd-check">
        <input type="checkbox" checked={attach} onChange={(event) => setAttach(event.target.checked)} />
        <span>{labels.rdGrantAttach}</span>
      </label>
      <label className="rd-check">
        <input type="checkbox" checked={evaluate} onChange={(event) => setEvaluate(event.target.checked)} />
        <span>{labels.rdGrantEvaluate}</span>
      </label>
      <Button variant="primary" size="sm" disabled={busy} onClick={() => onGrant({ enabled: true, allowAttach: attach, allowEvaluate: evaluate })}>
        {labels.rdGrantAllow}
      </Button>
    </div>
  );
}

type PermissionsProps = { grant: ProgramDebugGrant; live: number; busy: boolean; labels: AppCopy; onGrant: (grant: ProgramDebugGrant) => void };

export function DebugPermissions({ grant, live, busy, labels, onGrant }: PermissionsProps) {
  const [pending, setPending] = useState<ProgramDebugGrant | null>(null);
  const change = (next: ProgramDebugGrant) => {
    const narrows = (grant.enabled && !next.enabled) || (grant.allowAttach && !next.allowAttach) || (grant.allowEvaluate && !next.allowEvaluate);
    if (narrows && live > 0) setPending(next);
    else onGrant(next);
  };
  const row = (key: keyof ProgramDebugGrant, label: string) => (
    <label className="rd-check">
      <input
        type="checkbox"
        checked={grant[key]}
        disabled={busy || (key !== "enabled" && !grant.enabled)}
        onChange={(event) => change({ ...grant, [key]: event.target.checked })}
      />
      <span>{label}</span>
    </label>
  );
  return (
    <DebugSection title={labels.rdPermissions} defaultOpen={false}>
      <div className="rd-permissions">
        {row("enabled", labels.rdGrantEnabled)}
        {row("allowAttach", labels.rdGrantAttach)}
        {row("allowEvaluate", labels.rdGrantEvaluate)}
        {live > 0 ? <p className="rd-hint">{labels.rdGrantLater}</p> : null}
      </div>
      <Dialog
        open={pending !== null}
        title={labels.rdNarrowTitle}
        description={fill(labels.rdNarrowBody, { n: live })}
        closeLabel={labels.cancel}
        onOpenChange={(open) => { if (!open) setPending(null); }}
        footer={
          <>
            <Button onClick={() => setPending(null)}>{labels.cancel}</Button>
            <Button variant="danger" onClick={() => { const next = pending; setPending(null); if (next) onGrant(next); }}>{labels.rdNarrowConfirm}</Button>
          </>
        }
      />
    </DebugSection>
  );
}
