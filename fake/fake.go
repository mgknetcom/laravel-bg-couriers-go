// Package fake is an in-memory courier for application tests: no HTTP, set answers and
// assertions on what was sent.
//
//	f := fake.New().WithQuote(650)
//	courier := f.As("econt")
//	shipment, _ := courier.CreateShipment(ctx, request)
//	f.AssertShipmentCreated(t, func(r bgcouriers.ShipmentRequest, courier string) bool {
//		return courier == "econt" && r.CODCents == 2550
//	})
//
// With the laravel package, Manager.Fake makes every courier name answer with one fake.
package fake

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
)

// Name is the name of the fake when it is not viewed as another courier.
const Name = "fake"

type created struct {
	courier  string
	request  bg.ShipmentRequest
	shipment bg.Shipment
}

type pickup struct {
	courier string
	request bg.PickupRequest
	pickup  bg.Pickup
}

// Fake keeps the answers and records the calls. It is safe for concurrent use. Its own methods
// answer as the courier "fake"; As gives views with other names that share the same state.
type Fake struct {
	*Courier
	state *state
}

type state struct {
	mu           sync.Mutex
	capabilities []bg.Capability
	cities       []bg.City
	streets      []bg.Street
	offices      []bg.Office
	limits       bg.Limits
	quoteCents   int64
	tracking     map[string][]bg.TrackingEvent
	created      []created
	cancelled    []string
	pickups      []pickup
	failure      error
	sequence     int
}

// New returns a fake that supports everything and quotes 5.00.
func New() *Fake {
	s := &state{
		capabilities: bg.AllCapabilities(),
		limits:       bg.DefaultLimits(),
		quoteCents:   500,
		tracking:     map[string][]bg.TrackingEvent{},
	}

	return &Fake{Courier: &Courier{name: Name, state: s}, state: s}
}

// As returns the fake answering as the named courier, so recorded data knows which courier was
// asked.
func (f *Fake) As(name string) *Courier {
	return &Courier{name: name, state: f.state}
}

// WithCapabilities sets what the fake supports. Other operations fail with ErrUnsupported.
func (f *Fake) WithCapabilities(capabilities ...bg.Capability) *Fake {
	f.lock(func(s *state) { s.capabilities = slices.Clone(capabilities) })

	return f
}

// WithCities sets the city list.
func (f *Fake) WithCities(cities ...bg.City) *Fake {
	f.lock(func(s *state) { s.cities = slices.Clone(cities) })

	return f
}

// WithStreets sets the street list.
func (f *Fake) WithStreets(streets ...bg.Street) *Fake {
	f.lock(func(s *state) { s.streets = slices.Clone(streets) })

	return f
}

// WithOffices sets offices and lockers together; they are split by Office.Type.
func (f *Fake) WithOffices(offices ...bg.Office) *Fake {
	f.lock(func(s *state) { s.offices = slices.Clone(offices) })

	return f
}

// WithQuote sets the price of quotes and created shipments.
func (f *Fake) WithQuote(cents int64) *Fake {
	f.lock(func(s *state) { s.quoteCents = cents })

	return f
}

// WithTracking sets the events of a tracking number.
func (f *Fake) WithTracking(trackingNumber string, events ...bg.TrackingEvent) *Fake {
	f.lock(func(s *state) { s.tracking[trackingNumber] = slices.Clone(events) })

	return f
}

// WithLimits sets the limits.
func (f *Fake) WithLimits(limits bg.Limits) *Fake {
	f.lock(func(s *state) { s.limits = limits })

	return f
}

// FailNextWith makes the next call return err, once.
func (f *Fake) FailNextWith(err error) *Fake {
	f.lock(func(s *state) { s.failure = err })

	return f
}

// Shipments returns the created shipments.
func (f *Fake) Shipments() []bg.Shipment {
	var out []bg.Shipment
	f.lock(func(s *state) {
		for _, c := range s.created {
			out = append(out, c.shipment)
		}
	})

	return out
}

// AssertShipmentCreated checks that exactly one created shipment matches. A nil match
// matches every shipment.
func (f *Fake) AssertShipmentCreated(t testing.TB, match func(r bg.ShipmentRequest, courier string) bool) {
	t.Helper()
	f.AssertShipmentCreatedTimes(t, 1, match)
}

// AssertShipmentCreatedTimes checks how many created shipments match.
func (f *Fake) AssertShipmentCreatedTimes(t testing.TB, times int, match func(r bg.ShipmentRequest, courier string) bool) {
	t.Helper()
	found := 0
	f.lock(func(s *state) {
		for _, c := range s.created {
			if match == nil || match(c.request, c.courier) {
				found++
			}
		}
	})
	if found != times {
		t.Errorf("Expected %d matching shipment(s), found %d.", times, found)
	}
}

