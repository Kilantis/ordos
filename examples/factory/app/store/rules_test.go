package store

import (
	"testing"
	"time"
)

// monday is Monday 2030-01-07, 07:00 UTC.
var monday = time.Date(2030, 1, 7, 7, 0, 0, 0, time.UTC)

func TestCheckBooking(t *testing.T) {
	room := Room{ID: 1, Name: "Birch", Capacity: 8}
	ok := BookingRequest{RoomID: 1, Date: "2030-01-07", Start: "09:00", End: "10:00", Title: "Planning", Attendees: 4}
	other := Booking{RoomID: 1, Date: "2030-01-07", Start: "10:00", End: "11:00", Status: Confirmed}
	cases := []struct {
		name   string
		room   func(*Room)
		req    func(*BookingRequest)
		others []Booking
		now    time.Time
		code   string
		field  string
	}{
		{name: "valid"},
		{name: "ends where another starts", others: []Booking{other}},
		{name: "overlaps", req: func(r *BookingRequest) { r.End = "10:15" }, others: []Booking{other}, code: CodeOverlap, field: "start"},
		{name: "overlaps a cancelled booking", req: func(r *BookingRequest) { r.End = "10:15" },
			others: []Booking{{Date: "2030-01-07", Start: "10:00", End: "11:00", Status: Cancelled}}},
		{name: "closed room", room: func(r *Room) { r.Closed = true }, code: CodeRoomClosed, field: "roomId"},
		{name: "no title", req: func(r *BookingRequest) { r.Title = "  " }, code: CodeInvalid, field: "title"},
		{name: "bad date", req: func(r *BookingRequest) { r.Date = "07/01/2030" }, code: CodeInvalid, field: "date"},
		{name: "saturday", req: func(r *BookingRequest) { r.Date = "2030-01-12" }, code: CodeInvalid, field: "date"},
		{name: "bad time", req: func(r *BookingRequest) { r.Start = "9:00" }, code: CodeInvalid, field: "start"},
		{name: "off step", req: func(r *BookingRequest) { r.Start = "09:10" }, code: CodeInvalid, field: "start"},
		{name: "before opening", req: func(r *BookingRequest) { r.Start = "07:45" }, code: CodeInvalid, field: "start"},
		{name: "after closing", req: func(r *BookingRequest) { r.Start, r.End = "18:00", "19:15" }, code: CodeInvalid, field: "start"},
		{name: "until closing", req: func(r *BookingRequest) { r.Start, r.End = "18:00", "19:00" }},
		{name: "end before start", req: func(r *BookingRequest) { r.End = "09:00" }, code: CodeInvalid, field: "end"},
		{name: "four hours", req: func(r *BookingRequest) { r.End = "13:00" }},
		{name: "over four hours", req: func(r *BookingRequest) { r.End = "13:15" }, code: CodeInvalid, field: "end"},
		{name: "started", now: monday.Add(2 * time.Hour), code: CodeInvalid, field: "date"},
		{name: "no attendee", req: func(r *BookingRequest) { r.Attendees = 0 }, code: CodeInvalid, field: "attendees"},
		{name: "at capacity", req: func(r *BookingRequest) { r.Attendees = 8 }},
		{name: "over capacity", req: func(r *BookingRequest) { r.Attendees = 9 }, code: CodeInvalid, field: "attendees"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rm, req, now := room, ok, monday
			if c.room != nil {
				c.room(&rm)
			}
			if c.req != nil {
				c.req(&req)
			}
			if !c.now.IsZero() {
				now = c.now
			}
			err := CheckBooking(rm, req, c.others, now)
			switch {
			case c.code == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case c.code != "" && err == nil:
				t.Fatalf("accepted, want %s", c.code)
			case c.code != "" && (err.Code != c.code || err.Field != c.field):
				t.Fatalf("got %s on %q (%s), want %s on %q", err.Code, err.Field, err.Message, c.code, c.field)
			}
		})
	}
}

func TestCheckCancel(t *testing.T) {
	b := Booking{Login: "alice", Date: "2030-01-07", Start: "09:00", End: "10:00", Status: Confirmed}
	alice := User{Login: "alice", Role: RoleEmployee}
	ben := User{Login: "ben", Role: RoleEmployee}
	sam := User{Login: "sam", Role: RoleFacilities}
	if err := CheckCancel(b, alice, monday); err != nil {
		t.Errorf("owner: %v", err)
	}
	if err := CheckCancel(b, sam, monday); err != nil {
		t.Errorf("facilities: %v", err)
	}
	if err := CheckCancel(b, ben, monday); err == nil || err.Code != CodeForbidden {
		t.Errorf("another employee: %v", err)
	}
	if err := CheckCancel(b, alice, monday.Add(2*time.Hour)); err == nil || err.Code != CodeInvalid {
		t.Errorf("started: %v", err)
	}
	b.Status = Cancelled
	if err := CheckCancel(b, alice, monday); err == nil || err.Code != CodeCancelled {
		t.Errorf("cancelled: %v", err)
	}
}

func TestCheckRoom(t *testing.T) {
	r := Room{Name: " Grove ", Floor: 1, Capacity: 6, Equipment: []string{"whiteboard", "screen", "whiteboard"}}
	if err := CheckRoom(&r); err != nil {
		t.Fatal(err)
	}
	if r.Name != "Grove" || len(r.Equipment) != 2 || r.Equipment[0] != "screen" {
		t.Errorf("normalized to %+v", r)
	}
	for _, bad := range []Room{
		{Name: "", Capacity: 6},
		{Name: "Grove", Capacity: 0},
		{Name: "Grove", Capacity: 6, Floor: -1},
		{Name: "Grove", Capacity: 6, Equipment: []string{"projector"}},
	} {
		if err := CheckRoom(&bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestParseClock(t *testing.T) {
	for in, want := range map[string]int{"08:00": 480, "19:00": 1140, "00:15": 15} {
		if got, ok := ParseClock(in); !ok || got != want {
			t.Errorf("ParseClock(%s) = %d, %v", in, got, ok)
		}
	}
	for _, in := range []string{"8:00", "08:60", "25:00", "24:30", "+8:00", "08:+0", "08:-0", "noon", ""} {
		if _, ok := ParseClock(in); ok {
			t.Errorf("ParseClock(%s) accepted", in)
		}
	}
}

func TestWorkday(t *testing.T) {
	friday := time.Date(2030, 1, 11, 12, 0, 0, 0, time.UTC)
	for n, want := range map[int]string{0: "2030-01-11", 1: "2030-01-14", 5: "2030-01-18"} {
		if got := Workday(friday, n); got != want {
			t.Errorf("Workday(friday, %d) = %s, want %s", n, got, want)
		}
	}
}

func TestPassword(t *testing.T) {
	hash, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(hash, "correct horse") || CheckPassword(hash, "wrong") || CheckPassword("garbage", "") {
		t.Error("CheckPassword disagrees with HashPassword")
	}
}
