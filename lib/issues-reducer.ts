import type { Issue, Repo } from "./types";

export type State = {
  repos: Repo[];
  issues: Issue[] | null; // null until the first answer from GitHub
  selectedId: string | null;
  loading: boolean;
  error: string;
  updatedAt: number | null;
};

export const initialState: State = { repos: [], issues: null, selectedId: null, loading: true, error: "", updatedAt: null };

/** Everything that can happen to the shared data. */
export type Action =
  | { type: "select"; id: string | null }
  | { type: "loading" }
  | { type: "loaded"; repos: Repo[]; issues: Issue[]; at: number }
  | { type: "failed"; error: string }
  | { type: "saved"; issue: Issue }; // GitHub confirmed a new or changed issue

const newestFirst = (issues: Issue[]) => [...issues].sort((a, b) => b.createdAt.localeCompare(a.createdAt));

/** Takes the current state and an action, and returns the new state. It never edits the old one. */
export function issuesReducer(state: State, action: Action): State {
  switch (action.type) {
    case "select":
      return { ...state, selectedId: action.id };
    case "loading":
      return { ...state, loading: true };
    case "loaded":
      return { ...state, repos: action.repos, issues: newestFirst(action.issues), updatedAt: action.at, loading: false, error: "" };
    case "failed": // keep the issues we already have on screen
      return { ...state, loading: false, error: action.error };
    case "saved": {
      const others = (state.issues ?? []).filter((i) => i.id !== action.issue.id);
      return { ...state, issues: newestFirst([action.issue, ...others]), selectedId: action.issue.id, loading: false, error: "" };
    }
  }
}
