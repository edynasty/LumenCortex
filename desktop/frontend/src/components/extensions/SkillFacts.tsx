import type { Skill, SkillSource } from "../../types";
import { Icon } from "../primitives/Icon";
import type { SkillLabels } from "./extensions-types";

/** Root conventions, not copy: these are the directory names Core reports. */
const SOURCE_LABEL: Record<SkillSource, string> = {
  lumencortex: "LumenCortex",
  agents: ".agents",
  claude: ".claude",
  omp: ".omp",
};

/** Where a skill comes from and what holds for it, beside its name. The scope only where a list mixes them. */
export function SkillBadges({ skill, labels, showScope, trusted }: { skill: Skill; labels: SkillLabels; showScope: boolean; trusted: boolean }) {
  return (
    <span className="skill-badges">
      {showScope && <span className="badge">{skill.scope === "project" ? labels.projectScope : labels.globalScope}</span>}
      <span className="badge">{SOURCE_LABEL[skill.source]}</span>
      {skill.linked && <span className="badge"><Icon name="link" size={10} />{labels.linked}</span>}
      {skill.readOnly && <span className="badge">{labels.readOnly}</span>}
      {skill.overridden && <span className="badge">{labels.overridesGlobal}</span>}
      {skill.scope === "project" && !trusted && <span className="badge tone-warn">{labels.notLoaded}</span>}
    </span>
  );
}

/** The conflict Core reports: a duplicate another source shadows, or a source that cannot be read. */
export function SkillConflict({ skill, labels }: { skill: Skill; labels: SkillLabels }) {
  if (skill.error) return <span className="skill-conflict is-error">{skill.linked ? labels.linkError : labels.error}</span>;
  if (skill.shadowedBy) return <span className="skill-conflict">{labels.shadowedBy} <span className="mono">{skill.shadowedBy}</span></span>;
  return null;
}
