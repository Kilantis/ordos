import { FormEvent, useEffect, useState } from "react";
import { api, ApiError, User, whenSignedOut } from "./api";
import { ScheduleView } from "./Schedule";
import { BookingsView } from "./Bookings";
import { RoomsAdmin } from "./RoomsAdmin";
import { Field } from "./Field";

type Tab = "schedule" | "mine" | "all" | "rooms";

export function App() {
  const [user, setUser] = useState<User | null | undefined>(undefined);
  const [tab, setTab] = useState<Tab>("schedule");
  const [toast, setToast] = useState("");

  useEffect(() => {
    whenSignedOut(() => setUser(null));
    api.me().then(setUser, () => setUser(null));
  }, []);
  useEffect(() => {
    if (!toast) return;
    const t = setTimeout(() => setToast(""), 4000);
    return () => clearTimeout(t);
  }, [toast]);

  if (user === undefined) return null;
  if (user === null) return <SignIn onSignedIn={(u) => { setUser(u); setTab("schedule"); }} />;

  const tabs: [Tab, string][] = [["schedule", "Schedule"], ["mine", "My bookings"]];
  if (user.role === "facilities") tabs.push(["all", "All bookings"], ["rooms", "Manage rooms"]);
  const signOut = async () => { await api.logout(); setUser(null); };

  return (
    <div className="shell">
      <header className="topbar">
        <div className="brand"><span className="logo">R</span> Rooms</div>
        <nav aria-label="Main">
          {tabs.map(([id, label]) => (
            <button key={id} className={tab === id ? "tab active" : "tab"} aria-current={tab === id ? "page" : undefined}
              onClick={() => setTab(id)}>{label}</button>
          ))}
        </nav>
        <div className="who">
          <span data-testid="current-user">{user.name}</span>
          {user.role === "facilities" && <span className="badge">Facilities</span>}
          <button className="link" onClick={signOut}>Sign out</button>
        </div>
      </header>
      <main>
        {tab === "schedule" && <ScheduleView notify={setToast} />}
        {tab === "mine" && <BookingsView all={false} notify={setToast} />}
        {tab === "all" && <BookingsView all notify={setToast} />}
        {tab === "rooms" && <RoomsAdmin notify={setToast} />}
      </main>
      {toast && <div className="toast" role="status" data-testid="toast">{toast}</div>}
    </div>
  );
}

function SignIn({ onSignedIn }: { onSignedIn: (u: User) => void }) {
  const [login, setLogin] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [demo, setDemo] = useState<{ accounts: User[]; password: string } | null>(null);

  useEffect(() => {
    api.demoAccounts().then(setDemo, () => setDemo(null));
  }, []);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      onSignedIn(await api.login(login, password));
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "The server can't be reached.");
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="signin">
      <form className="card" onSubmit={submit}>
        <div className="brand big"><span className="logo">R</span> Rooms</div>
        <p className="muted">Book a meeting room in a few seconds.</p>
        <Field label="Login"><input value={login} onChange={(e) => setLogin(e.target.value)} autoComplete="username" required /></Field>
        <Field label="Password"><input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" required /></Field>
        {error && <p className="error" role="alert">{error}</p>}
        <button className="primary" disabled={busy}>Sign in</button>
        {demo && (
          <section className="demo-accounts" aria-label="Demonstration accounts">
            <p className="muted">Demonstration accounts, all with the password <code>{demo.password}</code>:</p>
            <ul>
              {demo.accounts.map((a) => (
                <li key={a.login}>
                  <button type="button" className="link" onClick={() => { setLogin(a.login); setPassword(demo.password); }}>{a.login}</button>
                  {" "}{a.name}, {a.role}
                </li>
              ))}
            </ul>
          </section>
        )}
      </form>
    </div>
  );
}