// AssertNothingCreated checks that no shipment was created.
func (f *Fake) AssertNothingCreated(t testing.TB) {
	t.Helper()
	if n := len(f.Shipments()); n > 0 {
		t.Errorf("Expected no shipments, but %d were created.", n)
	}
}

// AssertCancelled checks that a shipment was cancelled.
func (f *Fake) AssertCancelled(t testing.TB, trackingNumber string) {
	t.Helper()
	var done bool
	f.lock(func(s *state) { done = slices.Contains(s.cancelled, trackingNumber) })
	if !done {
		t.Errorf("Shipment %s was not cancelled.", trackingNumber)
	}
}

// AssertPickupRequested checks that exactly one pickup request matches. A nil match matches
// every request.
func (f *Fake) AssertPickupRequested(t testing.TB, match func(r bg.PickupRequest, courier string) bool) {
	t.Helper()
	f.AssertPickupRequestedTimes(t, 1, match)
}

// AssertPickupRequestedTimes checks how many pickup requests match.
func (f *Fake) AssertPickupRequestedTimes(t testing.TB, times int, match func(r bg.PickupRequest, courier string) bool) {
	t.Helper()
	found := 0
	f.lock(func(s *state) {
		for _, p := range s.pickups {
			if match == nil || match(p.request, p.courier) {
				found++
			}
		}
	})
	if found != times {
		t.Errorf("Expected %d matching pickup request(s), found %d.", times, found)
	}
}

func (f *Fake) lock(fn func(*state)) {
	f.state.mu.Lock()
	defer f.state.mu.Unlock()
	fn(f.state)
}

// Courier is a view of the fake under one courier name. It implements bgcouriers.Courier.
type Courier struct {
	name  string
	state *state
}

var _ bg.Courier = (*Courier)(nil)

// Name returns the courier name of the view.
func (c *Courier) Name() string { return c.name }

// Capabilities returns what the fake supports.
func (c *Courier) Capabilities() []bg.Capability {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()

	return slices.Clone(c.state.capabilities)
}

// Supports reports whether the fake supports an operation.
func (c *Courier) Supports(capability bg.Capability) bool {
	return slices.Contains(c.Capabilities(), capability)
}

// Limits returns the set limits.
func (c *Courier) Limits() bg.Limits {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()

	return c.state.limits
}

// Cities returns the set cities whose name contains query or whose post code is query.
func (c *Courier) Cities(_ context.Context, query string, limit int) ([]bg.City, error) {
	return guarded(c, bg.CapCities, func(s *state) []bg.City {
		out := []bg.City{}
		for _, city := range s.cities {
			if query == "" || contains(city.Name, query) || city.PostCode == query {
				out = append(out, city)
			}
		}

		return out[:min(len(out), max(0, limit))]
	})
}

// Streets returns the set streets of a city whose name contains query.
func (c *Courier) Streets(_ context.Context, cityID, query string, limit int) ([]bg.Street, error) {
	return guarded(c, bg.CapStreets, func(s *state) []bg.Street {
		out := []bg.Street{}
		for _, street := range s.streets {
			if (street.CityID == "" || street.CityID == cityID) && (query == "" || contains(street.Name, query)) {
				out = append(out, street)
			}
		}

		return out[:min(len(out), max(0, limit))]
	})
}

// Offices returns the set offices.
func (c *Courier) Offices(_ context.Context, cityID string) ([]bg.Office, error) {
	return guarded(c, bg.CapOffices, func(s *state) []bg.Office { return filter(s.offices, bg.OfficeTypeOffice, cityID) })
}

// Lockers returns the set lockers.
func (c *Courier) Lockers(_ context.Context, cityID string) ([]bg.Office, error) {
	return guarded(c, bg.CapLockers, func(s *state) []bg.Office { return filter(s.offices, bg.OfficeTypeLocker, cityID) })
}

// Quote returns the set price.
func (c *Courier) Quote(_ context.Context, r bg.ShipmentRequest) (bg.Quote, error) {
	return guarded(c, bg.CapQuote, func(s *state) bg.Quote { return c.quote(s, r) })
}

func (c *Courier) quote(s *state, r bg.ShipmentRequest) bg.Quote {
	return bg.Quote{Courier: c.name, Total: bg.Money{Cents: s.quoteCents, Currency: r.CurrencyOrDefault()}, ServiceCode: r.ServiceCode}
}

