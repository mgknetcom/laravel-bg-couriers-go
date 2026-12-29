package core

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // Europe/Sofia must work in minimal containers too.

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
)

// Sofia is the time zone of Bulgarian couriers.
var Sofia = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Sofia")
	if err != nil {
		return time.FixedZone("EET", 2*60*60)
	}

	return loc
}()

// Matches is a case insensitive "contains" for local filtering.
func Matches(haystack, needle string) bool {
	return haystack != "" && needle != "" && strings.Contains(strings.ToLower(haystack), strings.ToLower(needle))
}

// SearchCities searches a whole-country list by post code or part of the name, exact and
// prefix matches first, the way people expect a search box to work.
func SearchCities(cities []bg.City, query string, limit int) []bg.City {
	query = strings.TrimSpace(query)
	if query == "" {
		return []bg.City{}
	}
	lower := strings.ToLower(query)
	rank := func(name string) int {
		n := strings.ToLower(name)
		switch {
		case n == lower:
			return 0
		case strings.HasPrefix(n, lower):
			return 1
		}

		return 2
	}
	found := []bg.City{}
	for _, city := range cities {
		if city.PostCode == query || Matches(city.Name, query) || Matches(city.NameEn, query) {
			found = append(found, city)
		}
	}
	slices.SortStableFunc(found, func(a, b bg.City) int {
		if ra, rb := rank(a.Name), rank(b.Name); ra != rb {
			return ra - rb
		}

		return strings.Compare(a.Name, b.Name)
	})

	return found[:min(len(found), max(1, limit))]
}

// FilterStreets filters a street list by part of the name and limits it.
func FilterStreets(streets []bg.Street, query string, limit int) []bg.Street {
	query = strings.TrimSpace(query)
	out := []bg.Street{}
	for _, street := range streets {
		if query == "" || Matches(street.Name, query) || Matches(street.NameEn, query) {
			out = append(out, street)
		}
	}

	return out[:min(len(out), max(1, limit))]
}

// Limit cuts a list to limit entries (at least one).
func Limit[T any](items []T, limit int) []T {
	if items == nil {
		return []T{}
	}

	return items[:min(len(items), max(1, limit))]
}

// WeekHours builds office hours keyed "mon" to "sun".
func WeekHours(weekdays, saturday, sunday string) map[string]string {
	hours := map[string]string{}
	if weekdays != "" {
		for _, day := range []string{"mon", "tue", "wed", "thu", "fri"} {
			hours[day] = weekdays
		}
	}
	if saturday != "" {
		hours["sat"] = saturday
	}
	if sunday != "" {
		hours["sun"] = sunday
	}
	if len(hours) == 0 {
		return nil
	}

	return hours
}

// OldestFirst sorts events by time, keeping the courier's order for equal times. Events without
// a time count as the Unix epoch.
func OldestFirst(events []bg.TrackingEvent) []bg.TrackingEvent {
	unix := func(t time.Time) int64 {
		if t.IsZero() {
			return 0
		}

		return t.Unix()
	}
	slices.SortStableFunc(events, func(a, b bg.TrackingEvent) int {
		x, y := unix(a.OccurredAt), unix(b.OccurredAt)
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}

		return 0
	})

	return events
}

var layouts = []string{
	time.RFC3339Nano,
	"2006-01-02T15:04:05-0700",
	"2006-01-02T15:04:05.999999999-0700",
	"2006-01-02 15:04:05-07:00",
	time.DateTime,
	"2006-01-02T15:04:05",
	"2006-01-02 15:04",
	"2006-01-02T15:04",
	time.DateOnly,
	"02.01.2006 15:04:05",
	"02.01.2006 15:04",
	"02.01.2006",
}

// ParseTime reads the date formats couriers use. Times without a zone are in loc. It returns the
// zero time for text it cannot read.
func ParseTime(text string, loc *time.Location) time.Time {
	text = strings.TrimSpace(text)
	if text == "" {
		return time.Time{}
	}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, text, loc); err == nil {
			return t
		}
	}

	return time.Time{}
}

// Millis converts a Unix time in milliseconds to a time in loc.
func Millis(v any, loc *time.Location) time.Time {
	ms, ok := Float(v)
	if !ok {
		return time.Time{}
	}

	return time.UnixMilli(int64(ms)).In(loc)
}

var textStatuses = []struct {
	pattern *regexp.Regexp
	status  bg.TrackingStatus
}{
	{regexp.MustCompile(`анулир|отмен|cancel`), bg.StatusCancelled},
	{regexp.MustCompile(`отказ|refus`), bg.StatusRefused},
	{regexp.MustCompile(`върн|return`), bg.StatusReturned},
	{regexp.MustCompile(`неуспеш|недостав|failed|unsuccessful`), bg.StatusFailedAttempt},
	{regexp.MustCompile(`в доставка|за доставка|раздаване|out for delivery`), bg.StatusOutForDelivery},
	{regexp.MustCompile(`доставен|доставена|получен|delivered`), bg.StatusDelivered},
	{regexp.MustCompile(`в офис|в автомат|чака получ|за получаване|at office|ready for pick`), bg.StatusAtOffice},
	{regexp.MustCompile(`създаден|създадена|създаване|регистрир|created`), bg.StatusCreated},
}

// StatusFromText normalises a status text (Bulgarian or English) for couriers without status
// codes. The order matters: "out for delivery" is checked before "delivered".
func StatusFromText(text string) bg.TrackingStatus {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return bg.StatusUnknown
	}
	for _, s := range textStatuses {
		if s.pattern.MatchString(text) {
			return s.status
		}
	}

	return bg.StatusInTransit
}

// PaperSize returns size, or the configured default, or fallback.
func PaperSize(size bg.PaperSize, configured string, fallback bg.PaperSize) bg.PaperSize {
	if size != "" {
		return size
	}
	switch bg.PaperSize(strings.ToUpper(strings.TrimSpace(configured))) {
	case bg.A4:
		return bg.A4
	case bg.A6:
		return bg.A6
	}

	return fallback
}

// Supports reports whether a capability is in the list.
func Supports(list []bg.Capability, c bg.Capability) bool { return slices.Contains(list, c) }

// Labels prints one label per shipment.
func Labels(trackingNumbers []string, label func(string) (bg.Label, error)) ([]bg.Label, error) {
	labels := make([]bg.Label, 0, len(trackingNumbers))
	for _, number := range trackingNumbers {
		l, err := label(number)
		if err != nil {
			return labels, err
		}
		labels = append(labels, l)
	}

	return labels, nil
}

// SyncLists returns the offices and lockers lists of a courier, as far as it supports them.
func SyncLists(c bg.Courier) []List {
	var lists []List
	if c.Supports(bg.CapOffices) {
		lists = append(lists, List{Name: "offices", Load: Count(func(ctx context.Context) ([]bg.Office, error) { return c.Offices(ctx, "") })})
	}
	if c.Supports(bg.CapLockers) {
		lists = append(lists, List{Name: "lockers", Load: Count(func(ctx context.Context) ([]bg.Office, error) { return c.Lockers(ctx, "") })})
	}

	return lists
}
