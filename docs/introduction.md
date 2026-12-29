---
title: Introduction
weight: 1
---

This package gives a [Laravel Go](https://github.com/laravel/go-framework) application one API for
the Bulgarian couriers: Econt, Speedy (also DPD Bulgaria and Rapido), BOX NOW, Sameday, Express One
and Evropat. It is the Go version of the Laravel (PHP) package
[mgknetcom/laravel-bg-couriers](https://github.com/mgknetcom/laravel-bg-couriers).

```go
courier, err := bgcouriers.From(r).Courier("speedy")
lockers, err := courier.Lockers(r, "")
quote, err := courier.Quote(r, request)
shipment, err := courier.CreateShipment(r, request)
```

## How it is built

| Laravel (PHP) | Laravel Go |
|---|---|
| `BgCouriersServiceProvider` and `config/bg-couriers.php` | `laravel.New()`, a package with `Register`; the same environment variables |
| `BgCouriers` facade and `BgCouriersManager` | `laravel.From(ctx)` returns the `*laravel.Manager` service |
| `Courier` contract and drivers | `bgcouriers.Courier` interface, one package per courier (`econt`, `speedy`, ...) |
| Laravel cache for office lists and tokens | the application cache (`go.laravel.com/cache`), store from `BG_COURIERS_CACHE_STORE` |
| `Http` client | the application HTTP client (`go.laravel.com/httpclient`), so `httpclienttest` fakes work |
| `php artisan bg-couriers:sync` | `bg-couriers:sync`, the same command |
| `BgCouriers::fake()` | `Manager.Fake()` and the `fake` package |
| Exceptions (`ValidationFailed`, ...) | `*bgcouriers.Error` with `errors.Is(err, bgcouriers.ErrValidation)` and so on |
| DTOs with money in cents | structs with money in cents (`bgcouriers.Money{Cents, Currency}`) |

The courier packages do not import the framework, so they also work in any Go program.

## Rules every courier follows

- Reads are retried after a connection error or a 5xx answer. Writes (create, cancel, pickup) are
  sent once; when their answer is unclear the error has `OutcomeUnknown` set, so check before you
  send them again.
- Errors never hold full phone numbers, email addresses, passwords, tokens or API keys, and never
  wrap the HTTP error (whose text holds the URL).
- Money is in integer cents. The currency is EUR unless the courier says otherwise.
- The raw answer of the courier is kept in `Raw` on every result.