// CreateShipment records the request and returns FAKE00000001, FAKE00000002 and so on, with a
// "created" tracking event.
func (c *Courier) CreateShipment(_ context.Context, r bg.ShipmentRequest) (bg.Shipment, error) {
	return guarded(c, bg.CapCreateShipment, func(s *state) bg.Shipment {
		s.sequence++
		number := fmt.Sprintf("FAKE%08d", s.sequence)
		price := c.quote(s, r)
		shipment := bg.Shipment{Courier: c.name, TrackingNumber: number, ParcelIDs: []string{number}, Price: &price}
		s.created = append(s.created, created{courier: c.name, request: r, shipment: shipment})
		if _, ok := s.tracking[number]; !ok {
			s.tracking[number] = []bg.TrackingEvent{{
				Courier: c.name, Status: bg.StatusCreated, Description: "Shipment created", OccurredAt: time.Now(), Code: "created",
			}}
		}

		return shipment
	})
}

// Label returns a small PDF.
func (c *Courier) Label(_ context.Context, trackingNumber string, _ bg.PaperSize) (bg.Label, error) {
	return guarded(c, bg.CapLabel, func(*state) bg.Label {
		return bg.Label{
			Courier: c.name, TrackingNumber: trackingNumber, MimeType: "application/pdf",
			Contents: fmt.Appendf(nil, "%%PDF-1.4\n%% fake label for %s\n%%%%EOF\n", trackingNumber),
		}
	})
}

// Labels returns one PDF per shipment.
func (c *Courier) Labels(ctx context.Context, trackingNumbers []string, size bg.PaperSize) ([]bg.Label, error) {
	labels := []bg.Label{}
	for _, n := range trackingNumbers {
		label, err := c.Label(ctx, n, size)
		if err != nil {
			return nil, err
		}
		labels = append(labels, label)
	}

	return labels, nil
}

// Track returns the set or created events.
func (c *Courier) Track(_ context.Context, trackingNumber string) ([]bg.TrackingEvent, error) {
	return guarded(c, bg.CapTracking, func(s *state) []bg.TrackingEvent {
		return append([]bg.TrackingEvent{}, s.tracking[trackingNumber]...)
	})
}

// Cancel records the cancellation.
func (c *Courier) Cancel(_ context.Context, trackingNumber string) error {
	_, err := guarded(c, bg.CapCancel, func(s *state) struct{} {
		s.cancelled = append(s.cancelled, trackingNumber)

		return struct{}{}
	})

	return err
}

// RequestPickup records the request and returns PICKUP000001, PICKUP000002 and so on.
func (c *Courier) RequestPickup(_ context.Context, r bg.PickupRequest) (bg.Pickup, error) {
	return guarded(c, bg.CapPickup, func(s *state) bg.Pickup {
		p := bg.Pickup{
			Courier: c.name, ID: fmt.Sprintf("PICKUP%06d", len(s.pickups)+1), TrackingNumbers: r.TrackingNumbers,
			From: r.FromTime(), Until: r.UntilTime(),
		}
		s.pickups = append(s.pickups, pickup{courier: c.name, request: r, pickup: p})

		return p
	})
}

// Sync counts the set lists, like a real courier that reloaded them.
func (c *Courier) Sync(ctx context.Context) ([]bg.ListCount, error) {
	var counts []bg.ListCount
	if c.Supports(bg.CapOffices) {
		offices, err := c.Offices(ctx, "")
		if err != nil {
			return nil, err
		}
		counts = append(counts, bg.ListCount{List: "offices", Count: len(offices)})
	}
	if c.Supports(bg.CapLockers) {
		lockers, err := c.Lockers(ctx, "")
		if err != nil {
			return nil, err
		}
		counts = append(counts, bg.ListCount{List: "lockers", Count: len(lockers)})
	}

	return counts, nil
}

// guarded returns a set failure once, then ErrUnsupported for a dropped capability, then runs
// fn under the lock.
func guarded[T any](c *Courier, capability bg.Capability, fn func(*state) T) (T, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	var zero T
	if err := c.state.failure; err != nil {
		c.state.failure = nil

		return zero, err
	}
	if !slices.Contains(c.state.capabilities, capability) {
		return zero, bg.Unsupported(c.name, capability, "")
	}

	return fn(c.state), nil
}

func filter(offices []bg.Office, kind bg.OfficeType, cityID string) []bg.Office {
	out := []bg.Office{}
	for _, o := range offices {
		if o.Type == kind && (cityID == "" || o.CityID == cityID) {
			out = append(out, o)
		}
	}

	return out
}

func contains(text, part string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(part))
}
