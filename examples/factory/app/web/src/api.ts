// Calls to the Rooms API. The signed-in person travels in a session cookie.

export type Role = "employee" | "facilities";
export type User = { login: string; name: string; role: Role };
export type Equipment = "screen" | "whiteboard" | "video";
export const EQUIPMENT: Equipment[] = ["screen", "whiteboard", "video"];
export type Room = { id: number; name: string; floor: number; capacity: number; equipment: Equipment[]; closed: boolean };
export type Booking = {
  id: number; roomId: number; roomName: string; login: string; bookedBy: string;
  date: string; start: string; end: string; title: string; attendees: number;
  status: "confirmed" | "cancelled";
};
export type Schedule = { date: string; opensAt: string; closesAt: string; step: number; rooms: (Room & { bookings: Booking[] })[] };
export type BookingRequest = { roomId: number; date: string; start: string; end: string; title: string; attendees: number };

// Notify shows a short confirmation to the person.
export type Notify = (message: string) => void;

// errorText is the message to show for a failed call.
export const errorText = (err: unknown) => (err instanceof Error ? err.message : String(err));

export class ApiError extends Error {
  constructor(public status: number, public body: { error?: string; field?: string; message?: string }) {
    super(body.message ?? `HTTP ${status}`);
  }
}

// onSignedOut is called when a call finds the session gone.
let onSignedOut = () => {};
export function whenSignedOut(f: () => void) { onSignedOut = f; }

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  const response = await fetch(path, {
    method,
    headers: { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await response.text();
  const data = text ? JSON.parse(text) : undefined;
  if (response.status === 401 && data?.error === "unauthenticated") onSignedOut();
  if (!response.ok) throw new ApiError(response.status, data ?? {});
  return data as T;
}

export const api = {
  login: (login: string, password: string) => call<User>("POST", "/api/login", { login, password }),
  demoAccounts: () => call<{ accounts: User[]; password: string }>("GET", "/api/demo/accounts"),
  logout: () => call<void>("POST", "/api/logout"),
  me: () => call<User>("GET", "/api/me"),
  rooms: () => call<Room[]>("GET", "/api/rooms"),
  saveRoom: (room: Omit<Room, "id"> & { id?: number }) =>
    room.id ? call<Room>("PUT", `/api/rooms/${room.id}`, room) : call<Room>("POST", "/api/rooms", room),
  schedule: (date: string) => call<Schedule>("GET", `/api/schedule?date=${date}`),
  bookings: (all = false) => call<Booking[]>("GET", `/api/bookings${all ? "?all=true" : ""}`),
  book: (body: BookingRequest) => call<Booking>("POST", "/api/bookings", body),
  cancel: (id: number) => call<Booking>("POST", `/api/bookings/${id}/cancel`),
};
