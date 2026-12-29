import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { SegmentedControl } from "../primitives/SegmentedControl";
import { DraftBar } from "../settings/DraftBar";
import { ExpandList, ExpandRow, useFolded } from "../settings/ExpandRow";
import { SettingSection, SettingSwitch } from "../settings/SettingRow";
import type { SkillLabels } from "./extensions-types";
import { SkillBadges, SkillConflict } from "./SkillFacts";
import { SkillDialogs, SkillEditor } from "./SkillEditor";
import { skillBlocked, skillKey, useSkillsController } from "./useSkillsController";

type Props = {
  workspace: string;
  /** The open workspace's trust, from the app's one trust source (ConfigState.trusted). */
  trusted: boolean;
  labels: SkillLabels;
  onError: (message: string) => void;
};

/**
 * Skills pane: the discovered skills of a scope with their source and conflicts, or the effective set a
 * run receives; each row switches its skill and opens to its text. Core discovers the roots and
 * determines precedence; Desktop only presents what it reports (ADR-0015).
 */
export function SkillsPanel({ workspace, trusted, labels, onError }: Props) {
  const controller = useSkillsController({ workspace, trusted, onError });
  const { skills, view, selectedKey, selected, creating, blocked, form, dirty, pending, loading, busy, editable } = controller;
  const isNew = creating && !selected;
  const [folded, setFolded] = useFolded({ count: skills.length, held: dirty, asking: pending !== null });
  const hint = view === "global" ? labels.globalHint : view === "project" ? labels.projectHint : labels.effectiveHint;
  const invalid = isNew && !form.id.trim() ? labels.idRequired : !form.content.trim() ? labels.contentRequired : undefined;

  const editor = (
    <SkillEditor
      labels={labels}
      selected={isNew ? null : selected}
      blocked={blocked}
      trusted={trusted}
      form={form}
      loading={loading}
      busy={busy}
      editable={editable}
      onForm={controller.setForm}
      onCopy={() => controller.setCopyOpen(true)}
      bar={
        <DraftBar
          labels={labels.draftBar}
          dirty={dirty}
          saving={busy}
          invalid={invalid}
          effect={labels.effect}
          onSave={controller.save}
          onDiscard={controller.discard}
          pending={pending}
        />
      }
    />
  );

  return (
    <>
      <div className="pane-toolbar">
        <SegmentedControl
          ariaLabel={labels.title}
          value={view}
          onChange={controller.setView}
          options={[
            { value: "global", label: labels.globalScope, title: labels.globalScope },
            { value: "project", label: labels.projectScope, title: labels.projectScope },
            { value: "effective", label: labels.effectiveScope, title: labels.effectiveScope },
          ]}
        />
        <span className="pane-hint">{hint}</span>
      </div>

      {isNew && <SettingSection title={labels.add}><div className="extensions-new">{editor}</div></SettingSection>}

      <SettingSection
        title={labels.title}
        count={skills.length}
        actions={view !== "effective" && !isNew && (
          <Button size="sm" variant="ghost" icon={<Icon name="plus" size={13} />} onClick={controller.beginNew}>{labels.add}</Button>
        )}
        note={<span className="skill-summary">{controller.reachable} {labels.reachable} · {labels.catalogHint}</span>}
      >
        {controller.listed && skills.length === 0 ? <p className="setting-empty">{labels.empty}</p> : (
          <ExpandList label={labels.title}>
            {skills.map((skill) => {
              const key = skillKey(skill);
              const off = skillBlocked(skill);
              const current = !creating && key === selectedKey;
              const open = current && !folded;
              return (
                <ExpandRow
                  key={key}
                  open={open}
                  current={open}
                  dimmed={off}
                  unsaved={current && dirty ? labels.draftBar.draftUnsaved : undefined}
                  onToggle={() => {
                    setFolded(open);
                    if (!open) controller.select(key);
                  }}
                  tile={<Icon name="skill" size={15} />}
                  title={skill.name || skill.id}
                  badges={<SkillBadges skill={skill} labels={labels} showScope={view === "effective"} trusted={trusted} />}
                  meta={skill.description}
                  detail={<SkillConflict skill={skill} labels={labels} />}
                  actions={
                    <>
                      {open && editable && (
                        <IconButton size="sm" className="is-danger" icon={<Icon name="delete" size={14} />} label={labels.delete} disabled={busy} onClick={() => controller.setDeleteOpen(true)} />
                      )}
                      {!off && (
                        <SettingSwitch
                          checked={skill.enabled}
                          label={skill.name || skill.id}
                          title={skill.enabled ? labels.enabled : labels.disabled}
                          disabled={busy}
                          onChange={() => void controller.toggleEnabled(skill)}
                        />
                      )}
                    </>
                  }
                >
                  {editor}
                </ExpandRow>
              );
            })}
          </ExpandList>
        )}
      </SettingSection>

      <SkillDialogs
        labels={labels}
        busy={busy}
        copyOpen={controller.copyOpen}
        deleteOpen={controller.deleteOpen}
        onCopyOpen={controller.setCopyOpen}
        onDeleteOpen={controller.setDeleteOpen}
        onSaveAsCopy={() => void controller.saveAsCopy()}
        onDelete={() => void controller.remove()}
      />
    </>
  );
}
