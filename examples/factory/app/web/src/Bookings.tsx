import { useCallback, useEffect, useState } from "react";
import { api, Booking, errorText, Notify } from "./api";
import { shortDate } from "./format";

// BookingsView lists the signed-in person's bookings from today on, or
// everyone's (all, for facilities), and cancels them.
export function BookingsView({ all, notify }: { all: boolean; notify: Notify }) {
  const [bookings, setBookings] = useState<Booking[]>();
  const [error, setError] = useState("");

  const load = useCallback(() => {
    api.bookings(all).then(setBookings, (e) => setError(errorText(e)));
  }, [all]);
  useEffect(load, [load]);

  const cancel = async (b: Booking) => {
    setError("");
    try {
      await api.cancel(b.id);
      notify(`Booking cancelled: ${b.roomName}, ${shortDate(b.date)}, ${b.start}–${b.end}.`);
      load();
    } catch (e) {
      setError(errorText(e));
    }
  };

  return (
    <section>
      <div className="toolbar"><h1>{all ? "All bookings" : "My bookings"}</h1></div>
      {error && <p className="error" role="alert">{error}</p>}
      {bookings?.length === 0 && <p className="empty">No booking from today on.</p>}
      {bookings && bookings.length > 0 && (
        <table className="list">
          <thead>
            <tr><th>Date</th><th>Time</th><th>Room</th><th>Title</th>{all && <th>Booked by</th>}<th>Attendees</th><th>Status</th><th /></tr>
          </thead>
          <tbody>
            {bookings.map((b) => (
              <tr key={b.id} className={b.status}>
                <td>{shortDate(b.date)}</td>
                <td>{b.start}–{b.end}</td>
                <td>{b.roomName}</td>
                <td>{b.title}</td>
                {all && <td>{b.bookedBy}</td>}
                <td>{b.attendees}</td>
                <td><span className={`status ${b.status}`}>{b.status === "confirmed" ? "Confirmed" : "Cancelled"}</span></td>
                <td className="actions">{b.status === "confirmed" && <button onClick={() => cancel(b)}>Cancel</button>}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
}
