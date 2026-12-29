import type { Run, RunStatus } from "./types";

export const STEPS = ["Get latest code", "Verify the issue", "Fix the code", "Run checks", "Open pull request", "You merge"];

const STATUS_LABEL: Record<RunStatus, string> = {
  queued: "Waiting in the queue",
  running: "Agent working",
  stuck: "Agent needs more detail",
  fixed: "Changes not sent to GitHub",
  review: "Ready for you to merge",
  merged: "Fixed and merged",
  stopped: "Stopped",
  failed: "Run failed",
  discarded: "Changes discarded",
};

export function statusLabel(run: Run) {
  if (run.stopping) return "Stopping";
  if (run.status === "queued" && run.position) return `Waiting, number ${run.position} in the queue`;
  return STATUS_LABEL[run.status];
}

export const isActive = (run: Run) => run.status === "queued" || run.status === "running";
/** A person has to do something before this can go on. */
export const needsYou = (run: Run) => ["review", "fixed", "stuck", "failed"].includes(run.status);
