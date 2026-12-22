import { PHASE_GLYPH, type SessionPhase } from "../../lib/session-phase";
import { Icon } from "../primitives/Icon";
import { LumenIndicator } from "../primitives/LumenIndicator";

/**
 * A phase's mark (module-2-agents DESIGN §2): the activity ring for this process's live run, the phase's
 * glyph in its tone otherwise. Every surface that draws a session's status draws it through this, next
 * to the status word, which carries the meaning.
 */
export function PhaseMark({ phase, size = 14 }: { phase: SessionPhase; size?: number }) {
  if (phase === "running") return <LumenIndicator size={size} />;
  const glyph = PHASE_GLYPH[phase];
  return <Icon name={glyph.icon} size={size} className={`status-glyph ${glyph.tone}`} />;
}
