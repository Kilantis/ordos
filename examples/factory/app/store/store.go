// Package store keeps the rooms, bookings, users and sessions in PostgreSQL.
package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DateLayout is how dates travel: YYYY-MM-DD.
const DateLayout = "2006-01-02"

// Statuses of a booking.
const (
	Confirmed = "confirmed"
	Cancelled = "cancelled"
)

// ErrNotFound reports an unknown room, booking or session.
var ErrNotFound = errors.New("not found")

// Room is a meeting room. A closed room keeps its bookings but takes no new one.
type Room struct {
	ID        int64    `json:"id"`
	Name      string   `json:"name"`
	Floor     int      `json:"floor"`
	Capacity  int      `json:"capacity"`
	Equipment []string `json:"equipment"`
	Closed    bool     `json:"closed"`
}

// Booking is a room reserved by one person for a slot of one day.
type Booking struct {
	ID        int64  `json:"id"`
	RoomID    int64  `json:"roomId"`
	RoomName  string `json:"roomName"`
	Login     string `json:"login"`
	BookedBy  string `json:"bookedBy"`
	Date      string `json:"date"`
	Start     string `json:"start"`
	End       string `json:"end"`
	Title     string `json:"title"`
	Attendees int    `json:"attendees"`
	Status    string `json:"status"`
}

// BookingRequest is what a person asks to book.
type BookingRequest struct {
	RoomID    int64  `json:"roomId"`
	Date      string `json:"date"`
	Start     string `json:"start"`
	End       string `json:"end"`
	Title     string `json:"title"`
	Attendees int    `json:"attendees"`
}

// RoomDay is a room with its confirmed bookings of one day.
type RoomDay struct {
	Room
	Bookings []Booking `json:"bookings"`
}

// Store is the database.
type Store struct{ db *pgxpool.Pool }

// Open connects to the database at url, applies the schema and, when there
// is no room yet, loads the demonstration data.
func Open(ctx context.Context, url string, now time.Time) (*Store, error) {
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(ctx, now); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the connections.
func (s *Store) Close() { s.db.Close() }

// schema is applied at every start; each statement must be idempotent. To add
// a column, append an ALTER TABLE ... ADD COLUMN IF NOT EXISTS.
const schema = `
CREATE TABLE IF NOT EXISTS users (
  login TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  role TEXT NOT NULL CHECK (role IN ('employee', 'facilities')),
  password_hash TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
  token_hash TEXT PRIMARY KEY,
  login TEXT NOT NULL REFERENCES users(login) ON DELETE CASCADE,
  expires_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE IF NOT EXISTS rooms (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  floor INTEGER NOT NULL,
  capacity INTEGER NOT NULL CHECK (capacity > 0),
  equipment TEXT[] NOT NULL DEFAULT '{}',
  closed BOOLEAN NOT NULL DEFAULT false
);
CREATE TABLE IF NOT EXISTS bookings (
  id BIGSERIAL PRIMARY KEY,
  room_id BIGINT NOT NULL REFERENCES rooms(id),
  login TEXT NOT NULL REFERENCES users(login),
  day DATE NOT NULL,
  start_time TIME NOT NULL,
  end_time TIME NOT NULL CHECK (end_time > start_time),
  title TEXT NOT NULL,
  attendees INTEGER NOT NULL CHECK (attendees > 0),
  status TEXT NOT NULL DEFAULT 'confirmed' CHECK (status IN ('confirmed', 'cancelled')),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  cancelled_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS bookings_room_day ON bookings (room_id, day);
`

func (s *Store) migrate(ctx context.Context, now time.Time) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// One instance migrates at a time.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7301)`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, schema); err != nil {
		return fmt.Errorf("apply schema: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	var n int
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM rooms`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return s.Reset(ctx, now)
	}
	return seedUsers(ctx, s.db)
}

const roomColumns = `id, name, floor, capacity, equipment, closed`

func scanRoom(row pgx.Row) (Room, error) {
	var r Room
	err := row.Scan(&r.ID, &r.Name, &r.Floor, &r.Capacity, &r.Equipment, &r.Closed)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// Rooms returns every room, closed ones included, by floor and name.
func (s *Store) Rooms(ctx context.Context) ([]Room, error) {
	rows, err := s.db.Query(ctx, `SELECT `+roomColumns+` FROM rooms ORDER BY floor, name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Room, error) { return scanRoom(row) })
}

// SaveRoom creates a room (r.ID == 0) or replaces one, after CheckRoom.
func (s *Store) SaveRoom(ctx context.Context, r Room) (Room, error) {
	if rerr := CheckRoom(&r); rerr != nil {
		return r, rerr
	}
	var row pgx.Row
	if r.ID == 0 {
		row = s.db.QueryRow(ctx, `INSERT INTO rooms (name, floor, capacity, equipment, closed) VALUES ($1, $2, $3, $4, $5)
			RETURNING `+roomColumns, r.Name, r.Floor, r.Capacity, r.Equipment, r.Closed)
	} else {
		row = s.db.QueryRow(ctx, `UPDATE rooms SET name = $2, floor = $3, capacity = $4, equipment = $5, closed = $6 WHERE id = $1
			RETURNING `+roomColumns, r.ID, r.Name, r.Floor, r.Capacity, r.Equipment, r.Closed)
	}
	saved, err := scanRoom(row)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" {
		return r, invalid("name", "A room named %s already exists.", r.Name)
	}
	return saved, err
}

