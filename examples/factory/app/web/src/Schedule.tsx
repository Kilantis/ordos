import { FormEvent, useCallback, useEffect, useRef, useState } from "react";
import { api, errorText, Notify, Room, Schedule } from "./api";
import { addDays, longDate, minutes, shortDate, times, today } from "./format";
import { Field } from "./Field";

// ScheduleView shows every room's bookings for a day and books a slot.
export function ScheduleView({ notify }: { notify: Notify }) {
  const [date, setDate] = useState(today());
  const [schedule, setSchedule] = useState<Schedule>();
  const [error, setError] = useState("");
  const [booking, setBooking] = useState<number | null>(null); // room id of the open form

  const load = useCallback(() => {
    api.schedule(date).then((s) => { setSchedule(s); setError(""); }, (e) => setError(errorText(e)));
  }, [date]);
  useEffect(load, [load]);

  const span = schedule ? minutes(schedule.closesAt) - minutes(schedule.opensAt) : 1;
  const left = (t: string) => `${((minutes(t) - minutes(schedule!.opensAt)) / span) * 100}%`;
  const width = (a: string, b: string) => `${((minutes(b) - minutes(a)) / span) * 100}%`;
  const hours = schedule ? times(schedule.opensAt, schedule.closesAt, 60).slice(0, -1) : [];

  return (
    <section>
      <div className="toolbar">
        <h1>{longDate(date)}</h1>
        <div className="daynav">
          <button onClick={() => setDate(addDays(date, -1))}>Previous day</button>
          <Field label="Day"><input type="date" value={date} onChange={(e) => e.target.value && setDate(e.target.value)} /></Field>
          <button onClick={() => setDate(addDays(date, 1))}>Next day</button>
        </div>
      </div>
      {error && <p className="error" role="alert">{error}</p>}
      {schedule && (
        <table className="schedule">
          <thead>
            <tr>
              <th className="room-col">Room</th>
              <th className="timeline-head">
                <div className="hours">{hours.map((h) => <span key={h} style={{ left: left(h) }}>{h}</span>)}</div>
              </th>
              <th className="action-col" />
            </tr>
          </thead>
          <tbody>
            {schedule.rooms.map((room) => (
              <tr key={room.id} className={room.closed ? "closed" : ""}>
                <th scope="row">
                  <div className="room-name">{room.name}</div>
                  <div className="muted small">Floor {room.floor} · {room.capacity} people</div>
                  <div className="equipment">{room.equipment.map((e) => <span key={e} className="chip">{e}</span>)}</div>
                </th>
                <td className="timeline">
                  {hours.map((h) => <span key={h} className="tick" style={{ left: left(h) }} />)}
                  {room.bookings.map((b) => (
                    <div key={b.id} className="slot" style={{ left: left(b.start), width: width(b.start, b.end) }}
                      title={`${b.start}–${b.end} ${b.title} (${b.bookedBy})`}>
                      <strong>{b.start}–{b.end}</strong> <span>{b.title}</span>
                    </div>
                  ))}
                  {room.closed && <div className="closed-label">Closed</div>}
                </td>
                <td className="actions">
                  {!room.closed && <button onClick={() => setBooking(room.id)}>Book</button>}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {schedule && booking !== null && (
        <BookingForm rooms={schedule.rooms} roomId={booking} date={date} step={schedule.step}
          opensAt={schedule.opensAt} closesAt={schedule.closesAt}
          onClose={() => setBooking(null)}
          onBooked={(message) => { setBooking(null); notify(message); load(); }} />
      )}
    </section>
  );
}

type FormProps = {
  rooms: Room[]; roomId: number; date: string; step: number; opensAt: string; closesAt: string;
  onClose: () => void; onBooked: (message: string) => void;
};

function BookingForm({ rooms, roomId, date, step, opensAt, closesAt, onClose, onBooked }: FormProps) {
  const [form, setForm] = useState({ roomId, date, start: "09:00", end: "10:00", title: "", attendees: "2" });
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const ref = useRef<HTMLFormElement>(null);
  useEffect(() => {
    setForm((f) => ({ ...f, roomId, date }));
    ref.current?.scrollIntoView({ block: "nearest" });
  }, [roomId, date]);
  const set = (k: keyof typeof form) => (e: { target: { value: string } }) => setForm({ ...form, [k]: e.target.value });

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const b = await api.book({ ...form, roomId: Number(form.roomId), attendees: Number(form.attendees) });
      onBooked(`Booking confirmed: ${b.roomName}, ${shortDate(b.date)}, ${b.start}–${b.end}.`);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  };

  const open = rooms.filter((r) => !r.closed);
  return (
    <form ref={ref} className="card panel" aria-label="New booking" onSubmit={submit}>
      <h2>New booking</h2>
      <div className="grid">
        <Field label="Room">
          <select value={form.roomId} onChange={set("roomId")}>
            {open.map((r) => <option key={r.id} value={r.id}>{r.name} ({r.capacity} people)</option>)}
          </select>
        </Field>
        <Field label="Date"><input type="date" value={form.date} onChange={set("date")} required /></Field>
        <Field label="Start">
          <select value={form.start} onChange={set("start")}>{times(opensAt, closesAt, step).slice(0, -1).map((t) => <option key={t}>{t}</option>)}</select>
        </Field>
        <Field label="End">
          <select value={form.end} onChange={set("end")}>{times(opensAt, closesAt, step).slice(1).map((t) => <option key={t}>{t}</option>)}</select>
        </Field>
        <Field label="Title" wide><input value={form.title} onChange={set("title")} maxLength={100} placeholder="What is the meeting about?" /></Field>
        <Field label="Attendees"><input type="number" min={1} value={form.attendees} onChange={set("attendees")} /></Field>
      </div>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="buttons">
        <button type="button" onClick={onClose}>Discard</button>
        <button className="primary" disabled={busy}>Book room</button>
      </div>
    </form>
  );
}
