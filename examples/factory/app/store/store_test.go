package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// openTest opens a Store in a fresh schema of DATABASE_URL, dropped after the
// test; it skips the test without DATABASE_URL.
func openTest(t *testing.T, now time.Time) *Store {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL is not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("test_%d", time.Now().UnixNano())
	if _, err := conn.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		conn.Exec(ctx, `DROP SCHEMA `+schema+` CASCADE`)
		conn.Close(ctx)
	})
	sep := " "
	if strings.Contains(url, "://") {
		sep = "?"
		if strings.Contains(url, "?") {
			sep = "&"
		}
	}
	s, err := Open(ctx, url+sep+"search_path="+schema, now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func roomID(t *testing.T, s *Store, name string) int64 {
	t.Helper()
	rooms, err := s.Rooms(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rooms {
		if r.Name == name {
			return r.ID
		}
	}
	t.Fatalf("no room %s", name)
	return 0
}

func ruleCode(err error) string {
	if rerr, ok := errors.AsType[*RuleError](err); ok {
		return rerr.Code
	}
	return fmt.Sprint(err)
}

func TestBookCancel(t *testing.T) {
	s := openTest(t, monday)
	ctx := context.Background()
	alice := User{Login: "alice", Name: "Alice Martin", Role: RoleEmployee}
	ben := User{Login: "ben", Name: "Ben Okafor", Role: RoleEmployee}
	day := Workday(monday, 1)
	birch := roomID(t, s, "Birch")

	// The seed has Birch booked from 09:00 to 10:00 on the next working day.
	req := BookingRequest{RoomID: birch, Date: day, Start: "09:30", End: "10:30", Title: "Retro", Attendees: 5}
	if _, err := s.Book(ctx, req, alice, monday); ruleCode(err) != CodeOverlap {
		t.Fatalf("overlapping booking: %v", err)
	}
	req.Start = "10:00"
	b, err := s.Book(ctx, req, alice, monday)
	if err != nil {
		t.Fatal(err)
	}
	if b.RoomName != "Birch" || b.BookedBy != "Alice Martin" || b.Start != "10:00" || b.End != "10:30" || b.Status != Confirmed {
		t.Errorf("booked %+v", b)
	}
	if _, err := s.Cancel(ctx, b.ID, ben, monday); ruleCode(err) != CodeForbidden {
		t.Errorf("cancel by another employee: %v", err)
	}
	if _, err := s.Cancel(ctx, b.ID, alice, monday); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Book(ctx, req, ben, monday); err != nil {
		t.Errorf("rebook a cancelled slot: %v", err)
	}
	mine, err := s.Bookings(ctx, "alice", day)
	if err != nil {
		t.Fatal(err)
	}
	var cancelled bool
	for _, m := range mine {
		cancelled = cancelled || (m.ID == b.ID && m.Status == Cancelled)
	}
	if !cancelled {
		t.Errorf("alice's bookings miss the cancelled one: %+v", mine)
	}
	sched, err := s.Schedule(ctx, day)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range sched {
		if r.ID == birch && len(r.Bookings) != 2 {
			t.Errorf("Birch has %d bookings on %s, want 2", len(r.Bookings), day)
		}
	}
}

func TestRooms(t *testing.T) {
	s := openTest(t, monday)
	ctx := context.Background()
	r, err := s.SaveRoom(ctx, Room{Name: "Grove", Floor: 4, Capacity: 10, Equipment: []string{"video"}})
	if err != nil || r.ID == 0 {
		t.Fatalf("create: %+v, %v", r, err)
	}
	if _, err := s.SaveRoom(ctx, Room{Name: "Birch", Capacity: 3}); ruleCode(err) != CodeInvalid {
		t.Errorf("duplicate name: %v", err)
	}
	r.Closed = true
	if _, err := s.SaveRoom(ctx, r); err != nil {
		t.Fatal(err)
	}
	req := BookingRequest{RoomID: r.ID, Date: Workday(monday, 1), Start: "09:00", End: "10:00", Title: "Sync", Attendees: 2}
	if _, err := s.Book(ctx, req, User{Login: "alice"}, monday); ruleCode(err) != CodeRoomClosed {
		t.Errorf("book a closed room: %v", err)
	}
	if _, err := s.SaveRoom(ctx, Room{ID: 9999, Name: "Nowhere", Capacity: 2}); !errors.Is(err, ErrNotFound) {
		t.Errorf("update unknown room: %v", err)
	}
	if err := s.Reset(ctx, monday); err != nil {
		t.Fatal(err)
	}
	rooms, _ := s.Rooms(ctx)
	if len(rooms) != len(SeedRooms) {
		t.Errorf("after reset: %d rooms", len(rooms))
	}
}

func TestSignIn(t *testing.T) {
	s := openTest(t, monday)
	ctx := context.Background()
	if _, _, err := s.SignIn(ctx, "alice", "wrong", monday); !errors.Is(err, ErrBadCredentials) {
		t.Errorf("wrong password: %v", err)
	}
	if _, _, err := s.SignIn(ctx, "nobody", DemoPassword, monday); !errors.Is(err, ErrBadCredentials) {
		t.Errorf("unknown login: %v", err)
	}
	u, token, err := s.SignIn(ctx, "sam", DemoPassword, monday)
	if err != nil || u.Role != RoleFacilities {
		t.Fatalf("sign in: %+v, %v", u, err)
	}
	if got, err := s.Session(ctx, token, monday.Add(time.Hour)); err != nil || got.Login != "sam" {
		t.Errorf("session: %+v, %v", got, err)
	}
	if _, err := s.Session(ctx, token, monday.Add(SessionLifetime)); !errors.Is(err, ErrNotFound) {
		t.Errorf("expired session: %v", err)
	}
	if err := s.SignOut(ctx, token); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, token, monday); !errors.Is(err, ErrNotFound) {
		t.Errorf("after sign-out: %v", err)
	}
}
