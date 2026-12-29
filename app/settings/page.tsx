"use client";
import { useEffect, useState } from "react";
import { errorMessage, fetchSettings, saveCheckCommand } from "@/lib/api";
import { shortName } from "@/lib/format";
import { useIssues } from "@/lib/issues-context";
import { useRuns } from "@/lib/runs-context";

export default function SettingsPage() {
  const { repos } = useIssues();
  const { hasLogin } = useRuns();
  const [checks, setChecks] = useState<Record<string, string> | null>(null);
  const [repo, setRepo] = useState("");
  const [command, setCommand] = useState("");
  const [message, setMessage] = useState("");

  useEffect(() => {
    fetchSettings().then((s) => setChecks(s.checks), (e) => setMessage(errorMessage(e)));
  }, []);

  async function save(event: React.FormEvent) {
    event.preventDefault();
    try {
      setChecks((await saveCheckCommand(repo, command)).checks);
      setMessage(command.trim() ? "Check command saved." : "Check command removed.");
    } catch (e) {
      setMessage(errorMessage(e));
    }
  }

  return (
    <div className="page">
      <h1>Settings</h1>
      <h3>GitHub</h3>
      <p>IssuePilot uses the GitHub login on this PC. To change accounts, run <code>gh auth login</code> in a terminal.</p>

      <h3>Agent</h3>
      <p>{hasLogin ? "Claude is connected." : <>Add your Claude subscription token or API key to <code>.env.local</code>. The README shows how.</>} Each run stops at about $2 of estimated use. The issue and the code it reads are sent to Anthropic.</p>

      <h3>Check command</h3>
      <p>Runs in the agent&apos;s copy after each fix. If it fails, the agent gets up to 2 more tries, and no pull request is opened without you.</p>
      <p>It runs the project&apos;s code on this PC, including what the agent changed. Set it only for repositories you trust.</p>
      <form className="settings" onSubmit={(e) => void save(e)}>
        <label>Repository
          <select required disabled={!checks} value={repo} onChange={(e) => { setRepo(e.target.value); setCommand(checks?.[e.target.value] ?? ""); setMessage(""); }}>
            <option value="" disabled>Choose a repository</option>
            {repos.map((r) => <option key={r.name} value={r.name}>{shortName(r.name)}{checks?.[r.name] ? " (set)" : ""}</option>)}
          </select>
        </label>
        <label>Command
          <input value={command} maxLength={500} onChange={(e) => setCommand(e.target.value)} placeholder="For example: npm install && npm test" />
        </label>
        <p className="note">Leave the command empty to turn checks off.</p>
        <div className="row"><button className="btn go" disabled={!repo}>Save command</button><span role="status">{message}</span></div>
      </form>
    </div>
  );
}
