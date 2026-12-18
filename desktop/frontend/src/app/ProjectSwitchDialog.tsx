import { Button } from "../components/primitives/Button";
import { Dialog } from "../components/primitives/Dialog";
import type { AppCopy } from "../lib/i18n/app-copy";
import { fill } from "../lib/i18n/fill";
import type { ProjectSwitchConfirm } from "./hooks/useProjectSwitch";

/** Asks before a project switch stops the running threads of the current project. */
export function ProjectSwitchDialog({ confirm, labels }: { confirm: ProjectSwitchConfirm; labels: AppCopy }) {
  return (
    <Dialog
      open={confirm.open}
      title={fill(labels.projectSwitchTitle, { n: confirm.runs })}
      description={labels.projectSwitchBody}
      onOpenChange={(open) => {
        if (!open) confirm.cancel();
      }}
      footer={
        <>
          <Button onClick={confirm.cancel}>{labels.cancel}</Button>
          <Button variant="danger" onClick={confirm.proceed}>{labels.projectSwitchConfirm}</Button>
        </>
      }
    />
  );
}
