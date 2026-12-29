package bgcouriers_test

import (
	"context"
	"errors"
	"fmt"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/econt"
	"github.com/mgknetcom/laravel-bg-couriers-go/fake"
)

// A shipment from an office to an office, with cash on delivery. The same code works with every
// courier; Supports tells what a courier can do.
func Example() {
	ctx := context.Background()
	// Outside Laravel Go: econt.New(econt.Config{Username: "...", Password: "..."}).
	var courier bg.Courier = fake.New().WithQuote(421).As(econt.Name)

	request := bg.ShipmentRequest{
		Sender:   bg.AtOffice("Shop Ltd", "0888123456", "1127"),
		Receiver: bg.AtOffice("Ivan Petrov", "0888654321", "9035"),
		Parcels:  []bg.Parcel{{WeightKg: 1.5}},
		CODCents: 2550,
	}
	quote, err := courier.Quote(ctx, request)
	if err != nil {
		panic(err)
	}
	shipment, err := courier.CreateShipment(ctx, request)
	if err != nil {
		panic(err)
	}
	label, _ := courier.Label(ctx, shipment.TrackingNumber, bg.A6)

	fmt.Println(bg.FormatCents(quote.Total.Cents), quote.Total.Currency)
	fmt.Println(shipment.Courier, shipment.TrackingNumber, label.IsPDF())
	// Output:
	// 4.21 EUR
	// econt FAKE00000001 true
}

// Errors say what went wrong with errors.Is and carry the details in *bgcouriers.Error.
func ExampleError() {
	err := error(bg.NewError("speedy", bg.ErrValidation, "Invalid phone 0888123456"))

	var e *bg.Error
	if errors.Is(err, bg.ErrValidation) && errors.As(err, &e) {
		fmt.Println(e.Courier, e.Message)
	}
	// Output: speedy Invalid phone ***456
}

// A write that failed without a clear answer may have been done: check before sending it again.
func ExampleWithoutRetries() {
	ctx := bg.WithoutRetries(context.Background())

	fmt.Println(bg.IsWrite(ctx))
	// Output: true
}

func ExampleCentsFromDecimal() {
	cents, _ := bg.CentsFromDecimal("12.345")

	fmt.Println(cents, bg.FormatCents(cents))
	// Output: 1235 12.35
}
