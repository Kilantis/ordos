# Rooms

Rooms is the meeting-room booking app of a small fictitious company. People
sign in, see the rooms and their bookings for a day, book a free slot, and
cancel their own bookings. Facilities manage the rooms (create, edit, close,
reopen) and see everyone's bookings. Keep changes small and simple.

Everything is in English: the interface, the API messages, the proof scenario
titles, the code, the commits and the merge requests.

## Layout

| Path | Contents |
|---|---|
| `main.go` | Starts the server: `DATABASE_URL` (required), `ADDR` (`:8080`), `VERSION` (`dev`, returned by `/api/health`). Embeds `web/dist`. |
| `store/rules.go` | **Every business rule**, as pure functions: `CheckBooking`, `CheckCancel`, `CheckRoom`, office hours and limits. A broken rule is a `*RuleError` (`Code`, `Field`, `Message`). Add or change a rule here, with a test in `rules_test.go`. |
| `store/store.go` | PostgreSQL (pgx): the schema, rooms, the day schedule, bookings. `Book` and `Cancel` load what the rules need, call them, then write. |
| `store/auth.go` | Users and sessions: password hashing (PBKDF2-SHA256, random salt), sign-in, session, sign-out. |
| `store/seed.go` | Demonstration data: users, six rooms, a few bookings on the next working days (`Workday`). Dates are relative to the reset day. |
| `server/server.go` | The JSON API under `/api/`, and the built interface for every other path. |
| `web/src/` | React, TypeScript and Vite. `api.ts` (types and calls), `format.ts` (dates and times), `Field.tsx` (labelled input), `Schedule.tsx` (day view and booking form), `Bookings.tsx` (my bookings, all bookings), `RoomsAdmin.tsx` (facilities), `styles.css` (one stylesheet, color variables at the top). |
| `proof/` | Playwright proof scenarios (`proof/scenarios/*.mjs`) and the recorder (`lib.mjs`). |
| `Dockerfile` | Production image: builds the interface and a static binary, runs on `:8080`. |

## Business rules

All in `store/rules.go`; times are wall-clock times in the server's time zone
(`TZ`, UTC when unset).

A booking (`CheckBooking`):

- the room is not closed (`room_closed`);
- has a title, 100 characters at most;
- is on a working day, Monday to Friday;
- starts and ends on a 15-minute step, within office hours 08:00 to 19:00;
- ends after it starts and lasts 4 hours at most;
- does not start in the past;
- has at least one attendee, and no more than the room's capacity;
- does not overlap another confirmed booking of the room (`overlap`); a slot
  that starts when another ends is fine.

A cancellation (`CheckCancel`): by the person who booked, or facilities
(`forbidden`); the booking is still confirmed (`already_cancelled`) and has
not started. A cancelled booking stays in the lists with status `cancelled`.

A room (`CheckRoom`): a unique name of 60 characters at most, floor 0 to 50,
capacity 1 to 200, equipment among `screen`, `whiteboard`, `video`. Closing
a room keeps its bookings; it only refuses new ones.

## API

JSON in and out. Errors are `{error, message}`, with `field` for a broken
rule: `422` for a rule, `409` for `overlap` and `already_cancelled`, `403` for
`forbidden`, `401` without a session, `404` for an unknown id.

| Route | Who | Does |
|---|---|---|
| `GET /api/health` | anyone | `{"status":"ok","version":"…"}` |
| `POST /api/login` `{login, password}` | anyone | opens a session, returns the user |
| `POST /api/logout` | anyone | closes the session |
| `GET /api/me` | signed in | the user: `{login, name, role}` |
| `GET /api/rooms` | signed in | every room, closed ones included |
| `POST /api/rooms`, `PUT /api/rooms/{id}` `{name, floor, capacity, equipment, closed}` | facilities | creates (201) or replaces a room; `closed: true` closes it |
| `GET /api/schedule?date=` | signed in | `{date, opensAt, closesAt, step, rooms: [room + bookings]}`, confirmed bookings of the day (today by default) |
| `GET /api/bookings?from=&all=true` | signed in | own bookings from `from` (today) on, cancelled included; `all=true` (facilities) for everyone's |
| `POST /api/bookings` `{roomId, date, start, end, title, attendees}` | signed in | books for the signed-in person (201) |
| `POST /api/bookings/{id}/cancel` | signed in | cancels a booking, returns it |
| `POST /api/demo/reset` | anyone | replaces rooms and bookings with the demonstration data (204) |
| `GET /api/demo/accounts` | anyone | the demonstration accounts and their password, listed on the sign-in page |

## Database

PostgreSQL, from `DATABASE_URL`. `Open` applies `schema` in `store/store.go`
at every start, under an advisory lock: every statement must be idempotent
(`CREATE TABLE IF NOT EXISTS`, `CREATE INDEX IF NOT EXISTS`). To add a column,
append `ALTER TABLE … ADD COLUMN IF NOT EXISTS …` with a default, so an
existing database keeps working. Never drop or rename a column in place.

