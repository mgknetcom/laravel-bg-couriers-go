package laravel

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/fake"
)

// Manager picks a courier by name. It is the service of the package: get it with From. It is
// safe for concurrent use, and every courier is created once per application.
type Manager struct {
	mu        sync.Mutex
	def       string
	options   []bg.Option
	factories map[string]func([]bg.Option) bg.Courier
	extended  map[string]bg.Courier
	couriers  map[string]bg.Courier
	fake      *fake.Fake
}

func newManager(cfg Config) (*Manager, error) {
	m := &Manager{
		def:       cfg.Default,
		options:   cfg.options(),
		factories: cfg.builtIn(),
		extended:  maps.Clone(cfg.Couriers),
		couriers:  map[string]bg.Courier{},
	}
	if m.extended == nil {
		m.extended = map[string]bg.Courier{}
	}
	if !slices.Contains(m.Names(), m.def) {
		return nil, fmt.Errorf("bg-couriers: BG_COURIERS_DEFAULT is %q: %w", m.def, bg.ErrUnknownCourier)
	}

	return m, nil
}

// Courier returns a courier by name; an empty name is the default courier. An unknown name
// fails with bgcouriers.ErrUnknownCourier. While faking, every name answers with the fake.
func (m *Manager) Courier(name string) (bg.Courier, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if name == "" {
		name = m.def
	}
	if m.fake != nil {
		return m.fake.As(name), nil
	}
	if c, ok := m.extended[name]; ok {
		return c, nil
	}
	if c, ok := m.couriers[name]; ok {
		return c, nil
	}
	var c bg.Courier
	if factory, ok := m.factories[name]; ok {
		c = factory(m.options)
	} else if name == fake.Name {
		c = fake.New()
	} else {
		return nil, fmt.Errorf("bg-couriers: %q: %w", name, bg.ErrUnknownCourier)
	}
	m.couriers[name] = c

	return c, nil
}

// Default returns the default courier (BG_COURIERS_DEFAULT).
func (m *Manager) Default() (bg.Courier, error) { return m.Courier("") }

// DefaultName returns the name of the default courier.
func (m *Manager) DefaultName() string {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.def
}

// Names lists the couriers: the built-in ones in the order of the PHP package, then the added
// ones, then "fake".
func (m *Manager) Names() []string {
	names := slices.Clone(order)
	for _, name := range slices.Sorted(maps.Keys(m.extended)) {
		if !slices.Contains(names, name) && name != fake.Name {
			names = append(names, name)
		}
	}

	return append(names, fake.Name)
}

// Extend adds a courier, or replaces one, under a name.
func (m *Manager) Extend(name string, courier bg.Courier) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.extended[name] = courier
}

// Fake makes every courier name answer with one in-memory fake and returns it, for
// application tests. The fake belongs to this application only.
func (m *Manager) Fake() *fake.Fake {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fake = fake.New()

	return m.fake
}

// IsFaking reports whether Fake was called.
func (m *Manager) IsFaking() bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.fake != nil
}

// SyncResult is what Sync did for one courier.
type SyncResult struct {
	Courier string
	Lists   []bg.ListCount
	// Skipped means the courier is not configured and was not asked for by name.
	Skipped bool
	// Err is why the courier failed.
	Err error
}

// Sync reloads the cities, offices and lockers of the named couriers into the cache, or of
// every configured courier when no name is given. A courier that is not configured is an
// error only when it was asked for by name. Sync keeps going after a failure; the error joins
// every failure.
func (m *Manager) Sync(ctx context.Context, names ...string) ([]SyncResult, error) {
	asked := len(names) > 0
	if !asked {
		names = slices.DeleteFunc(m.Names(), func(name string) bool { return name == fake.Name })
	}
	results := make([]SyncResult, 0, len(names))
	var failures []error
	for _, name := range names {
		result := SyncResult{Courier: name}
		courier, err := m.Courier(name)
		if err == nil {
			if syncer, ok := courier.(bg.Syncer); ok {
				result.Lists, err = syncer.Sync(ctx)
			}
		}
		switch {
		case err == nil:
		case !asked && errors.Is(err, bg.ErrMissingConfig):
			result.Skipped = true
		default:
			result.Err = err
			failures = append(failures, err)
		}
		results = append(results, result)
	}

	return results, errors.Join(failures...)
}
