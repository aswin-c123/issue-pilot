"use client";
import Link from "next/link";
import { useEffect, useState } from "react";
import { Gate } from "@/components/Gate";
import { acceptInvite, checkInvite, errorMessage } from "@/lib/api";

/** Opened from an invite link or a password reset link: /join#TOKEN */
export default function JoinPage() {
  const [token, setToken] = useState("");
  const [invite, setInvite] = useState<{ name: string; reset: boolean } | null>(null);
  const [dead, setDead] = useState(""); // why this link cannot be used
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    const read = () => {
      const found = location.hash.slice(1);
      setToken(found);
      setInvite(null);
      setDead("");
      checkInvite(found).then(setInvite, (e) => setDead(errorMessage(e)));
    };
    read();
    addEventListener("hashchange", read);
    return () => removeEventListener("hashchange", read);
  }, []);

  async function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    if (form.get("password") !== form.get("again")) return setError("The two passwords are not the same.");
    setBusy(true);
    setError("");
    try {
      await acceptInvite(token, String(form.get("username")), String(form.get("password")));
      location.replace("/dashboard");
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <Gate>
      {invite ? (
        <form method="post" onSubmit={(e) => void submit(e)}>
          <h1>{invite.reset ? "Choose a new password" : "Create your account"}</h1>
          {!invite.reset && <p>You are invited to IssuePilot.</p>}
          <label>Username<input name="username" required maxLength={30} autoComplete="username" autoCapitalize="none" readOnly={invite.reset} defaultValue={invite.reset ? invite.name : ""} /></label>
          <label>Password<input name="password" type="password" required minLength={12} maxLength={256} autoComplete="new-password" /></label>
          <label>Password again<input name="again" type="password" required maxLength={256} autoComplete="new-password" /></label>
          <p className="note">Use at least 12 characters. This link works once.</p>
          {error && <p className="error" role="alert">{error}</p>}
          <button className="btn go" disabled={busy}>{busy ? "Saving" : invite.reset ? "Save password" : "Create account"}</button>
        </form>
      ) : (
        <div className="form">{dead ? <><h1>This link does not work</h1><p role="alert">{dead}</p><Link className="btn" href="/login">Go to sign in</Link></> : <p className="note">Checking your link</p>}</div>
      )}
    </Gate>
  );
}