const bookingSelect = `SELECT b.id, b.room_id, r.name, b.login, u.name, to_char(b.day, 'YYYY-MM-DD'),
	to_char(b.start_time, 'HH24:MI'), to_char(b.end_time, 'HH24:MI'), b.title, b.attendees, b.status
	FROM bookings b JOIN rooms r ON r.id = b.room_id JOIN users u ON u.login = b.login`

func collectBookings(rows pgx.Rows, err error) ([]Booking, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Booking, error) { return scanBooking(row) })
}

func scanBooking(row pgx.Row) (Booking, error) {
	var b Booking
	err := row.Scan(&b.ID, &b.RoomID, &b.RoomName, &b.Login, &b.BookedBy, &b.Date, &b.Start, &b.End, &b.Title, &b.Attendees, &b.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, err
}

// Schedule returns every room with its confirmed bookings on date.
func (s *Store) Schedule(ctx context.Context, date string) ([]RoomDay, error) {
	rooms, err := s.Rooms(ctx)
	if err != nil {
		return nil, err
	}
	bookings, err := collectBookings(s.db.Query(ctx, bookingSelect+` WHERE b.day = $1 AND b.status = 'confirmed' ORDER BY b.start_time`, date))
	if err != nil {
		return nil, err
	}
	out := make([]RoomDay, len(rooms))
	for i, r := range rooms {
		out[i] = RoomDay{Room: r, Bookings: []Booking{}}
		for _, b := range bookings {
			if b.RoomID == r.ID {
				out[i].Bookings = append(out[i].Bookings, b)
			}
		}
	}
	return out, nil
}

// Bookings returns the bookings from date on, of login or of everyone when
// login is "", cancelled ones included, in time order.
func (s *Store) Bookings(ctx context.Context, login, from string) ([]Booking, error) {
	return collectBookings(s.db.Query(ctx, bookingSelect+` WHERE ($1 = '' OR b.login = $1) AND b.day >= $2
		ORDER BY b.day, b.start_time, r.name`, login, from))
}

// Book applies CheckBooking and records the booking for u. A *RuleError
// reports a broken rule; ErrNotFound an unknown room.
func (s *Store) Book(ctx context.Context, req BookingRequest, u User, now time.Time) (Booking, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Booking{}, err
	}
	defer tx.Rollback(ctx)
	// Locking the room serializes the bookings of one room.
	room, err := scanRoom(tx.QueryRow(ctx, `SELECT `+roomColumns+` FROM rooms WHERE id = $1 FOR UPDATE`, req.RoomID))
	if err != nil {
		return Booking{}, err
	}
	var others []Booking
	if _, err := time.Parse(DateLayout, req.Date); err == nil {
		others, err = collectBookings(tx.Query(ctx, bookingSelect+` WHERE b.room_id = $1 AND b.day = $2 AND b.status = 'confirmed'`, room.ID, req.Date))
		if err != nil {
			return Booking{}, err
		}
	}
	if rerr := CheckBooking(room, req, others, now); rerr != nil {
		return Booking{}, rerr
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO bookings (room_id, login, day, start_time, end_time, title, attendees)
		VALUES ($1, $2, $3::date, $4::time, $5::time, $6, $7) RETURNING id`,
		room.ID, u.Login, req.Date, req.Start, req.End, strings.TrimSpace(req.Title), req.Attendees).Scan(&id); err != nil {
		return Booking{}, err
	}
	b, err := scanBooking(tx.QueryRow(ctx, bookingSelect+` WHERE b.id = $1`, id))
	if err != nil {
		return Booking{}, err
	}
	return b, tx.Commit(ctx)
}

// Cancel applies CheckCancel and cancels booking id for u.
func (s *Store) Cancel(ctx context.Context, id int64, u User, now time.Time) (Booking, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Booking{}, err
	}
	defer tx.Rollback(ctx)
	b, err := scanBooking(tx.QueryRow(ctx, bookingSelect+` WHERE b.id = $1 FOR UPDATE OF b`, id))
	if err != nil {
		return Booking{}, err
	}
	if rerr := CheckCancel(b, u, now); rerr != nil {
		return Booking{}, rerr
	}
	if _, err := tx.Exec(ctx, `UPDATE bookings SET status = 'cancelled', cancelled_at = $2 WHERE id = $1`, id, now); err != nil {
		return Booking{}, err
	}
	b.Status = Cancelled
	return b, tx.Commit(ctx)
}
