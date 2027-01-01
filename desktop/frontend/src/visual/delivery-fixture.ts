import type { AppAPI } from "../lib/bridge";
import type {
  DeliveryCandidate,
  DispatchLimitsV2,
  DispatchMergeView,
  EnvelopeView,
  GoalViewV2,
  SeatPage,
  WorkOrderV2,
} from "../lib/muse-types";
import type { DispatchHoldView } from "../types";
import { museFixture } from "./muse-fixture";

// Read-only fixture shared by the App browser harness and interaction tests.
export function deliveryFixture() {
  const { MuseCall } = museFixture();
  const botId = "muse",
    goalId = "release-check",
    bindingId = "backend",
    workspaceId = "api",
    dispatchId = "dispatch-review";
  const baseOid = "a".repeat(40),
    sourceCommit = "b".repeat(40),
    candidateOid = "c".repeat(40),
    treeOid = "d".repeat(40);
  const digest = "sha256:" + "3".repeat(64),
    deadlineMs = Date.now() + 3600000;
  const goal: GoalViewV2 = {
    botId,
    goalId,
    bindingId,
    state: "paused",
    reason: "waiting_publish",
    specDigest: digest,
    acceptanceVersion: 2,
    revision: 9,
    budget: {
      limits: { maxAttempts: 4, maxRequests: 20, maxTools: 12, maxActiveMs: 240000, deadlineMs },
      attempts: 1,
      requests: 2,
      tools: 3,
      activeMs: 24000,
      reservedRequests: 4,
      reservedTools: 2,
      reservedMs: 30000,
      unknownRequests: 1,
      unknownMs: 5000,
    },
  };
  const check = { id: "release-tests", specDigest: digest, approvalEpoch: 3 };
  const candidate: DeliveryCandidate = {
    mode: "checks",
    baseOid,
    targetBranch: "refs/heads/main",
    allowedChecks: [check],
    guardChecks: [check],
    tools: ["read_file", "write_file"],
  };
  const limits: DispatchLimitsV2 = {
    maxRequests: 4,
    maxTools: 3,
    maxWallMs: 30000,
    verifyMs: 120000,
    deadlineMs,
    maxChangedFiles: 8,
    maxChangeBytes: 180000,
    maxPatchBytes: 64000,
  };
  const order: WorkOrderV2 = {
    botId,
    orderId: "order-review",
    revision: 6,
    state: "consumed",
    workspaceId,
    incarnation: "target-1",
    digest,
    configDigest: digest,
    grantRevision: 2,
    spec: {
      specVersion: 2,
      bindingId,
      goalId,
      activation: "managed",
      harness: "lcx",
      objective: "复核接口兼容性",
      candidate,
      limits,
      paths: ["src/api"],
    },
  };
  const merge: DispatchMergeView = {
    botId,
    goalId,
    dispatchId,
    sourceCommit,
    expectedOldOid: baseOid,
    targetRef: `refs/lcx/delivery/${goalId}`,
    state: "pending",
    revision: goal.revision,
    fence: 0,
    expiryMs: 0,
    verifyMs: 0,
  };
  const published: DispatchMergeView = {
    ...merge,
    state: "applied",
    mergeId: "merge-1",
    candidateOid,
    candidateTree: treeOid,
    evidenceDigest: digest,
    verifyMs: 30000,
    expiryMs: deadlineMs,
    fence: 3,
  };
  const envelope: EnvelopeView = {
    noBusinessAcceptanceCriterion: true,
    workspaceId,
    incarnation: "target-1",
    scopeGeneration: 1,
    authorityRevision: 2,
    clientId: "desktop-owner",
    generation: "current",
    receipt: { botId, goalId, digest, envelopeId: "scope-api", state: "active", revision: 7, expiresMs: deadlineMs },
    spec: {
      bindingId,
      goalId,
      candidate,
      targetRef: merge.targetRef,
      maxPerOrderLimits: limits,
      externalFallback: false,
      allowedHarnesses: ["lcx"],
      allowedProfiles: ["default"],
      allowedPaths: ["src/api"],
      activation: "managed",
      allowAutoMerge: false,
      maxPublishVerifyMs: 60000,
      maxCognitionMode: "read_only",
      networkPolicy: "disabled",
      expiresMs: deadlineMs,
    },
  };
  const seats: SeatPage = {
    items: [
      {
        receipt: { seatId: "engineer", botId, revision: 7, state: "active" },
        spec: {
          bindingId,
          displayName: "接口维护",
          profileId: "default",
          paths: ["src/api"],
          maxRequests: 20,
          maxTools: 8,
          maxActiveMs: 300000,
          maxExtDispatches: 0,
          maxExtWallMs: 0,
        },
      },
    ],
  };
  const hold: DispatchHoldView = {
    home: "detached-home",
    dispatchId: "orphan",
    incarnation: "target-1",
    checkoutId: "isolated",
    harness: "lcx",
    state: "cancelled",
    fence: 9,
    untilMs: 0,
    digest,
    executorUnconfirmed: true,
    effectUnconfirmed: true,
  };
  return {
    GetMuseAccess: async () => ({ generation: "preview", namespace: "global", version: "1.25", missing: {} }),
    MuseCall: async (request) => {
      switch (request.operation) {
        case "GoalList":
          return { data: { goals: [goal] } };
        case "GoalGetV2":
          return { data: goal };
        case "DispatchGet":
          return {
            data: { goalId, bindingId, dispatchId, orderId: order.orderId, state: "succeeded", resultId: "result-a" },
          };
        case "DispatchWorkOrderV2":
          return {
            data: {
              ...order,
              orderId: request.body.orderId,
              state: request.body.orderId === order.orderId ? "consumed" : "authorized",
            },
          };
        case "DispatchMerges":
          return { data: request.body.cursor ? { items: [published] } : { items: [merge], nextCursor: "older" } };
        case "DispatchEvidenceV2":
          return {
            data: {
              dispatchId,
              state: "succeeded",
              orderDigest: digest,
              digest,
              verifyMsUsed: 3030,
              changes: {
                files: 3,
                bytes: 150,
                patchBytes: 220,
                complete: true,
                withinScope: true,
                withinLimits: true,
                digest,
              },
              certificate: {
                subjectOid: sourceCommit,
                baseOid,
                treeOid,
                checkSetDigest: digest,
                approvalEpoch: 3,
                passedBitmap: 1,
                verificationId: "check",
                evidenceDigest: digest,
              },
            },
          };
        case "DelegationList":
          return { data: { items: [envelope] } };
        case "RosterList":
          return { data: seats };
        default:
          return MuseCall(request);
      }
    },
    DeliveryAccess: async () => ({
      workspaceId,
      commandNamespace: "attached",
      version: "1.25",
      apply: true,
      pending: true,
      resolveApply: true,
      holds: true,
      resolveHold: true,
      hub: true,
      respawn: true,
      history: true,
    }),
    PendingWorktreeApply: async () => null,
    DispatchHolds: async () => ({ items: [hold] }),
    ListSessions: async () => ({
      sessions: [{ kind: "thread", id: "session-demo", goal: "", createdAt: "", updatedAt: "", status: "running" }],
    }),
    GetHubView: async (root) => ({
      root,
      generatedAt: "",
      agents: [],
      tasks: [
        { id: "api", taskId: "task", workerId: "child", goal: "内部任务", agent: "builder", state: "blocked_contract_drift" },
      ],
      eventCursor: { state: "live" },
    }),
    GetTaskState: async (sessionId) => ({
      sessionId,
      version: 5,
      pendingEdits: 0,
      state: {
        tasks: [
          { id: "task", sessionId: "child", agent: "builder", workUnitId: "api", objective: "内部任务", state: "started" },
        ],
      },
      obligations: null,
      readyForReview: false,
    }),
  } satisfies Partial<AppAPI>;
}
