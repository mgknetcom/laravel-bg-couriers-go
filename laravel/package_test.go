package laravel_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/econt"
	"github.com/mgknetcom/laravel-bg-couriers-go/fake"
	"github.com/mgknetcom/laravel-bg-couriers-go/internal/testkit"
	bgcouriers "github.com/mgknetcom/laravel-bg-couriers-go/laravel"
	"github.com/mgknetcom/laravel-bg-couriers-go/speedy"
	framework "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

var credentials = map[string]string{
	"ECONT_USERNAME": "econt-user", "ECONT_PASSWORD": "econt-secret",
	"SPEEDY_USERNAME": "speedy-user", "SPEEDY_PASSWORD": "speedy-secret",
	"BG_COURIERS_RETRY_SLEEP": "0",
}

func newApp(t *testing.T, pkg framework.Package, env map[string]string) *laraveltest.Client {
	t.Helper()

	return laraveltest.New(t, framework.Options{
		Packages: []framework.Package{pkg},
		Routes: framework.Routes{Bare: func(route *routing.Router, _ *config.Config) {
			route.Get("/offices", func(r *web.Request) *web.Response {
				courier, err := bgcouriers.From(r).Default()
				if err != nil {
					return web.Fail(err)
				}
				offices, err := courier.Offices(r, "")
				if err != nil {
					return web.Fail(err)
				}

				return web.Text(courier.Name() + ": " + offices[0].Name)
			})
		}},
	}, laraveltest.Env(env))
}

func fixture(t *testing.T, path string) httpclienttest.Response {
	t.Helper()

	return httpclienttest.JSON(json.RawMessage(testkit.Fixture(t, path)))
}

func fakeEcontLists(t *testing.T, app *laraveltest.Client) *httpclienttest.Fake {
	t.Helper()

	return httpclienttest.New(app).PreventStrayRequests().
		Respond("demo.econt.com/ee/services/Nomenclatures/NomenclaturesService.getCities.json", fixture(t, "econt/cities.json")).
		Respond("demo.econt.com/ee/services/Nomenclatures/NomenclaturesService.getOffices.json", fixture(t, "econt/offices.json"))
}

func TestSendsThroughTheApplicationHTTPClientWithTheEnvironmentSettings(t *testing.T) {
	app := newApp(t, bgcouriers.New(), credentials)
	fake := fakeEcontLists(t, app)

	app.Get("/offices").AssertOK().AssertSee("econt: ")
	fake.AssertSent(func(req *httpclienttest.Request) bool {
		user, pass, ok := (&http.Request{Header: req.Header}).BasicAuth()

		return req.Method == http.MethodPost && strings.HasPrefix(req.URL, "https://demo.econt.com/ee/services/") && ok && user == "econt-user" && pass == "econt-secret"
	})
	fake.AssertSentCount(1)
}

func TestKeepsOfficeListsInTheApplicationCache(t *testing.T) {
	app := newApp(t, bgcouriers.New(), credentials)
	fake := fakeEcontLists(t, app)

	app.Get("/offices").AssertOK()
	app.Get("/offices").AssertOK()
	courier, _ := bgcouriers.From(app.Context()).Courier("econt")
	if lockers, err := courier.Lockers(app.Context(), ""); err != nil || len(lockers) != 1 {
		t.Fatalf("got %v %v", lockers, err)
	}
	fake.AssertSentCount(1)
}

func TestSkipsTheCacheWhenItIsTurnedOff(t *testing.T) {
	env := map[string]string{"BG_COURIERS_CACHE": "false"}
	for k, v := range credentials {
		env[k] = v
	}
	app := newApp(t, bgcouriers.New(), env)
	fake := fakeEcontLists(t, app)

	app.Get("/offices").AssertOK()
	app.Get("/offices").AssertOK()
	fake.AssertSentCount(2)
}

func TestReadsEveryCourierFromTheEnvironmentAndTheCallbacksWin(t *testing.T) {
	var seen bgcouriers.Config
	pkg := bgcouriers.New(func(cfg *bgcouriers.Config) {
		seen = *cfg
		cfg.Default = "speedy"
		cfg.Speedy.Password = "from-code"
	})
	app := newApp(t, pkg, map[string]string{
		"BG_COURIERS_DEFAULT": "econt", "BG_COURIERS_TIMEOUT": "7", "BG_COURIERS_RETRIES": "0", "BG_COURIERS_CACHE_TTL": "60",
		"ECONT_SANDBOX": "false", "ECONT_USERNAME": "u", "SPEEDY_USERNAME": "speedy-user", "SPEEDY_PASSWORD": "env",
		"BOXNOW_CLIENT_ID": "box", "SAMEDAY_PICKUP_POINT_ID": "11", "EXPRESSONE_USERNAME": "exo", "EVROPAT_API_KEY": "key",
		"EVROPAT_PAPER_SIZE": "A6",
	})
	if seen.Timeout.Seconds() != 7 || seen.Retries != 0 || seen.CacheTTL.Seconds() != 60 || seen.ListTimeout.Seconds() != 120 || seen.ConnectTimeout.Seconds() != 5 ||
		!seen.CacheLists || !seen.Econt.Live || seen.BoxNow.Live || seen.Econt.Username != "u" || seen.BoxNow.ClientID != "box" || seen.Sameday.PickupPointID != "11" ||
		seen.ExpressOne.Username != "exo" || seen.Evropat.APIKey != "key" || seen.Evropat.PaperSize != "A6" || seen.Speedy.Password != "env" {
		t.Fatalf("unexpected %+v", seen)
	}
	manager := bgcouriers.From(app.Context())
	if manager.DefaultName() != "speedy" {
		t.Fatalf("got %s", manager.DefaultName())
	}
	fake := httpclienttest.New(app).PreventStrayRequests().Respond("api.speedy.bg/v1/location/site", fixture(t, "speedy/sites.json"))
	courier, _ := manager.Default()
	if _, err := courier.Cities(app.Context(), "Русе", 5); err != nil {
		t.Fatal(err)
	}
	fake.AssertSent(func(req *httpclienttest.Request) bool { return req.Data()["password"] == "from-code" })
}

