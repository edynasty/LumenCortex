import { useRef, useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import type { BaselineAcceptance, Candidate, DeliveryCandidate, DispatchLimitsV2, PinnedCheck } from "../../lib/muse-types";
import { Button } from "../primitives/Button";
import { Facts, Field } from "./controls";
import { museCopy as t } from "./copy";
import { d, deliveryState } from "./delivery-copy";

const tools = [
  "list_dir",
  "read_file",
  "search_text",
  "find_files",
  "write_file",
  "replace_in_file",
  "edit_lines",
  "run_pinned_checks",
  "report_contract_drift",
];
const digest = "sha256:[0-9a-f]{64}";
export const oid = "[0-9a-f]{40}([0-9a-f]{24})?";
export const text = (f: FormData, k: string) => String(f.get(k) ?? "").trim();
export const lines = (f: FormData, k: string) =>
  text(f, k)
    .split(/\r?\n/)
    .map((v) => v.trim())
    .filter(Boolean);
export const fieldValue = (v?: string[]) => v?.join("\n");
export function Amount({
  name,
  title,
  value,
  min = 0,
  max = Number.MAX_SAFE_INTEGER,
}: {
  name: string;
  title: string;
  value: number;
  min?: number;
  max?: number;
}) {
  return (
    <Field title={title}>
      <input type="number" name={name} required min={min} max={max} defaultValue={value} />
    </Field>
  );
}
function parts(line: string, size: number) {
  const fields = line.split("|").map((v) => v.trim());
  if (fields.length !== size || fields.some((v) => !v)) throw Error(d.invalid);
  return fields;
}
export function readCandidate(f: FormData, keys: number[]): DeliveryCandidate {
  const guardChecks: PinnedCheck[] = [],
    acceptanceChecks: PinnedCheck[] = [];
  const allowedChecks = keys.map((k) => {
    const readOnlyDeps = lines(f, `deps${k}`).map((line) => {
      const [mount, artifactDigest, toolchainDigest] = parts(line, 3);
      return { mount, artifactDigest, toolchainDigest };
    });
    const check = {
      id: text(f, `id${k}`),
      specDigest: text(f, `digest${k}`),
      approvalEpoch: Number(f.get("epoch")),
      readOnlyDeps,
    };
    if (f.has(`guard${k}`)) guardChecks.push(check);
    if (f.has(`accept${k}`)) acceptanceChecks.push(check);
    return check;
  });
  if (!guardChecks.length || new Set(allowedChecks.map((p) => p.id)).size !== keys.length) throw Error(d.guards);
  return {
    mode: "checks",
    baseOid: text(f, "base"),
    targetBranch: text(f, "branch"),
    guardChecks,
    acceptanceChecks,
    allowedChecks,
    allowPrePassingAcceptance: f.has("preGreen"),
    readDeps: lines(f, "readDeps"),
    tools: tools.filter((tool) => f.has(tool)),
    protectedPaths: lines(f, "protected"),
    allowProtectedEditPaths: lines(f, "exception"),
    ignoredDecisions: [true, false].flatMap((include) =>
      lines(f, include ? "include" : "exclude").map((path) => ({ path, include }))
    ),
    pinnedContracts: lines(f, "pins").map((line) => {
      const [path, blobOid] = parts(line, 2);
      return { path, blobOid };
    }),
  };
}

export function CandidateInputs({ seed, keys, change }: { seed?: Candidate; keys: number[]; change: (v: number[]) => void }) {
  const initial = seed?.allowedChecks ?? [];
  const next = useRef(keys.length);
  const [accepted, setAccepted] = useState(() =>
    keys.filter((i) => seed?.acceptanceChecks?.some((c) => c.id === initial[i]?.id))
  );
  return (
    <>
      <div className="muse-grid">
        <Field title={d.expectedBranch}>
          <input
            name="branch"
            placeholder="refs/heads/main"
            required
            pattern="refs/heads/.+"
            defaultValue={seed?.targetBranch}
          />
        </Field>
        <Field title={d.base}>
          <input name="base" required pattern={oid} defaultValue={seed?.baseOid} />
        </Field>
      </div>
      <h2>{d.checks}</h2>
      <p>{d.pinRule}</p>
      <Amount title={d.epoch} min={1} name="epoch" value={initial[0]?.approvalEpoch ?? 1} />
      {keys.map((k) => {
        const check = initial[k];
        return (
          <div key={k} className="muse-stack delivery-group">
            <div className="muse-grid">
              <Field title={d.checkId}>
                <input name={`id${k}`} required defaultValue={check?.id} />
              </Field>
              <Field title={d.checkDigest}>
                <input name={`digest${k}`} required pattern={digest} defaultValue={check?.specDigest} />
              </Field>
            </div>
            <div className="muse-actions">
              <label>
                <input
                  type="checkbox"
                  name={`guard${k}`}
                  defaultChecked={check ? seed?.guardChecks?.some((c) => c.id === check.id) : k === 0}
                />{" "}
                {d.guard}
              </label>
              <label>
                <input
                  type="checkbox"
                  name={`accept${k}`}
                  checked={accepted.includes(k)}
                  onChange={(e) => setAccepted(e.target.checked ? [...accepted, k] : accepted.filter((i) => i !== k))}
                />{" "}
                {d.acceptance}
              </label>
              {keys.length > 1 && (
                <Button
                  size="sm"
                  variant="ghost"
                  icon={<Trash2 size={14} />}
                  onClick={() => change(keys.filter((i) => i !== k))}
                >
                  {d.remove}
                </Button>
              )}
            </div>
            <details open={!!check?.readOnlyDeps?.length}>
              <summary>{d.deps}</summary>
              <textarea
                aria-label={d.deps}
                name={`deps${k}`}
                defaultValue={check?.readOnlyDeps
                  ?.map((p) => [p.mount, p.artifactDigest, p.toolchainDigest].join(" | "))
                  .join("\n")}
              />
            </details>
          </div>
        );
      })}
      <Button
        size="sm"
        disabled={keys.length >= 32}
        icon={<Plus size={14} />}
        onClick={() => change([...keys, next.current++])}
      >
        {d.add}
      </Button>
      {keys.some((k) => accepted.includes(k)) ? (
        <label>
          <input type="checkbox" name="preGreen" defaultChecked={seed?.allowPrePassingAcceptance} /> {d.preGreen}
        </label>
      ) : (
        <p className="muse-live" role="status">
          {d.noBusiness}
        </p>
      )}
      <details>
        <summary>{d.controls}</summary>
        <div className="muse-stack">
          <div className="muse-actions">
            {tools.map((name) => (
              <label key={name}>
                <input
                  type="checkbox"
                  name={name}
                  defaultChecked={
                    seed ? seed.tools?.includes(name) : ["read_file", "write_file", "run_pinned_checks"].includes(name)
                  }
                />{" "}
                {name}
              </label>
            ))}
          </div>
          <div className="muse-grid">
            {(
              [
                [d.readDeps, "readDeps", seed?.readDeps],
                [d.protected, "protected", seed?.protectedPaths],
                [d.exception, "exception", seed?.allowProtectedEditPaths],
                [d.included, "include", seed?.ignoredDecisions?.filter((v) => v.include).map((v) => v.path)],
                [d.excluded, "exclude", seed?.ignoredDecisions?.filter((v) => !v.include).map((v) => v.path)],
                [d.pins, "pins", seed?.pinnedContracts?.map((v) => `${v.path} | ${v.blobOid}`)],
              ] as const
            ).map(([title, name, values]) => (
              <Field key={name} title={title}>
                <textarea name={name} placeholder={d.lines} defaultValue={fieldValue(values)} />
              </Field>
            ))}
          </div>
        </div>
      </details>
    </>
  );
}

export function ApprovalMaterial({
  candidate: c,
  baseline,
  noCriterion,
  limits: l,
}: {
  candidate: Candidate;
  baseline?: BaselineAcceptance;
  noCriterion?: boolean;
  limits: DispatchLimitsV2;
}) {
  return (
    <>
      {(noCriterion || (c.mode === "checks" && !c.acceptanceChecks?.length)) && <p className="muse-live">{d.noBusiness}</p>}
      <Facts
        rows={[
          [d.branch, c.targetBranch],
          [d.base, c.baseOid],
          [t.mode, c.mode],
          [t.required, c.requiredKeys?.join(", ")],
          [d.guard, c.guardChecks?.map((x) => x.id).join(", ")],
          [d.acceptance, c.acceptanceChecks?.map((x) => x.id).join(", ")],
          [d.preGreen, !!c.allowPrePassingAcceptance],
          [d.baseline, baseline && deliveryState(baseline.status)],
          [d.checkDigest, baseline?.checkSetDigest],
          [d.epoch, baseline?.approvalEpoch],
          [d.execution, c.tools?.join(", ") || t.readOnly],
          [d.readDeps, fieldValue(c.readDeps)],
          [d.protected, fieldValue(c.protectedPaths)],
          [d.exception, fieldValue(c.allowProtectedEditPaths)],
          [d.ignored, c.ignoredDecisions?.map((v) => `${v.include ? d.included : d.excluded} · ${v.path}`).join("\n")],
          [d.pins, c.pinnedContracts?.map((v) => `${v.path} · ${v.blobOid}`).join("\n")],
          [t.requests, l.maxRequests],
          [t.tools, l.maxTools],
          [t.wall, l.maxWallMs],
          [d.verifyMs, l.verifyMs],
          [t.files, l.maxChangedFiles],
          [t.bytes, l.maxChangeBytes],
          [t.patch, l.maxPatchBytes],
          [t.deadline, new Date(l.deadlineMs).toLocaleString()],
        ]}
      />
      {c.allowedChecks?.map((p) => (
        <div key={p.id} className="delivery-group">
          <strong>
            {d.allowed} · {p.id}
          </strong>
          <code>
            {p.specDigest} · {d.epoch} {p.approvalEpoch}
          </code>
          {p.readOnlyDeps?.map((dep) => (
            <p key={dep.mount}>
              {dep.mount} · {dep.artifactDigest} · {dep.toolchainDigest}
            </p>
          ))}
        </div>
      ))}
    </>
  );
}
