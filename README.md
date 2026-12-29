# Laravel BG Couriers for Laravel Go (beta)

**English** | [Български](README.bg.md)

[![Go Reference](https://pkg.go.dev/badge/github.com/mgknetcom/laravel-bg-couriers-go.svg)](https://pkg.go.dev/github.com/mgknetcom/laravel-bg-couriers-go)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
![Status: beta](https://img.shields.io/badge/status-beta-orange.svg)

> This package is in beta. The API may still change before 1.0.

One API for the Bulgarian couriers in [Laravel Go](https://github.com/laravel/go-framework): search
cities, streets, offices and lockers, get a price, create a shipment, download the label, track it,
cancel it and book a pickup, with the same code for every courier.

It is the Go version of [mgknetcom/laravel-bg-couriers](https://github.com/mgknetcom/laravel-bg-couriers)
for Laravel (PHP): same couriers, same environment variables, same rules for retries and errors.

## Install

Requires Go 1.27 and Laravel Go v0.7 or newer.

```bash
go get github.com/mgknetcom/laravel-bg-couriers-go
```

Register the package:

```go
import (
	bgcouriers "github.com/mgknetcom/laravel-bg-couriers-go/laravel"
	"go.laravel.com"
)

app, err := laravel.New(laravel.Options{
	Packages: []laravel.Package{bgcouriers.New()},
	// ...
})
```

## Minimal config

```dotenv
BG_COURIERS_DEFAULT=econt
ECONT_SANDBOX=true
ECONT_USERNAME=your-user
ECONT_PASSWORD=your-password
```

Every courier has its own keys, see [Installation and setup](docs/installation-and-setup.md).

## Usage

```go
import bg "github.com/mgknetcom/laravel-bg-couriers-go"

route.Post("/ship", func(r *web.Request) *web.Response {
	econt, err := bgcouriers.From(r).Courier("econt")
	if err != nil {
		return web.Fail(err)
	}
	request := bg.ShipmentRequest{
		Sender:   bg.AtOffice("Shop Ltd", "0888123456", "1127"),
		Receiver: bg.AtOffice("Ivan Petrov", "0888654321", "9035"),
		Parcels:  []bg.Parcel{{WeightKg: 1.5}},
		CODCents: 2550,
	}
	quote, err := econt.Quote(r, request) // Total, plus Delivery, CODFee, InsuranceFee, VAT
	if err != nil {
		return web.Fail(err)
	}
	shipment, err := econt.CreateShipment(r, request)
	if err != nil {
		return web.Fail(err)
	}
	label, err := econt.Label(r, shipment.TrackingNumber, bg.A6)
	// ...
})
```

Reload the office lists into the cache, for example from the scheduler:

```bash
go run . bg-couriers:sync            # every configured courier
go run . bg-couriers:sync econt speedy
```

## Couriers

| Operation | Econt | Speedy | BOX NOW | Sameday | Express One | Evropat |
|---|:-:|:-:|:-:|:-:|:-:|:-:|
| Cities | yes | yes | no | yes | yes | yes |
| Streets | yes | yes | no | no | yes | yes |
| Offices | yes | yes | no | yes | yes | yes |
| Lockers | yes | yes | yes | yes | yes | no |
| Quote | yes | yes | no | yes | yes | yes |
| Price breakdown | delivery, fees | delivery, fees, VAT | no | no | delivery, insurance, VAT | delivery, fees |
| Create shipment | yes | yes | yes | yes | yes | yes |
| Label PDF | yes | yes | yes | yes | yes | yes |
| Tracking | yes | yes | yes | yes | yes | yes |
| Cancel | yes | yes | yes | yes | yes | yes |
| Pickup request | yes | yes | no | with the shipment | yes | yes |

Speedy also covers DPD Bulgaria and Rapido. Notes for every courier are in
[Couriers](docs/couriers.md).

## Without Laravel Go

The couriers do not need the framework. Each one is a package with its own `Config`:

```go
import "github.com/mgknetcom/laravel-bg-couriers-go/speedy"

courier := speedy.New(speedy.Config{Username: "...", Password: "..."})
offices, err := courier.Offices(ctx, "")
```

Without Laravel Go the lists are kept in memory; pass `bg.WithCache(...)` for your own cache and
`bg.WithHTTPClient(...)` for your own HTTP client.

## Documentation

- [Introduction](docs/introduction.md)
- [Installation and setup](docs/installation-and-setup.md)
- [Usage](docs/usage.md)
- [Couriers](docs/couriers.md)
- [Testing](docs/testing.md)
- [Contributing](docs/contributing.md)
- [Changelog](CHANGELOG.md)

## Security

Please report security issues privately, see [SECURITY.md](SECURITY.md).

## License

MIT. See [LICENSE](LICENSE).
