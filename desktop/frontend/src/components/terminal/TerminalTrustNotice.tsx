import { useEffect, useRef, useState } from "react";
import { presentError } from "../../lib/error-presentation";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { Button } from "../primitives/Button";
import { EmptyState } from "../primitives/EmptyState";
import { Icon } from "../primitives/Icon";
import type { TerminalTrust } from "./types";

/** Core refused a terminal because the project is not trusted (hostapi CodeWorkspaceUntrusted). */
export const refusedAsUntrusted = (error: string) => error.includes("WORKSPACE_UNTRUSTED");

type Props = {
  trust: TerminalTrust;
  /** The project is trusted now: the refused terminal goes on. `here`: the person asked for it in this
   *  notice, so the terminal may take the keyboard. */
  onTrusted: (here: boolean) => void;
  labels: AppCopy;
};

/** In place of a terminal an untrusted project may not run: why, and the trust itself. Trust given
 *  elsewhere (Settings, another tab) resumes the terminal too. */
export function TerminalTrustNotice({ trust, onTrusted, labels }: Props) {
  const [failure, setFailure] = useState("");
  const { trusted, trusting } = trust;
  // The answer to the click and the new `trusted` arrive in either order; one trust resumes once.
  const resumed = useRef(false);
  const asked = useRef(false);
  const resume = () => {
    if (resumed.current) return;
    resumed.current = true;
    onTrusted(asked.current);
  };
  const latest = useRef(resume);
  latest.current = resume;
  const before = useRef(trusted);
  useEffect(() => {
    if (trusted && !before.current) latest.current();
    before.current = trusted;
  }, [trusted]);

  const request = async () => {
    setFailure("");
    resumed.current = false;
    asked.current = true;
    const reason = await trust.onTrust();
    if (!reason) return latest.current();
    asked.current = false;
    setFailure(reason);
  };
  return (
    <div className="terminal-trust">
      <EmptyState
        compact
        icon={<Icon name="permission" size={20} />}
        title={labels.terminalUntrusted}
        body={labels.terminalUntrustedBody}
        action={<>
          <Button size="sm" variant="primary" disabled={trusting} onClick={() => void request()}>
            {trusting ? labels.mcpTrusting : labels.mcpTrustWorkspace}
          </Button>
          {failure ? <p className="tp-pane-error" role="alert">{fill(labels.terminalTrustFailed, { reason: presentError(labels, failure) })}</p> : null}
        </>}
      />
    </div>
  );
}
