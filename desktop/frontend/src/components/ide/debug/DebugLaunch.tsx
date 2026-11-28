/*
 * Run and Debug's launch form (module-4-debug DESIGN §3.4): a debugger the open project found, a
 * program inside the checkout and its argument line. An unavailable debugger stays listed with Core's
 * reason, so the person sees why it cannot start instead of a failed launch.
 */
import { useEffect, useId, useState, type FormEvent } from "react";
import type { AppCopy } from "../../../lib/i18n/app-copy";
import type { ProgramDebugAdapter } from "../../../lib/program-debug-types";
import { Button } from "../../primitives/Button";
import { Icon } from "../../primitives/Icon";
import { DesktopSelect } from "../../primitives/Select";
import { splitArgs } from "./debug-model";
import { lastLaunch, MAX_ARGS, MAX_PROGRAM, rememberLaunch } from "./launch-memory";
import type { LaunchRequest } from "./useProgramDebug";

type Props = {
  root: string;
  adapters: readonly ProgramDebugAdapter[];
  busy: boolean;
  labels: AppCopy;
  onLaunch: (request: LaunchRequest) => void;
};

function initialAdapter(adapters: readonly ProgramDebugAdapter[], remembered: string): string {
  if (adapters.some((adapter) => adapter.id === remembered)) return remembered;
  return (adapters.find((adapter) => adapter.available) ?? adapters[0])?.id ?? "";
}

export function DebugLaunch({ root, adapters, busy, labels, onLaunch }: Props) {
  const [form, setForm] = useState(() => {
    const remembered = lastLaunch(root);
    return { ...remembered, adapter: initialAdapter(adapters, remembered.adapter) };
  });
  const ids = useId();
  useEffect(() => {
    setForm((current) => adapters.some((adapter) => adapter.id === current.adapter) ? current : { ...current, adapter: initialAdapter(adapters, "") });
  }, [adapters]);

  const chosen = adapters.find((adapter) => adapter.id === form.adapter);
  const args = splitArgs(form.args);
  const program = form.program.trim();
  const ready = Boolean(chosen?.available && program && args && !busy);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!ready || !chosen || !args) return;
    rememberLaunch(root, form);
    onLaunch({ adapterId: chosen.id, program, args });
  };

  return (
    <form className="rd-launch" onSubmit={submit} aria-label={labels.rdLaunch}>
      <div className="rd-field">
        <span className="rd-label">{labels.rdAdapter}</span>
        <DesktopSelect
          ariaLabel={labels.rdAdapter}
          value={form.adapter}
          placeholder={labels.rdAdapter}
          onChange={(adapter: string) => setForm({ ...form, adapter })}
          options={adapters.map((adapter) => ({
            value: adapter.id,
            label: adapter.id,
            description: [adapter.language, adapter.available ? adapter.version : ""].filter(Boolean).join(" · "),
            ...(adapter.available ? {} : { badge: labels.rdAdapterUnavailable, badgeTone: "warning" as const }),
          }))}
        />
        {chosen && !chosen.available ? <p className="rd-hint is-warning">{chosen.reason || labels.rdAdapterUnavailable}</p> : null}
      </div>
      <label className="rd-field" htmlFor={`${ids}-program`}>
        <span className="rd-label">{labels.rdProgram}</span>
        <input
          id={`${ids}-program`}
          className="input rd-input"
          value={form.program}
          maxLength={MAX_PROGRAM}
          spellCheck={false}
          autoCapitalize="off"
          autoCorrect="off"
          placeholder={labels.rdProgramPlaceholder}
          onChange={(event) => setForm({ ...form, program: event.target.value })}
        />
      </label>
      <label className="rd-field" htmlFor={`${ids}-args`}>
        <span className="rd-label">{labels.rdArgs}</span>
        <input
          id={`${ids}-args`}
          className="input rd-input"
          value={form.args}
          maxLength={MAX_ARGS}
          spellCheck={false}
          autoCapitalize="off"
          autoCorrect="off"
          placeholder={labels.rdArgsPlaceholder}
          aria-invalid={args === null}
          onChange={(event) => setForm({ ...form, args: event.target.value })}
        />
        {args === null ? <span className="rd-hint is-error">{labels.rdArgsUnclosed}</span> : null}
      </label>
      <Button type="submit" variant="primary" size="sm" icon={<Icon name="run" size={13} />} disabled={!ready} title="F5">
        {labels.rdStart}
      </Button>
    </form>
  );
}
