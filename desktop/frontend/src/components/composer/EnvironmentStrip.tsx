import { useContext, useState, type ReactNode } from "react";
import { HarnessContext, harnessName } from "../../app/hooks/useHarness";
import type { Place } from "../../lib/projects";
import type { RuntimeKind, SessionRuntimeView } from "../../types";
import { Icon } from "../primitives/Icon";
import { RuntimeIdentity } from "../runtime/RuntimeIdentity";
import type { ComposerCopy } from "./Composer";
import { AnchoredPopover } from "../primitives/AnchoredPopover";
import { MenuPicker } from "./MenuPicker";
import "./environment-strip.css";

type Props = { copy: ComposerCopy; place: Place } & (
  | {
      variant: "new";
      disabled?: boolean;
      /** Chooses the project; without it the conversation runs in the place it names. */
      project?: ReactNode;
      /** The execution environment chosen for the session that is about to start. */
      runtime: RuntimeKind;
      onRuntimeChange: (runtime: RuntimeKind) => void;
    }
  | {
      variant: "thread";
      /** The session's fixed runtime: chosen at creation, never switched mid-session. */
      runtime: SessionRuntimeView;
    }
);

/**
 * The tray above the composer's card: the project the conversation belongs to, the checkout it runs in
 * and the app that runs it. A new conversation chooses them here; a thread shows what it was given,
 * because its environment is fixed at creation (ADR-0005). One without a project has no checkout to tell.
 */
export function EnvironmentStrip(props: Props) {
  const { copy, place } = props;
  return (
    <div className="composer-env" role="group" aria-label={copy.environment}>
      {props.variant === "thread" ? <ThreadLocation {...props} /> : <>
        {props.project || <span className="env-project" title={place.path}>
          <Icon name={place.loose ? "discussion" : "project"} size={14} />
          <span className="env-project-name">{place.name}</span>
        </span>}
        {!place.loose && <MenuPicker
          ariaLabel={copy.executionTarget}
          value={props.runtime}
          placeholder={copy.localRuntime}
          placement="below-start"
          disabled={props.disabled}
          options={[
            { value: "local", label: copy.localRuntime, description: copy.localRuntimeDescription, icon: "local" },
            { value: "worktree", label: copy.newWorktree, description: copy.newWorktreeDescription, icon: "worktree" },
          ]}
          onChange={(next) => props.onRuntimeChange(next as RuntimeKind)}
        />}
      </>}
    </div>
  );
}

function ThreadLocation({ copy, place, runtime }: Extract<Props, { variant: "thread" }>) {
  const [open, setOpen] = useState(false);
  const control = useContext(HarnessContext);
  return <span className="popover-anchor thread-location">
    <button className="location-trigger" type="button" aria-label={`${copy.threadLocation}: ${place.name}`} title={place.path}
      aria-haspopup="dialog" aria-expanded={open} onClick={() => setOpen(!open)}>
      <span className="env-project">
        <Icon name={place.loose ? "discussion" : "project"} size={14} />
        <span className="env-project-name">{place.name}</span>
      </span>
      {(!place.loose || runtime.kind !== "local") && <span className="env-runtime" title={copy.runtimeFixed}>
        <RuntimeIdentity runtime={runtime} localLabel={copy.localRuntime} worktreeLabel={copy.worktreeRuntime} unknownLabel={copy.runtimeUnknown} compact />
      </span>}
      <Icon name="collapse" size={12} />
    </button>
    <AnchoredPopover open={open} onClose={() => setOpen(false)} placement="above-start" label={copy.threadLocation} className="location-detail">
      <strong>{copy.threadLocation}</strong>
      <code dir="ltr">{place.path}</code>
      {runtime.kind !== "unknown" && runtime.path !== place.path && <code dir="ltr">{runtime.path}</code>}
      <span>{copy.runtimeFixed}</span>
      {control && <span><Icon name="lock" size={12} /> <bdi>{harnessName(control.id, control.registry)}</bdi> · {copy.harnessPinned}</span>}
    </AnchoredPopover>
  </span>;
}
