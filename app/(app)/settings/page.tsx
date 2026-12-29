"use client";
import { useEffect, useState } from "react";
import { MoneySelect, Switch } from "@/components/Parts";
import * as api from "@/lib/api";
import { useSession } from "@/lib/session-context";
import type { EmailChoices, Settings } from "@/lib/types";

export default function SettingsPage() {
  const { me, say, saveMe } = useSession();
  const [settings, setSettings] = useState<Settings | null>(null);
  const [email, setEmail] = useState(me.email);
  const [error, setError] = useState("");
  const admin = me.role === "admin";

  useEffect(() => {
    if (admin) api.fetchSettings().then(setSettings, (e) => setError(api.errorMessage(e)));
  }, [admin]);

  async function attempt(action: () => Promise<unknown>, message = "Saved") {
    setError("");
    try {
      await action();
      say(message);
      return true;
    } catch (e) {
      setError(api.errorMessage(e));
      return false;
    }
  }
  const save = (part: Partial<Settings>, message?: string) => void attempt(async () => setSettings(await api.saveSettings({ ...settings!, ...part })), message);
  const choose = (part: Partial<EmailChoices>) => attempt(() => saveMe({ email: me.email, emailReady: me.emailReady, emailStuck: me.emailStuck, emailLimit: me.emailLimit, ...part }));

  async function changePassword(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = event.currentTarget;
    const data = new FormData(form);
    if (await attempt(() => api.changePassword(String(data.get("old")), String(data.get("new"))), "Password changed. Your other devices are signed out")) form.reset();
  }
  const signOut = (everywhere: boolean) => void attempt(async () => { await api.logout(everywhere); location.replace("/login"); }, "Signed out");

  return (
    <div className="page">
      <h1>Settings</h1>
      {error && <p className="error" role="alert">{error}</p>}

      {settings && (
        <section className="block">
          <h2>For everyone</h2>
          <Switch on={settings.auto} onChange={(auto) => save({ auto }, auto ? "Automatic runs are allowed" : "Automatic runs are paused for everyone")}>Allow automatic runs</Switch>
          <p className="note">Turn this off to pause automatic runs in every repository at once. Runs that already started will finish.</p>
          <div className="opts">
            <label>Most that one run can spend<MoneySelect value={settings.runLimit} options={[0.5, 1, 2, 5, 10]} onChange={(e) => save({ runLimit: Number(e.target.value) })} /></label>
            <label>Most that everyone can spend in a month<MoneySelect value={settings.monthLimit} options={[0, 30, 60, 100, 200, 500]} onChange={(e) => save({ monthLimit: Number(e.target.value) })} /></label>
          </div>
          <p className="note">Each person also has their own monthly limit, on the People page.</p>
        </section>
      )}

      <section className="block">
        <h2>Email</h2>
        {!me.mailReady && <p className="note">This server cannot send email yet. Your choices are kept, and alerts still appear in IssuePilot.</p>}
        <form className="row end" onSubmit={(e) => { e.preventDefault(); void choose({ email: email.trim() }); }}>
          <label>Send my alerts to<input type="email" maxLength={200} autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} /></label>
          <button className="btn" disabled={email.trim() === me.email}>Save email</button>
        </form>
        <Switch on={me.emailReady} onChange={(emailReady) => void choose({ emailReady })}>A pull request is ready to merge</Switch>
        <Switch on={me.emailStuck} onChange={(emailStuck) => void choose({ emailStuck })}>The agent needs more detail, or a run failed</Switch>
        <Switch on={me.emailLimit} onChange={(emailLimit) => void choose({ emailLimit })}>A spending or daily limit is close or reached</Switch>
      </section>

      {!api.DEMO && (
        <section className="block">
          <h2>Account</h2>
          <form className="stack" onSubmit={(e) => void changePassword(e)}>
            <input type="hidden" name="username" autoComplete="username" value={me.username} readOnly />
            <label>Current password<input name="old" type="password" required maxLength={256} autoComplete="current-password" /></label>
            <label>New password, at least 12 characters<input name="new" type="password" required minLength={12} maxLength={256} autoComplete="new-password" /></label>
            <div className="row"><button className="btn">Change password</button></div>
          </form>
          <div className="row">
            <button className="btn" onClick={() => signOut(false)}>Sign out</button>
            <button className="btn" onClick={() => signOut(true)}>Sign out on every device</button>
          </div>
        </section>
      )}
    </div>
  );
}
