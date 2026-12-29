---
title: Installation and setup
weight: 2
---

Requires Go 1.27 and Laravel Go v0.7 or newer.

```bash
go get github.com/mgknetcom/laravel-bg-couriers-go
```

Register the package with the application:

```go
import (
	bgcouriers "github.com/mgknetcom/laravel-bg-couriers-go/laravel"
	"go.laravel.com"
)

app, err := laravel.New(laravel.Options{
	Packages: []laravel.Package{bgcouriers.New()},
})
```

`Register` reads the environment, then runs the callbacks given to `New`, so code wins over the
environment:

```go
bgcouriers.New(func(cfg *bgcouriers.Config) {
	cfg.Default = "speedy"
	cfg.Speedy.ServiceID = 412
	cfg.CacheStore = "redis"
})
```

`Register` never contacts a courier. Invalid settings (an unknown default courier, a negative
timeout, a number that is not a number) stop the startup with an error.

## Shared settings

| Variable | Default | Meaning |
|---|---|---|
| `BG_COURIERS_DEFAULT` | `econt` | the courier of `Manager.Default()` |
| `BG_COURIERS_TIMEOUT` | `20` | seconds for one request |
| `BG_COURIERS_LIST_TIMEOUT` | `120` | seconds for whole-country lists |
| `BG_COURIERS_CONNECT_TIMEOUT` | `5` | seconds to open a connection |
| `BG_COURIERS_RETRIES` | `2` | retries of a read after a connection error or a 5xx answer |
| `BG_COURIERS_RETRY_SLEEP` | `300` | milliseconds between retries |
| `BG_COURIERS_CACHE` | `true` | keep cities, offices and lockers in the cache |
| `BG_COURIERS_CACHE_STORE` | default store | the Laravel Go cache store |
| `BG_COURIERS_CACHE_TTL` | `86400` | seconds the lists stay cached |

Login tokens (BOX NOW, Sameday, Express One) are always cached until they expire.

## Couriers

Only the couriers you use need settings. A courier without its credentials fails at its first call
with `bgcouriers.ErrMissingConfig`, and `bg-couriers:sync` skips it.

```dotenv
# Econt (demo by default)
ECONT_SANDBOX=true
ECONT_USERNAME=
ECONT_PASSWORD=
ECONT_SENDER_PAYMENT_METHOD=cash   # or "credit" with a contract
ECONT_CD_AGREEMENT=                # your cash on delivery pay-out agreement, if any

# Speedy (also DPD Bulgaria and Rapido)
SPEEDY_USERNAME=
SPEEDY_PASSWORD=
SPEEDY_CLIENT_SYSTEM_ID=
SPEEDY_CLIENT_ID=                  # your contract client as sender
SPEEDY_LANGUAGE=BG
SPEEDY_BASE_URL=https://api.speedy.bg/v1
SPEEDY_SERVICE_ID=505
SPEEDY_PAPER_SIZE=A6

# BOX NOW (stage by default)
BOXNOW_SANDBOX=true
BOXNOW_CLIENT_ID=
BOXNOW_CLIENT_SECRET=
BOXNOW_SANDBOX_URL=https://api-stage.boxnow.bg
BOXNOW_LIVE_URL=https://api-production.boxnow.bg
BOXNOW_ORIGIN_LOCATION_ID=         # your warehouse or a locker
BOXNOW_PARTNER_ID=

# Sameday (demo by default)
SAMEDAY_SANDBOX=true
SAMEDAY_USERNAME=
SAMEDAY_PASSWORD=
SAMEDAY_PICKUP_POINT_ID=
SAMEDAY_CONTACT_PERSON_ID=
SAMEDAY_SERVICE_ID=                # door delivery
SAMEDAY_LOCKER_SERVICE_ID=         # easybox
SAMEDAY_PUDO_SERVICE_ID=           # PUDO points
SAMEDAY_PAPER_SIZE=A6

# Express One
EXPRESSONE_USERNAME=
EXPRESSONE_PASSWORD=
EXPRESSONE_BASE_URL=https://system.expressone.bg/api/web/1
EXPRESSONE_SENDER_OBJECT_ID=
EXPRESSONE_PAPER_SIZE=             # A4, A6 or empty for your account setting

# Evropat
EVROPAT_API_KEY=
EVROPAT_BASE_URL=https://api.evropat.com
EVROPAT_CLIENT_NUMBER=             # contract number: invoice prices
EVROPAT_SENDER_FILE_ID=
EVROPAT_SENDER_DESTINATION_ID=
EVROPAT_PAPER_SIZE=A4
```

How to get test access for each courier is in [Couriers](couriers.md).

## Replacing parts

| Field of `Config` | Use |
|---|---|
| `HTTPClient` | your own `*http.Client` instead of the application HTTP client |
| `Cache` | your own `bgcouriers.Cache`, for example `bgcouriers.NewMemoryCache()` |
| `Couriers` | add a courier, or replace one, under a name |

## Keeping the lists fresh

The office lists are loaded at the first lookup and kept for `BG_COURIERS_CACHE_TTL`. To load them
ahead, run the command from the scheduler or a deploy step:

```bash
go run . bg-couriers:sync                # every configured courier, skips the others
go run . bg-couriers:sync econt speedy   # only these; a missing setting is an error
```

It prints lines such as `econt: 6 cities, 4 offices, 1 lockers` and exits with status 1 when a
courier failed.
