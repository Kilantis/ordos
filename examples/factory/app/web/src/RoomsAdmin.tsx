import { FormEvent, useCallback, useEffect, useState } from "react";
import { api, Equipment, EQUIPMENT, errorText, Notify, Room } from "./api";
import { capitalize } from "./format";
import { Field } from "./Field";

type Draft = { id?: number; name: string; floor: string; capacity: string; equipment: Equipment[]; closed: boolean };
const blank: Draft = { name: "", floor: "0", capacity: "4", equipment: [], closed: false };

// RoomsAdmin lets facilities create, edit, close and reopen rooms.
export function RoomsAdmin({ notify }: { notify: Notify }) {
  const [rooms, setRooms] = useState<Room[]>();
  const [draft, setDraft] = useState<Draft | null>(null);
  const [error, setError] = useState("");

  const load = useCallback(() => { api.rooms().then(setRooms, (e) => setError(errorText(e))); }, []);
  useEffect(load, [load]);

  const save = async (room: Draft, message: (r: Room) => string) => {
    setError("");
    try {
      const saved = await api.saveRoom({ ...room, floor: Number(room.floor), capacity: Number(room.capacity) });
      setDraft(null);
      notify(message(saved));
      load();
    } catch (e) {
      setError(errorText(e));
    }
  };
  const toDraft = (r: Room): Draft => ({ ...r, floor: String(r.floor), capacity: String(r.capacity) });
  const toggle = (r: Room) =>
    save({ ...toDraft(r), closed: !r.closed }, (s) => `${s.name} is ${s.closed ? "closed" : "open again"}.`);

  return (
    <section>
      <div className="toolbar">
        <h1>Manage rooms</h1>
        <button className="primary" onClick={() => { setError(""); setDraft({ ...blank }); }}>Add room</button>
      </div>
      {error && <p className="error" role="alert">{error}</p>}
      {draft && <RoomForm draft={draft} onChange={setDraft} onCancel={() => setDraft(null)}
        onSave={() => save(draft, (s) => `${s.name} is saved.`)} />}
      {rooms && (
        <table className="list">
          <thead><tr><th>Name</th><th>Floor</th><th>Capacity</th><th>Equipment</th><th>Status</th><th /></tr></thead>
          <tbody>
            {rooms.map((r) => (
              <tr key={r.id}>
                <td>{r.name}</td>
                <td>{r.floor}</td>
                <td>{r.capacity}</td>
                <td>{r.equipment.map((e) => <span key={e} className="chip">{e}</span>)}</td>
                <td><span className={`status ${r.closed ? "cancelled" : "confirmed"}`}>{r.closed ? "Closed" : "Open"}</span></td>
                <td className="actions">
                  <button onClick={() => { setError(""); setDraft(toDraft(r)); }}>Edit</button>
                  <button onClick={() => toggle(r)}>{r.closed ? "Reopen" : "Close"}</button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
}

type FormProps = { draft: Draft; onChange: (d: Draft) => void; onCancel: () => void; onSave: () => void };

function RoomForm({ draft, onChange, onCancel, onSave }: FormProps) {
  const set = (k: "name" | "floor" | "capacity") => (e: { target: { value: string } }) => onChange({ ...draft, [k]: e.target.value });
  const toggle = (e: Equipment) => onChange({
    ...draft, equipment: draft.equipment.includes(e) ? draft.equipment.filter((x) => x !== e) : [...draft.equipment, e],
  });
  const submit = (e: FormEvent) => { e.preventDefault(); onSave(); };
  return (
    <form className="card panel" aria-label="Room" onSubmit={submit}>
      <h2>{draft.id ? `Edit ${draft.name}` : "New room"}</h2>
      <div className="grid">
        <Field label="Name" wide><input value={draft.name} onChange={set("name")} maxLength={60} /></Field>
        <Field label="Floor"><input type="number" min={0} value={draft.floor} onChange={set("floor")} /></Field>
        <Field label="Capacity"><input type="number" min={1} value={draft.capacity} onChange={set("capacity")} /></Field>
      </div>
      <fieldset>
        <legend>Equipment</legend>
        {EQUIPMENT.map((e) => (
          <label key={e} className="check">
            <input type="checkbox" checked={draft.equipment.includes(e)} onChange={() => toggle(e)} /> {capitalize(e)}
          </label>
        ))}
      </fieldset>
      <div className="buttons">
        <button type="button" onClick={onCancel}>Discard</button>
        <button className="primary">Save room</button>
      </div>
    </form>
  );
}
