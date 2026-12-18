package schedule

import (
	"fmt"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/robfig/cron/v3"
)

var parser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

// LoadLocation resolves an explicit time zone independently of the host's local zone.
func LoadLocation(name string) (*time.Location, error) {
	if name == "" || name == "Local" || strings.IndexFunc(name, func(r rune) bool { return r <= ' ' }) >= 0 {
		return nil, fmt.Errorf("want an explicit IANA time zone, got %q", name)
	}
	return time.LoadLocation(name)
}

// Parse compiles a five-field expression in the declared time zone.
func Parse(expression string, location *time.Location) (cron.Schedule, error) {
	fields := strings.Fields(expression)
	if len(fields) != 5 {
		return nil, fmt.Errorf("want 5 cron fields, got %d", len(fields))
	}
	return parser.Parse("CRON_TZ=" + location.String() + " " + strings.Join(fields, " "))
}
