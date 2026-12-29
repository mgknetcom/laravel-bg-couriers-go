// Package laravel registers the Bulgarian couriers with a Laravel Go application: the
// settings come from the same environment variables as the PHP package, office lists go to the
// application cache, HTTP goes through the application's HTTP client (so its fakes, tracing
// and connection pool apply), and the bg-couriers:sync command reloads the lists.
//
//	app, err := laravel.New(laravel.Options{
//		Packages: []laravel.Package{bgcouriers.New()},
//	})
//
//	courier, err := bgcouriers.From(r).Courier("econt")
package laravel

import (
	"context"
	"errors"
	"net/http"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/boxnow"
	"github.com/mgknetcom/laravel-bg-couriers-go/econt"
	"github.com/mgknetcom/laravel-bg-couriers-go/evropat"
	"github.com/mgknetcom/laravel-bg-couriers-go/expressone"
	"github.com/mgknetcom/laravel-bg-couriers-go/sameday"
	"github.com/mgknetcom/laravel-bg-couriers-go/speedy"
	framework "go.laravel.com"
)

// Config holds every setting. Register fills it from the environment, then runs the callbacks
// given to New.
type Config struct {
	// Default is the courier of Manager.Default (BG_COURIERS_DEFAULT, econt).
	Default string

	// Timeout is the limit of one request (BG_COURIERS_TIMEOUT, 20 seconds).
	Timeout time.Duration
	// ListTimeout is the limit for whole-country lists (BG_COURIERS_LIST_TIMEOUT, 120 seconds).
	ListTimeout time.Duration
	// ConnectTimeout is the limit to open a connection (BG_COURIERS_CONNECT_TIMEOUT, 5 seconds).
	ConnectTimeout time.Duration
	// Retries is how often a read is repeated after a connection error or a 5xx answer
	// (BG_COURIERS_RETRIES, 2). Writes are never repeated.
	Retries int
	// RetryWait is the pause before a retry (BG_COURIERS_RETRY_SLEEP in milliseconds, 300).
	RetryWait time.Duration

	// CacheLists keeps cities, offices and lockers in the cache (BG_COURIERS_CACHE, true).
	// Login tokens are always cached.
	CacheLists bool
	// CacheStore is the Laravel cache store (BG_COURIERS_CACHE_STORE, the default store).
	CacheStore string
	// CacheTTL is how long lists stay cached (BG_COURIERS_CACHE_TTL in seconds, 86400).
	CacheTTL time.Duration
	// Cache replaces the Laravel cache, for example with bgcouriers.NewMemoryCache().
	Cache bg.Cache
	// HTTPClient replaces the application's HTTP client.
	HTTPClient *http.Client

	Econt      econt.Config
	Speedy     speedy.Config
	BoxNow     boxnow.Config
	Sameday    sameday.Config
	ExpressOne expressone.Config
	Evropat    evropat.Config

	// Couriers adds or replaces couriers by name.
	Couriers map[string]bg.Courier
}

// Package is the Laravel Go package.
type Package struct{ configure []func(*Config) }

// New returns the package. The callbacks change the settings after the environment is read.
func New(configure ...func(*Config)) *Package { return &Package{configure: configure} }

var _ framework.Package = (*Package)(nil)

// Register reads the settings and installs the Manager service and the bg-couriers:sync
// command. It never contacts a courier, and it may run more than once: every application gets
// its own state.
func (p *Package) Register(app *framework.Registrar) error {
	env := app.Env()
	getenv := func(name string) string { return env.String(name, "") }
	cfg := Config{
		Default:        env.String("BG_COURIERS_DEFAULT", econt.Name),
		Timeout:        time.Duration(env.Int("BG_COURIERS_TIMEOUT", 20)) * time.Second,
		ListTimeout:    time.Duration(env.Int("BG_COURIERS_LIST_TIMEOUT", 120)) * time.Second,
		ConnectTimeout: time.Duration(env.Int("BG_COURIERS_CONNECT_TIMEOUT", 5)) * time.Second,
		Retries:        env.Int("BG_COURIERS_RETRIES", 2),
		RetryWait:      time.Duration(env.Int("BG_COURIERS_RETRY_SLEEP", 300)) * time.Millisecond,
		CacheLists:     env.Bool("BG_COURIERS_CACHE", true),
		CacheStore:     env.String("BG_COURIERS_CACHE_STORE", ""),
		CacheTTL:       time.Duration(env.Int("BG_COURIERS_CACHE_TTL", 86400)) * time.Second,
		Econt:          econt.FromEnv(getenv),
		Speedy:         speedy.FromEnv(getenv),
		BoxNow:         boxnow.FromEnv(getenv),
		Sameday:        sameday.FromEnv(getenv),
		ExpressOne:     expressone.FromEnv(getenv),
		Evropat:        evropat.FromEnv(getenv),
	}
	for _, change := range p.configure {
		change(&cfg)
	}
	if err := cfg.validate(); err != nil {
		return err
	}
	manager, err := newManager(cfg)
	if err != nil {
		return err
	}
	app.Services(manager)
	app.Commands(&syncCommand{})

	return nil
}

func (cfg Config) validate() error {
	switch {
	case cfg.Timeout <= 0 || cfg.ListTimeout <= 0:
		return errors.New("bg-couriers: timeouts must be positive")
	case cfg.ConnectTimeout < 0:
		return errors.New("bg-couriers: the connect timeout cannot be negative")
	case cfg.Retries < 0 || cfg.RetryWait < 0:
		return errors.New("bg-couriers: retries cannot be negative")
	case cfg.CacheTTL < 0:
		return errors.New("bg-couriers: the cache TTL cannot be negative")
	}

	return nil
}

// From returns the Manager of the request, job or command's application.
func From(ctx context.Context) *Manager { return framework.ServicesOf[*Manager](ctx) }

// options turns the configuration into the options every courier gets.
func (cfg Config) options() []bg.Option {
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Transport: nativeTransport{connect: cfg.ConnectTimeout}}
	}
	cache := cfg.Cache
	if cache == nil {
		cache = LaravelCache(cfg.CacheStore)
	}
	options := []bg.Option{
		bg.WithHTTPClient(client),
		bg.WithTimeout(cfg.Timeout),
		bg.WithListTimeout(cfg.ListTimeout),
		bg.WithRetries(cfg.Retries, cfg.RetryWait),
		bg.WithCache(cache),
		bg.WithCacheTTL(cfg.CacheTTL),
	}
	if !cfg.CacheLists {
		options = append(options, bg.WithoutListCache())
	}

	return options
}

// builtIn are the couriers of the package, in the order of the PHP config.
func (cfg Config) builtIn() map[string]func(options []bg.Option) bg.Courier {
	return map[string]func([]bg.Option) bg.Courier{
		econt.Name:      func(o []bg.Option) bg.Courier { return econt.New(cfg.Econt, o...) },
		speedy.Name:     func(o []bg.Option) bg.Courier { return speedy.New(cfg.Speedy, o...) },
		boxnow.Name:     func(o []bg.Option) bg.Courier { return boxnow.New(cfg.BoxNow, o...) },
		sameday.Name:    func(o []bg.Option) bg.Courier { return sameday.New(cfg.Sameday, o...) },
		expressone.Name: func(o []bg.Option) bg.Courier { return expressone.New(cfg.ExpressOne, o...) },
		evropat.Name:    func(o []bg.Option) bg.Courier { return evropat.New(cfg.Evropat, o...) },
	}
}

// order is the order of the PHP config.
var order = []string{econt.Name, speedy.Name, boxnow.Name, sameday.Name, expressone.Name, evropat.Name}
