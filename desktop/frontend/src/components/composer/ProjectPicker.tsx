import type { Locale } from "../../lib/i18n/app-copy";
import type { ListedProject, Place } from "../../lib/projects";
import { sidebarCopy } from "../sidebar/sidebar-copy";
import { MenuPicker } from "./MenuPicker";

type Props = {
  place: Place;
  /** The window's projects, in the sidebar's order. */
  projects: readonly ListedProject[];
  /** The folder of the conversations that belong to no project; "" until it is known. */
  loosePath: string;
  locale: Locale;
  disabled: boolean;
  onChoose: (path: string) => void;
  onOpenFolder: () => void;
};

/** Where a new conversation runs: a project of the window, no project, or a folder opened for it. */
export function ProjectPicker({ place, projects, loosePath, locale, disabled, onChoose, onOpenFolder }: Props) {
  const words = sidebarCopy[locale];
  return (
    <MenuPicker
      ariaLabel={words.pickProject}
      value={place.path}
      placeholder={place.name}
      placement="below-start"
      disabled={disabled}
      options={[
        ...projects.filter((project) => !project.missing).map(({ path, name, within }) => ({
          value: path, label: name, description: within, title: path, icon: "project" as const,
        })),
        ...(loosePath ? [{ value: loosePath, label: words.loose, description: words.looseHint, icon: "discussion" as const, apart: true }] : []),
      ]}
      footer={{ label: words.openFolder, icon: "addFolder", onSelect: onOpenFolder }}
      onChange={(path) => { if (path !== place.path) onChoose(path); }}
    />
  );
}
