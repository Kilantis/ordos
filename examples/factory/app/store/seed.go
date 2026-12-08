package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Demonstration data of a fictitious small company: four people, six rooms
// and a few bookings on the next working days, so the demonstration always
// looks current.

// DemoPassword is the password of every demonstration user.
const DemoPassword = "demo12345678"

// SeedUsers are the demonstration users.
var SeedUsers = []User{
	{Login: "alice", Name: "Alice Martin", Role: RoleEmployee},
	{Login: "ben", Name: "Ben Okafor", Role: RoleEmployee},
	{Login: "chloe", Name: "Chloe Park", Role: RoleEmployee},
	{Login: "sam", Name: "Sam Rivera", Role: RoleFacilities},
}

// SeedRooms are the demonstration rooms; they get the ids 1 to 6 in this order.
var SeedRooms = []Room{
	{Name: "Aurora", Floor: 1, Capacity: 4, Equipment: []string{"screen"}},
	{Name: "Birch", Floor: 1, Capacity: 8, Equipment: []string{"screen", "whiteboard"}},
	{Name: "Cedar", Floor: 2, Capacity: 12, Equipment: []string{"screen", "video", "whiteboard"}},
	{Name: "Dune", Floor: 2, Capacity: 2, Equipment: []string{}},
	{Name: "Ember", Floor: 3, Capacity: 20, Equipment: []string{"screen", "video"}},
	{Name: "Fjord", Floor: 3, Capacity: 6, Equipment: []string{"whiteboard"}, Closed: true},
}

// seedBooking is a demonstration booking, day working days after the reset.
type seedBooking struct {
	room, login, start, end, title string
	day, attendees                 int
}

var seedBookings = []seedBooking{
	{"Birch", "ben", "09:00", "10:00", "Weekly planning", 1, 6},
	{"Aurora", "alice", "10:00", "11:00", "One-to-one with Ben", 1, 2},
	{"Cedar", "chloe", "14:00", "15:30", "Product demo rehearsal", 1, 8},
	{"Ember", "sam", "09:30", "11:30", "Quarterly all-hands", 2, 18},
	{"Birch", "alice", "15:00", "16:00", "Hiring debrief", 2, 4},
	{"Dune", "chloe", "11:00", "11:30", "Phone interview", 3, 1},
}

// Workday is the date n working days (Monday to Friday) after now's day.
func Workday(now time.Time, n int) string {
	d := now
	for i := 0; i < n; {
		d = d.AddDate(0, 0, 1)
		if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
			i++
		}
	}
	return d.Format(DateLayout)
}

// Reset replaces the rooms and bookings with the demonstration data and adds
// the missing demonstration users; existing users and sessions stay.
func (s *Store) Reset(ctx context.Context, now time.Time) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `TRUNCATE bookings, rooms RESTART IDENTITY`); err != nil {
		return err
	}
	if err := seedUsers(ctx, tx); err != nil {
		return err
	}
	for _, r := range SeedRooms {
		if _, err := tx.Exec(ctx, `INSERT INTO rooms (name, floor, capacity, equipment, closed) VALUES ($1, $2, $3, $4, $5)`,
			r.Name, r.Floor, r.Capacity, r.Equipment, r.Closed); err != nil {
			return err
		}
	}
	for _, b := range seedBookings {
		if _, err := tx.Exec(ctx, `INSERT INTO bookings (room_id, login, day, start_time, end_time, title, attendees)
			SELECT id, $2, $3::date, $4::time, $5::time, $6, $7 FROM rooms WHERE name = $1`,
			b.room, b.login, Workday(now, b.day), b.start, b.end, b.title, b.attendees); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// querier is a pool or a transaction.
type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// seedUsers adds the demonstration users that are missing.
func seedUsers(ctx context.Context, db querier) error {
	for _, u := range SeedUsers {
		var exists bool
		if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE login = $1)`, u.Login).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		hash, err := HashPassword(DemoPassword)
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `INSERT INTO users (login, name, role, password_hash) VALUES ($1, $2, $3, $4)
			ON CONFLICT (login) DO NOTHING`, u.Login, u.Name, u.Role, hash); err != nil {
			return err
		}
	}
	return nil
}
