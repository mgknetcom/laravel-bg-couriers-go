---
title: Testing
weight: 5
---

## Fake every courier

In application tests, `Manager.Fake()` makes every courier name answer with one in-memory fake. No
HTTP is sent, and the fake belongs to that test's application only.

```go
func TestCheckoutCreatesAShipment(t *testing.T) {
	app := laraveltest.New(t, options)
	fake := bgcouriers.From(app.Context()).Fake().
		WithQuote(650).
		WithOffices(bg.Office{ID: "1127", Type: bg.OfficeTypeOffice, Name: "Русе Център", CityID: "35"})

	app.Post("/checkout", form).AssertOK()

	fake.AssertShipmentCreated(t, func(r bg.ShipmentRequest, courier string) bool {
		return courier == "econt" && r.CODCents == 2550
	})
	fake.AssertCancelled(t, "FAKE00000001")
}
```

| Method | Use |
|---|---|
| `WithCities`, `WithStreets`, `WithOffices`, `WithTracking`, `WithLimits` | set the answers |
| `WithQuote(cents)` | the price of quotes and created shipments (5.00 by default) |
| `WithCapabilities(...)` | drop operations; the rest fail with `ErrUnsupported` |
| `FailNextWith(err)` | the next call fails once |
| `Shipments()` | the created shipments (`FAKE00000001`, ...) |
| `AssertShipmentCreated`, `AssertShipmentCreatedTimes`, `AssertNothingCreated` | check shipments |
| `AssertCancelled`, `AssertPickupRequested`, `AssertPickupRequestedTimes` | check the rest |

Outside Laravel Go use the `fake` package directly: `fake.New().As("econt")` is a
`bgcouriers.Courier`.

## Fake the HTTP answers

The couriers send through the application HTTP client, so `httpclienttest` sees every request:

```go
http := httpclienttest.New(app).PreventStrayRequests().
	Respond("demo.econt.com/ee/services/*", httpclienttest.JSON(answer))
```

## The package's own tests

Every courier is tested with `httptest` servers and the fixtures in `testdata/` (taken from the
documentation of each courier and, for Econt, recorded from the public demo). No test reaches the
network. Run everything with Docker:

```bash
make check   # gofmt, go mod tidy, go vet, staticcheck, tests with -race, govulncheck
make test    # only the tests
```
