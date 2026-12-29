import type { RunStatus } from "./types";

export const STEPS = ["Get latest code", "Verify the issue", "Fix the code", "Run checks", "Open pull request", "You merge"];

export const STATUS_LABEL: Record<RunStatus, string> = {
  running: "Agent working",
  stuck: "Agent needs more detail",
  fixed: "Changes not sent to GitHub",
  review: "Ready for you to merge",
  merged: "Fixed and merged",
  stopped: "Stopped",
  failed: "Run failed",
  discarded: "Changes discarded",
};
