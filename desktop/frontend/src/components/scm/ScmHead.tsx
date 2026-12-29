import type { ReactNode } from "react";
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";

/** A checkout's own line: which it is, one thing about it, and what can be looked at or done there. */
export function ScmHead({ icon, name, detail, children }: { icon: IconName; name: string; detail?: ReactNode; children: ReactNode }) {
  return (
    <header className="scm-head">
      <Icon name={icon} size={15} />
      <h2 className="mono" title={name}>{name}</h2>
      {detail && <span className="scm-head-detail">{detail}</span>}
      <span className="scm-head-end">{children}</span>
    </header>
  );
}
