# Rooms

A small meeting-room booking app for a fictitious company, used as the
application that the example factory's AI agents develop. People sign in, see
which rooms are free on a day, book a slot and cancel it; facilities manage
the rooms.

Go (standard library HTTP, PostgreSQL through pgx) serves a JSON API and a
React interface built with Vite.

## Run it

Requirements: Go, Node.js, and either a PostgreSQL database in `DATABASE_URL`
or the PostgreSQL server binaries (`initdb`, `pg_ctl`) for a throwaway local
cluster.

For browser proofs, install the matching Chromium once:

```sh
cd proof
npm ci
npm exec -- playwright install chromium
node --test lib.test.mjs
cd ..
```

On Linux, use `playwright install --with-deps chromium` if browser system
libraries are missing. The factory worker image already includes them.

```sh
./run.sh start     # http://localhost:8080
./run.sh test
./run.sh proof --out /tmp/rooms-proof
./run.sh stop
```

Sign in as `alice` (employee) or `sam` (facilities); the demonstration
password is in `AGENTS.md`.

With Docker:

```sh
docker build -t rooms .
docker run -p 8080:8080 -e DATABASE_URL=postgres://user:password@host:5432/rooms rooms
```

`AGENTS.md` describes the rules, the API and the conventions in detail.