Tables: `users`, `sessions`, `rooms`, `bookings` (`day DATE`, `start_time` and
`end_time TIME`, `status` `confirmed` or `cancelled`). When the database has
no room, `Open` loads the demonstration data.

## Sign-in

Each person signs in with a login and a password (table `users`: login, name,
role `employee` or `facilities`, password hash). `POST /api/login` opens a
12-hour session and sets the `rooms_session` cookie (HttpOnly, SameSite=Lax,
Secure behind HTTPS); the `sessions` table keeps only a hash of the token.
Every API route but `/api/health`, `/api/login`, `/api/logout`,
`/api/demo/reset` and `/api/demo/accounts` needs a session. The person who
acts comes from the session.

Demonstration accounts, all with the password `demo12345678`:

| Login | Person | Role |
|---|---|---|
| `alice` | Alice Martin | employee |
| `ben` | Ben Okafor | employee |
| `chloe` | Chloe Park | employee |
| `sam` | Sam Rivera | facilities |

They are added when missing, at start and on `POST /api/demo/reset`; the
reset keeps users and sessions.

Demonstration rooms (ids 1 to 6 after a reset): Aurora (floor 1, 4 people,
screen), Birch (1, 8, screen and whiteboard), Cedar (2, 12, screen, video,
whiteboard), Dune (2, 2), Ember (3, 20, screen and video), Fjord (3, 6,
whiteboard, closed). Bookings on the next working day: Birch 09:00–10:00
"Weekly planning" (ben), Aurora 10:00–11:00 "One-to-one with Ben" (alice),
Cedar 14:00–15:30 "Product demo rehearsal" (chloe); two working days ahead:
Ember 09:30–11:30 "Quarterly all-hands" (sam), Birch 15:00–16:00 "Hiring
debrief" (alice); three: Dune 11:00–11:30 "Phone interview" (chloe).

## Interface

Simple and clean: reuse the variables of `styles.css` (`--accent`, `--ok`,
`--bad`, `--radius`, `--shadow`…) rather than new colors, and `Field` for a
labelled input. Show the API's `message` for an error, in an element with
`role="alert"`; confirm an action with the toast (`notify`). Dates are shown
with `longDate` or `shortDate` from `format.ts`.

## Commands

- `./run.sh build`: builds the interface and `bin/rooms`.
- `./run.sh start` / `./run.sh stop`: runs or stops the app on
  http://localhost:8080. Without `DATABASE_URL`, `start` runs a throwaway
  PostgreSQL in `/tmp/rooms-pg` (`initdb` and `pg_ctl` from the PATH or
  `/usr/lib/postgresql/*/bin`), and `stop` stops it.
- `./run.sh test`: Go tests. Rule tests need no database; store tests use
  `DATABASE_URL`, else the throwaway PostgreSQL, else they are skipped. Each
  store test works in its own schema.
- `./run.sh proof --intent ROOMS-3 --out DIR`: plays the scenarios of that
  intent against the running server and writes `DIR/proof.json`; `--all`
  plays them all.

## Proof scenarios

Each change gets one to three scenarios in
`proof/scenarios/NNN-short-name.mjs` (next free number), with `intents:` set to
the id of the intent you deliver, e.g. `intents: ["ROOMS-3"]`. They show what a
person sees:

- `p.step(title, async (page) => …)`: a user action. The recorder takes a
  screenshot only if the page changed, and records the API calls it made.
- `p.check(title, async (page) => …)`: an assertion with `expect`.
- `p.login(page, login)`: signs in through the form, inside a `p.step`
  (demonstration password by default, or as a third argument). Each scenario
  starts signed out, from the demonstration data.
- `p.api(title, method, path, body, login)`: a direct API call, recorded, with
  that login's session (signed in through the API on first use, also
  recorded); `""` calls without a session. `p.as(login)` sets the default
  login. These sessions are apart from the browser's.
- `workday(n)`: the date n working days after today, for a bookable day.
  `shortDate(date)` writes a date as the lists show it (`Thu 3 Dec`).

Titles are English sentences a non-developer understands. Use `getByRole`,
`getByLabel` and `getByTestId`; pass `{ exact: true }` to `getByLabel` when a
label is part of another (`End` is in `Attendees`). Existing scenarios must
keep passing; update the one your change alters.

## Working on a change

- One intent, one small change. Do not refactor what the intent does not ask.
- A new or changed rule goes in `store/rules.go`, with a test in
  `store/rules_test.go`; the server and the interface show its message.
- A schema change follows the Database section.
- Run `./run.sh test`, then `./run.sh start` and the proof of your intent.
