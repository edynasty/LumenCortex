import type { ReactNode } from "react";
import type { Place } from "../../lib/projects";
import type { RuntimeKind, SessionRuntimeView } from "../../types";
import { Icon } from "../primitives/Icon";
import { RuntimeIdentity } from "../runtime/RuntimeIdentity";
import type { ComposerCopy } from "./Composer";
import { HarnessPicker } from "./HarnessControls";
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
      {(props.variant === "new" && props.project) || (
        <span className="env-project" title={place.path}>
          <Icon name={place.loose ? "discussion" : "project"} size={14} />
          <span className="env-project-name">{place.name}</span>
        </span>
      )}
      {place.loose && (props.variant === "new" || props.runtime.kind === "local") ? null : props.variant === "thread" ? (
        <span className="env-runtime" title={copy.runtimeFixed}>
          <RuntimeIdentity
            runtime={props.runtime}
            localLabel={copy.localRuntime}
            worktreeLabel={copy.worktreeRuntime}
            unknownLabel={copy.runtimeUnknown}
            compact
          />
        </span>
      ) : (
        <MenuPicker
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
        />
      )}
      <HarnessPicker copy={copy} disabled={props.variant === "new" && Boolean(props.disabled)} />
    </div>
  );
}