func TestListsAndResolvesEveryCourier(t *testing.T) {
	manager := bgcouriers.From(newApp(t, bgcouriers.New(), nil).Context())

	if got := strings.Join(manager.Names(), ","); got != "econt,speedy,boxnow,sameday,expressone,evropat,fake" {
		t.Fatalf("got %s", got)
	}
	for _, name := range manager.Names() {
		courier, err := manager.Courier(name)
		if err != nil || courier.Name() != name {
			t.Fatalf("%s: %v", name, err)
		}
		again, _ := manager.Courier(name)
		if again != courier {
			t.Fatalf("%s is created again", name)
		}
	}
	if c, _ := manager.Default(); c.Name() != econt.Name {
		t.Fatalf("the default must be econt, got %s", c.Name())
	}
	if _, err := manager.Courier("pigeon"); !errors.Is(err, bg.ErrUnknownCourier) {
		t.Fatalf("got %v", err)
	}
}

func TestCanBeExtendedWithACustomCourier(t *testing.T) {
	custom := fake.New().As("pigeon")
	manager := bgcouriers.From(newApp(t, bgcouriers.New(func(cfg *bgcouriers.Config) {
		cfg.Couriers = map[string]bg.Courier{"pigeon": custom}
		cfg.Default = "pigeon"
	}), nil).Context())

	if c, _ := manager.Default(); c != custom || !strings.Contains(strings.Join(manager.Names(), ","), "evropat,pigeon,fake") {
		t.Fatalf("got %v %v", c, manager.Names())
	}
	manager.Extend("speedy", fake.New().As("speedy-test"))
	if c, _ := manager.Courier("speedy"); c.Name() != "speedy-test" {
		t.Fatalf("got %s", c.Name())
	}
}

func TestFakesEveryCourierForApplicationTestsWithoutHTTP(t *testing.T) {
	app := newApp(t, bgcouriers.New(), credentials)
	http := httpclienttest.New(app).PreventStrayRequests()
	manager := bgcouriers.From(app.Context())
	f := manager.Fake().WithQuote(650).WithOffices(bg.Office{ID: "1127", Type: bg.OfficeTypeOffice, Name: "Fake office", CityID: "41"})

	app.Get("/offices").AssertOK().AssertSee("econt: Fake office")
	courier, _ := manager.Courier("speedy")
	shipment, err := courier.CreateShipment(app.Context(), testkit.OfficeToOffice("1", "2"))
	if err != nil || !manager.IsFaking() || shipment.Courier != speedy.Name || shipment.Price.Total.Cents != 650 {
		t.Fatalf("got %+v %v", shipment, err)
	}
	f.AssertShipmentCreated(t, func(r bg.ShipmentRequest, name string) bool { return name == "speedy" && r.CODCents == 2550 })
	http.AssertNothingSent()
}

func TestRepeatedRegistrationKeepsEveryApplicationApart(t *testing.T) {
	pkg := bgcouriers.New()
	first := newApp(t, pkg, map[string]string{"BG_COURIERS_DEFAULT": "econt"})
	second := newApp(t, pkg, map[string]string{"BG_COURIERS_DEFAULT": "speedy"})

	bgcouriers.From(first.Context()).Fake()
	if bgcouriers.From(first.Context()).DefaultName() != "econt" || bgcouriers.From(second.Context()).DefaultName() != "speedy" || bgcouriers.From(second.Context()).IsFaking() {
		t.Fatal("the applications share state")
	}
}

func TestInvalidSettingsStopStartup(t *testing.T) {
	for _, env := range []map[string]string{
		{"BG_COURIERS_DEFAULT": "pigeon"},
		{"BG_COURIERS_TIMEOUT": "0"},
		{"BG_COURIERS_RETRIES": "-1"},
		{"BG_COURIERS_CACHE_TTL": "-5"},
		{"BG_COURIERS_RETRIES": "many"},
	} {
		if _, err := framework.New(framework.Options{Config: laraveltest.Config(), Env: config.NewEnv(env), Packages: []framework.Package{bgcouriers.New()}}); err == nil {
			t.Errorf("%v must stop startup", env)
		}
	}
}

func TestTheCacheIsSkippedWithoutAnApplicationContext(t *testing.T) {
	cache := bgcouriers.LaravelCache("")
	if _, found, err := cache.Get(context.Background(), "key"); found || err == nil {
		t.Fatalf("got %v %v", found, err)
	}
	if err := cache.Put(context.Background(), "key", []byte("v"), 60); err == nil {
		t.Fatal("expected an error")
	}
	if err := bgcouriers.LaravelCache("redis").Forget(context.Background(), "key"); err == nil {
		t.Fatal("expected an error")
	}
}

func TestErrorsNeverShowTheAPIKeyFromTheURL(t *testing.T) {
	app := newApp(t, bgcouriers.New(), map[string]string{"EVROPAT_API_KEY": "very-secret-key", "BG_COURIERS_RETRY_SLEEP": "0"})
	httpclienttest.New(app).PreventStrayRequests().Respond("api.evropat.com/print*", httpclienttest.FailedConnection())

	courier, _ := bgcouriers.From(app.Context()).Courier("evropat")
	_, err := courier.Label(app.Context(), "9100000000", "")
	if !errors.Is(err, bg.ErrUnavailable) || strings.Contains(err.Error(), "very-secret-key") {
		t.Fatalf("got %v", err)
	}
}
