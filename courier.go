package bgcouriers

import (
	"context"
	"net/http"
	"time"
)

var (
	errContextCanceled = context.Canceled
	errContextDeadline = context.DeadlineExceeded
)

// Courier is one courier. Operations a courier cannot do return an error matching
// ErrUnsupported; check Supports first. Every implementation in this module is safe for
// concurrent use.
type Courier interface {
	// Name is the courier's name, such as "econt".
	Name() string
	Capabilities() []Capability
	Supports(capability Capability) bool
	// Limits are the weight, size and destination limits, as data.
	Limits() Limits

	// Cities searches settlements by part of the name or by post code.
	Cities(ctx context.Context, query string, limit int) ([]City, error)
	// Streets lists streets and quarters of a city from the courier's own list, filtered by
	// part of the name.
	Streets(ctx context.Context, cityID, query string, limit int) ([]Street, error)
	// Offices lists staffed offices and partner points. An empty cityID lists all.
	Offices(ctx context.Context, cityID string) ([]Office, error)
	// Lockers lists automated parcel lockers. An empty cityID lists all.
	Lockers(ctx context.Context, cityID string) ([]Office, error)

	Quote(ctx context.Context, request ShipmentRequest) (Quote, error)
	// CreateShipment is sent once and never retried. See Error.OutcomeUnknown.
	CreateShipment(ctx context.Context, request ShipmentRequest) (Shipment, error)
	// Label returns one PDF. An empty size uses the courier's configured default.
	Label(ctx context.Context, trackingNumber string, size PaperSize) (Label, error)
	// Labels returns labels for many shipments. Couriers that print in bulk return one document
	// for all of them (see Label.Covers); the others return one label per shipment.
	Labels(ctx context.Context, trackingNumbers []string, size PaperSize) ([]Label, error)
	// Track returns the events of a shipment, oldest first.
	Track(ctx context.Context, trackingNumber string) ([]TrackingEvent, error)
	// Cancel is sent once and never retried.
	Cancel(ctx context.Context, trackingNumber string) error
	// RequestPickup books a courier visit. It is sent once and never retried.
	RequestPickup(ctx context.Context, request PickupRequest) (Pickup, error)
}

// Syncer is a courier whose slow lists (cities, offices, lockers) can be reloaded into the cache
// ahead of time, so a customer never waits for a whole-country list.
type Syncer interface {
	// Sync reloads every cached list and returns the number of entries per list.
	Sync(ctx context.Context) ([]ListCount, error)
}

// Cache keeps slow lists and access tokens. Values are opaque bytes. Implementations must be
// safe for concurrent use. A Get miss returns false and no error.
type Cache interface {
	Get(ctx context.Context, key string) ([]byte, bool, error)
	Put(ctx context.Context, key string, value []byte, ttl time.Duration) error
	Forget(ctx context.Context, key string) error
}

// Settings are shared by every courier. Build them with Options.
type Settings struct {
	// HTTPClient sends the requests. Nil uses a client with a 5 second connect timeout.
	HTTPClient *http.Client
	// Timeout is the limit of one attempt. ListTimeout is used for whole-country lists.
	Timeout     time.Duration
	ListTimeout time.Duration
	// Retries is how often a read is repeated after a network error or a 5xx answer.
	Retries   int
	RetryWait time.Duration
	// Cache keeps lists and access tokens. Nil uses an in-memory cache per courier.
	Cache Cache
	// CacheLists turns the list cache on. Access tokens are always cached.
	CacheLists  bool
	CacheTTL    time.Duration
	CachePrefix string
	// Currency is the currency of quotes when the courier does not say it.
	Currency string
}

// DefaultSettings are the defaults of the PHP package: 20 s timeout, 120 s for lists, 2 retries
// 300 ms apart, lists cached for a day, EUR.
func DefaultSettings() Settings {
	return Settings{
		Timeout:     20 * time.Second,
		ListTimeout: 120 * time.Second,
		Retries:     2,
		RetryWait:   300 * time.Millisecond,
		CacheLists:  true,
		CacheTTL:    24 * time.Hour,
		CachePrefix: "bg-couriers",
		Currency:    "EUR",
	}
}

// Option changes the Settings of a courier.
type Option func(*Settings)

// WithSettings replaces all settings.
func WithSettings(s Settings) Option { return func(t *Settings) { *t = s } }

// WithHTTPClient sends requests with the given client.
func WithHTTPClient(c *http.Client) Option { return func(s *Settings) { s.HTTPClient = c } }

// WithTimeout sets the limit of one attempt.
func WithTimeout(d time.Duration) Option { return func(s *Settings) { s.Timeout = d } }

// WithListTimeout sets the limit of one attempt for whole-country lists.
func WithListTimeout(d time.Duration) Option { return func(s *Settings) { s.ListTimeout = d } }

// WithRetries sets how often a read is repeated and the wait between attempts.
func WithRetries(retries int, wait time.Duration) Option {
	return func(s *Settings) { s.Retries, s.RetryWait = max(0, retries), max(0, wait) }
}

// WithCache keeps lists and tokens in the given cache.
func WithCache(c Cache) Option { return func(s *Settings) { s.Cache = c } }

// WithCacheTTL sets how long lists stay cached.
func WithCacheTTL(d time.Duration) Option { return func(s *Settings) { s.CacheTTL = d } }

// WithoutListCache loads lists on every call. Access tokens are still cached.
func WithoutListCache() Option { return func(s *Settings) { s.CacheLists = false } }

// NewSettings applies options to the defaults.
func NewSettings(options ...Option) Settings {
	s := DefaultSettings()
	for _, option := range options {
		option(&s)
	}
	if s.Cache == nil {
		s.Cache = NewMemoryCache()
	}
	if s.CachePrefix == "" {
		s.CachePrefix = "bg-couriers"
	}
	if s.Currency == "" {
		s.Currency = "EUR"
	}

	return s
}

type writeKey struct{}

// WithoutRetries marks ctx as a write: calls made with it are sent once and failures without a
// clear answer report Error.OutcomeUnknown. Create, cancel and pickup do this themselves; wrap
// raw write calls (such as econt.Courier.Call) with it as well.
func WithoutRetries(ctx context.Context) context.Context {
	return context.WithValue(ctx, writeKey{}, true)
}

// IsWrite reports whether ctx was marked with WithoutRetries.
func IsWrite(ctx context.Context) bool {
	w, _ := ctx.Value(writeKey{}).(bool)

	return w
}
