---
title: Usage
weight: 3
---

Get the manager from a request, job or command context, then a courier by name:

```go
import (
	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	bgcouriers "github.com/mgknetcom/laravel-bg-couriers-go/laravel"
)

manager := bgcouriers.From(r)
econt, err := manager.Courier("econt")  // "" or manager.Default() for BG_COURIERS_DEFAULT
names := manager.Names()                 // econt, speedy, boxnow, sameday, expressone, evropat, fake
```

Pass the same context to the courier calls: it carries the application (for the cache and the
HTTP client) and its deadline and cancellation stop the request.

## What a courier can do

```go
if courier.Supports(bg.CapLockers) {
	lockers, err := courier.Lockers(r, "")
}
limits := courier.Limits() // destinations, max weight, max size, pickup with the shipment, flat price
```

An operation a courier does not have fails with `bg.ErrUnsupported` and says why.

## Places

```go
cities, err := courier.Cities(r, "Русе", 20)     // by name, or by post code for digits
streets, err := courier.Streets(r, cities[0].ID, "Борисова", 20)
offices, err := courier.Offices(r, cities[0].ID) // "" for the whole country
lockers, err := courier.Lockers(r, cities[0].ID)
```

`Office.Type` is `office` or `locker`; `WorkingHours` maps `mon` to `sun` to `"09:00-18:00"`.

## Shipments

```go
request := bg.ShipmentRequest{
	Sender:   bg.AtOffice("Shop Ltd", "0888123456", "1127"),
	Receiver: bg.AtAddress("Ivan Petrov", "0888654321", bg.Address{
		CityName: "Русе", PostCode: "7000", CityID: "35",
		Street: "ул. Борисова", StreetNo: "10", Block: "5", Entrance: "А", Floor: "3", Apartment: "12",
	}),
	Parcels:            []bg.Parcel{{WeightKg: 1.5, WidthCm: 30, HeightCm: 20, LengthCm: 10}},
	Contents:           "Books",
	CODCents:           2550, // cash on delivery
	DeclaredValueCents: 2550,
	Payer:              bg.PayerSender, // the receiver pays by default
	Reference:          "ORDER-1",
	Options:            map[string]any{"shipmentType": "document"}, // merged into the courier payload
}
```

`bg.AtLocker` sends to a locker. A request is checked before it is sent: no parcels, a weight that
is not positive or a party without a name and phone fail with `bg.ErrInvalidRequest`.

```go
quote, err := courier.Quote(r, request)
shipment, err := courier.CreateShipment(r, request) // TrackingNumber, ParcelIDs, Price, LabelURL
label, err := courier.Label(r, shipment.TrackingNumber, bg.A6)  // PDF bytes
labels, err := courier.Labels(r, []string{"1", "2"}, bg.A4)     // one PDF for many when the courier can
events, err := courier.Track(r, shipment.TrackingNumber)        // oldest first
err = courier.Cancel(r, shipment.TrackingNumber)
pickup, err := courier.RequestPickup(r, bg.PickupRequest{
	Date: time.Now().AddDate(0, 0, 1), ReadyFrom: "13:00", ReadyUntil: "17:00",
	TrackingNumbers: []string{shipment.TrackingNumber},
})
```

`TrackingEvent.Status` is one of `created`, `in_transit`, `out_for_delivery`, `at_office`,
`delivered`, `failed_attempt`, `refused`, `returned`, `cancelled` and `unknown`; `Code` keeps the
courier's own code. `Status.Final()` is true for delivered, returned and cancelled.

## Price breakdown

`Quote.Total` is what the courier will charge. When the courier says more, these are set:

| Field | Meaning |
|---|---|
| `Delivery` | the delivery service |
| `CODFee` | the cash on delivery fee |
| `InsuranceFee` | the declared value fee |
| `VAT` | the VAT in the total |

Each line has `Amount` and, when the courier says it, `VATPercent`; `WithVAT()` adds the VAT. Which
courier fills what is in the table of the README and in [Couriers](couriers.md).

## Errors

```go
shipment, err := courier.CreateShipment(r, request)
switch {
case errors.Is(err, bg.ErrValidation):     // the courier refused the data
case errors.Is(err, bg.ErrAuthentication): // wrong credentials
case errors.Is(err, bg.ErrUnavailable):    // network, timeout, 5xx or an answer that is not JSON
case errors.Is(err, bg.ErrMissingConfig):  // a setting is missing
case errors.Is(err, bg.ErrUnsupported):    // the courier cannot do this
}

var e *bg.Error
if errors.As(err, &e) {
	e.Courier        // "econt"
	e.Message        // phone numbers and email addresses are hidden
	e.Status         // the HTTP status, when there was one
	e.Code           // the courier's error code
	e.Fields         // []bg.FieldError{Field, Message}
	e.OutcomeUnknown // a write may have been done: check before sending it again
}
```

## Raw calls

Every courier has a raw method for the API calls this package does not wrap. It adds the
credentials and maps the errors:

```go
c, _ := manager.Courier("econt")
countries, err := c.(*econt.Courier).Call(ctx, "Nomenclatures/NomenclaturesService.getCountries.json", nil)
```

| Courier | Raw method |
|---|---|
| Econt | `(*econt.Courier).Call(ctx, method, payload)` |
| Speedy | `(*speedy.Courier).Call(ctx, path, payload)` |
| BOX NOW | `(*boxnow.Courier).Get(ctx, path, query)` and `Post(ctx, path, payload)` |
| Sameday | `(*sameday.Courier).Get(ctx, path, query)` and `Post(ctx, path, form)` |
| Express One | `(*expressone.Courier).Post(ctx, method, payload)` |
| Evropat | `(*evropat.Courier).Call(ctx, method, payload)` |

Wrap the context with `bg.WithoutRetries(ctx)` for calls that change data, so they are sent once.
