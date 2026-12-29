# Laravel BG Couriers за Laravel Go (бета)

[English](README.md) | **Български**

[![Go Reference](https://pkg.go.dev/badge/github.com/mgknetcom/laravel-bg-couriers-go.svg)](https://pkg.go.dev/github.com/mgknetcom/laravel-bg-couriers-go)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
![Статус: бета](https://img.shields.io/badge/status-beta-orange.svg)

> Пакетът е в бета. API-то може да се промени преди 1.0.

Един API за българските куриери в [Laravel Go](https://github.com/laravel/go-framework): търсене на
населени места, улици, офиси и автомати, цена, създаване на пратка, етикет, проследяване, анулиране и
заявка за куриер, с един и същ код за всеки куриер.

Това е Go версията на [mgknetcom/laravel-bg-couriers](https://github.com/mgknetcom/laravel-bg-couriers)
за Laravel (PHP): същите куриери, същите променливи на средата, същите правила за повторни опити и грешки.

## Инсталиране

Нужни са Go 1.27 и Laravel Go v0.7 или по-нов.

```bash
go get github.com/mgknetcom/laravel-bg-couriers-go
```

Регистрирайте пакета:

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

## Минимални настройки

```dotenv
BG_COURIERS_DEFAULT=econt
ECONT_SANDBOX=true
ECONT_USERNAME=your-user
ECONT_PASSWORD=your-password
```

Всеки куриер има свои ключове, вижте [Инсталиране и настройки](docs/installation-and-setup.md)
(документацията е на английски).

## Използване

```go
import bg "github.com/mgknetcom/laravel-bg-couriers-go"

route.Post("/ship", func(r *web.Request) *web.Response {
	econt, err := bgcouriers.From(r).Courier("econt")
	if err != nil {
		return web.Fail(err)
	}
	request := bg.ShipmentRequest{
		Sender:   bg.AtOffice("Shop Ltd", "0888123456", "1127"),
		Receiver: bg.AtOffice("Иван Петров", "0888654321", "9035"),
		Parcels:  []bg.Parcel{{WeightKg: 1.5}},
		CODCents: 2550, // наложен платеж 25.50 EUR
	}
	quote, err := econt.Quote(r, request) // Total, плюс Delivery, CODFee, InsuranceFee, VAT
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

Презареждане на списъците с офиси в кеша, например от планировчика:

```bash
go run . bg-couriers:sync            # всички настроени куриери
go run . bg-couriers:sync econt speedy
```

## Куриери

| Операция | Еконт | Спиди | BOX NOW | Sameday | Експрес Уан | Европът |
|---|:-:|:-:|:-:|:-:|:-:|:-:|
| Населени места | да | да | не | да | да | да |
| Улици | да | да | не | не | да | да |
| Офиси | да | да | не | да | да | да |
| Автомати | да | да | да | да | да | не |
| Цена | да | да | не | да | да | да |
| Разбивка на цената | доставка, такси | доставка, такси, ДДС | не | не | доставка, застраховка, ДДС | доставка, такси |
| Създаване на пратка | да | да | да | да | да | да |
| Етикет PDF | да | да | да | да | да | да |
| Проследяване | да | да | да | да | да | да |
| Анулиране | да | да | да | да | да | да |
| Заявка за куриер | да | да | не | със самата пратка | да | да |

Спиди покрива и DPD България и Рапидо. Бележки за всеки куриер има в [Couriers](docs/couriers.md).

## Без Laravel Go

Куриерите не зависят от рамката. Всеки е отделен пакет със собствен `Config`:

```go
import "github.com/mgknetcom/laravel-bg-couriers-go/speedy"

courier := speedy.New(speedy.Config{Username: "...", Password: "..."})
offices, err := courier.Offices(ctx, "")
```

Без Laravel Go списъците се пазят в паметта; подайте `bg.WithCache(...)` за собствен кеш и
`bg.WithHTTPClient(...)` за собствен HTTP клиент.

## Проверки

Проверките вървят локално, не в GitHub Actions. Нужен е само Docker:

```bash
make check   # gofmt, go vet, staticcheck, тестове с -race, govulncheck
make hooks   # make check преди всеки git push
```

## Сигурност

Съобщавайте за проблеми със сигурността поверително, вижте [SECURITY.md](SECURITY.md).

## Лиценз

MIT. Вижте [LICENSE](LICENSE).
