/*
 * Settings over the welcome screen: the settings view in a sheet. Once a project is open the same view
 * is a tab in the main pane (WorkspaceLayers). The sheet stays mounted after its first open so unsaved
 * edits survive closing it.
 */
import { Modal } from "../primitives/Modal";
import { SettingsView, type SettingsPane, type SettingsViewProps } from "./SettingsView";

export type { SettingsPane } from "./SettingsView";

type Props = Omit<SettingsViewProps, "host" | "onClose"> & {
  open: boolean;
  onClose: () => void;
};

export function SettingsSheet({ open, onClose, ...props }: Props) {
  return (
    <Modal label={props.labels.settings} onClose={onClose} className="settings-sheet" hidden={!open}>
      <SettingsView {...props} host="sheet" onClose={onClose} />
    </Modal>
  );
}
