package store

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Business rules: what a booking, a cancellation and a room must satisfy.
// Every rule lives here, as a pure function, so it is tested without a
// database. Times are wall-clock times of the office, in the server's time
// zone.

const (
	// OpensAt and ClosesAt are the office hours, in minutes after midnight.
	OpensAt  = 8 * 60
	ClosesAt = 19 * 60
	// Step is the granularity of start and end times, in minutes.
	Step = 15
	// MaxDuration is the longest booking, in minutes.
	MaxDuration = 4 * 60
	// MaxTitle is the longest booking title, in characters.
	MaxTitle = 100
)

// Equipment is what a room can offer.
var Equipment = []string{"screen", "whiteboard", "video"}

// Rule error codes; the server maps them to HTTP statuses.
const (
	CodeInvalid    = "invalid"           // a field breaks a rule: 422
	CodeRoomClosed = "room_closed"       // the room is closed: 422
	CodeOverlap    = "overlap"           // the slot is taken: 409
	CodeCancelled  = "already_cancelled" // 409
	CodeForbidden  = "forbidden"         // 403
)

// RuleError is a broken business rule: the field at fault and a message for
// the person.
type RuleError struct {
	Code    string `json:"error"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
}

func (e *RuleError) Error() string { return e.Message }

func invalid(field, format string, args ...any) *RuleError {
	return &RuleError{Code: CodeInvalid, Field: field, Message: fmt.Sprintf(format, args...)}
}

// ParseClock reads "HH:MM" as minutes after midnight.
func ParseClock(s string) (int, bool) {
	h, m, ok := strings.Cut(s, ":")
	if !ok || len(h) != 2 || len(m) != 2 {
		return 0, false
	}
	for _, digit := range h + m {
		if digit < '0' || digit > '9' {
			return 0, false
		}
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh < 0 || hh > 24 || mm < 0 || mm > 59 || (hh == 24 && mm != 0) {
		return 0, false
	}
	return hh*60 + mm, true
}

// Clock writes minutes after midnight as "HH:MM".
func Clock(minutes int) string { return fmt.Sprintf("%02d:%02d", minutes/60, minutes%60) }

// CheckBooking applies the booking rules to req in room, given the room's
// confirmed bookings that day (others) and the current time.
func CheckBooking(room Room, req BookingRequest, others []Booking, now time.Time) *RuleError {
	if room.Closed {
		return &RuleError{Code: CodeRoomClosed, Field: "roomId", Message: fmt.Sprintf("%s is closed and can't be booked.", room.Name)}
	}
	title := strings.TrimSpace(req.Title)
	if title == "" || len([]rune(title)) > MaxTitle {
		return invalid("title", "A title is required, %d characters at most.", MaxTitle)
	}
	day, err := time.ParseInLocation(DateLayout, req.Date, now.Location())
	if err != nil {
		return invalid("date", "The date must be a YYYY-MM-DD date.")
	}
	if wd := day.Weekday(); wd == time.Saturday || wd == time.Sunday {
		return invalid("date", "The office is open Monday to Friday.")
	}
	start, ok1 := ParseClock(req.Start)
	end, ok2 := ParseClock(req.End)
	if !ok1 || !ok2 {
		return invalid("start", "Start and end must be HH:MM times.")
	}
	if start%Step != 0 || end%Step != 0 {
		return invalid("start", "Start and end must be on a %d-minute step.", Step)
	}
	if start < OpensAt || end > ClosesAt {
		return invalid("start", "Bookings must be within office hours, %s to %s.", Clock(OpensAt), Clock(ClosesAt))
	}
	if end <= start {
		return invalid("end", "The end must be after the start.")
	}
	if end-start > MaxDuration {
		return invalid("end", "A booking lasts %d hours at most.", MaxDuration/60)
	}
	if !day.Add(time.Duration(start) * time.Minute).After(now) {
		return invalid("date", "A booking can't start in the past.")
	}
	if req.Attendees < 1 {
		return invalid("attendees", "There must be at least one attendee.")
	}
	if req.Attendees > room.Capacity {
		return invalid("attendees", "%s holds %d people at most.", room.Name, room.Capacity)
	}
	for _, b := range others {
		bs, _ := ParseClock(b.Start)
		be, _ := ParseClock(b.End)
		if b.Status == Confirmed && b.Date == req.Date && start < be && bs < end {
			return &RuleError{Code: CodeOverlap, Field: "start",
				Message: fmt.Sprintf("%s is already booked from %s to %s.", room.Name, b.Start, b.End)}
		}
	}
	return nil
}

// CheckCancel applies the cancellation rules: the person who booked, or
// facilities, cancels a confirmed booking that has not started.
func CheckCancel(b Booking, u User, now time.Time) *RuleError {
	if b.Login != u.Login && u.Role != RoleFacilities {
		return &RuleError{Code: CodeForbidden, Message: "Only the person who booked, or facilities, can cancel a booking."}
	}
	if b.Status == Cancelled {
		return &RuleError{Code: CodeCancelled, Message: "This booking is already cancelled."}
	}
	day, err := time.ParseInLocation(DateLayout, b.Date, now.Location())
	start, _ := ParseClock(b.Start)
	if err == nil && !day.Add(time.Duration(start)*time.Minute).After(now) {
		return invalid("", "A booking that has started can't be cancelled.")
	}
	return nil
}

// CheckRoom applies the rules of a room's description and normalizes it:
// trimmed name, equipment sorted without duplicates.
func CheckRoom(r *Room) *RuleError {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || len([]rune(r.Name)) > 60 {
		return invalid("name", "A name is required, 60 characters at most.")
	}
	if r.Floor < 0 || r.Floor > 50 {
		return invalid("floor", "The floor goes from 0 to 50.")
	}
	if r.Capacity < 1 || r.Capacity > 200 {
		return invalid("capacity", "The capacity goes from 1 to 200 people.")
	}
	eq := []string{}
	for _, e := range r.Equipment {
		if !slices.Contains(Equipment, e) {
			return invalid("equipment", "Unknown equipment %q: use %s.", e, strings.Join(Equipment, ", "))
		}
		if !slices.Contains(eq, e) {
			eq = append(eq, e)
		}
	}
	slices.Sort(eq)
	r.Equipment = eq
	return nil
}
