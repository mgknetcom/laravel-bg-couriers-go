package fake_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/fake"
	"github.com/mgknetcom/laravel-bg-couriers-go/internal/testkit"
)

func TestFakesACourierWithoutHTTP(t *testing.T) {
	ctx := context.Background()
	f := fake.New().WithQuote(650).WithOffices(
		bg.Office{Courier: "econt", ID: "1127", Type: bg.OfficeTypeOffice, Name: "Office", CityID: "41"},
		bg.Office{Courier: "econt", ID: "L1", Type: bg.OfficeTypeLocker, Name: "Locker", CityID: "41"},
	)
	econt := f.As("econt")

	shipment, err := econt.CreateShipment(ctx, testkit.OfficeToOffice("9035", "1127"))
	if err != nil {
		t.Fatal(err)
	}
	quote, _ := econt.Quote(ctx, testkit.OfficeToOffice("9035", "1127"))
	offices, _ := econt.Offices(ctx, "41")
	lockers, _ := econt.Lockers(ctx, "")
	events, _ := econt.Track(ctx, shipment.TrackingNumber)
	label, _ := econt.Label(ctx, shipment.TrackingNumber, "")
	if quote.Total.Cents != 650 || len(offices) != 1 || len(lockers) != 1 || shipment.Courier != "econt" || shipment.TrackingNumber != "FAKE00000001" ||
		len(events) != 1 || events[0].Status != bg.StatusCreated || !label.IsPDF() {
		t.Fatalf("unexpected %+v %+v %+v", quote, shipment, events)
	}
	if err := econt.Cancel(ctx, shipment.TrackingNumber); err != nil {
		t.Fatal(err)
	}

	f.AssertShipmentCreated(t, func(r bg.ShipmentRequest, courier string) bool { return courier == "econt" && r.CODCents == 2550 })
	f.AssertCancelled(t, shipment.TrackingNumber)
	if len(f.Shipments()) != 1 {
		t.Fatal("expected one shipment")
	}
}

func TestCanFailAndDropCapabilities(t *testing.T) {
	ctx := context.Background()
	f := fake.New().WithCapabilities(bg.CapLockers)
	boxnow := f.As("boxnow")

	if _, err := boxnow.Quote(ctx, testkit.OfficeToOffice("1", "2")); !errors.Is(err, bg.ErrUnsupported) {
		t.Fatalf("got %v", err)
	}
	down := bg.NewError("boxnow", bg.ErrUnavailable, "down")
	f.FailNextWith(down)
	if _, err := boxnow.Lockers(ctx, ""); !errors.Is(err, bg.ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
	if lockers, err := boxnow.Lockers(ctx, ""); err != nil || len(lockers) != 0 {
		t.Fatalf("got %v %v", lockers, err)
	}
	f.AssertNothingCreated(t)
}

func TestFakesStreetsPickupsAndLimits(t *testing.T) {
	ctx := context.Background()
	f := fake.New().WithStreets(bg.Street{Courier: "fake", ID: "1", Name: "ул. Борисова", CityID: "35"}).WithLimits(bg.Limits{MaxWeightKg: 10})
	c := f.As("econt")

	streets, _ := c.Streets(ctx, "35", "бор", 20)
	labels, _ := c.Labels(ctx, []string{"A", "B"}, "")
	if len(streets) != 1 || c.Limits().MaxWeightKg != 10 || !c.Supports(bg.CapPickup) || len(labels) != 2 {
		t.Fatalf("unexpected %v %v", streets, labels)
	}
	pickup, err := c.RequestPickup(ctx, bg.PickupRequest{Date: time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC), TrackingNumbers: []string{"A"}})
	if err != nil || pickup.ID != "PICKUP000001" || pickup.From != "2027-01-05 09:00:00" {
		t.Fatalf("got %+v %v", pickup, err)
	}
	f.AssertPickupRequested(t, func(r bg.PickupRequest, courier string) bool {
		return courier == "econt" && r.TrackingNumbers[0] == "A"
	})
}

func TestSearchesCitiesByNameOrPostCodeAndAnswersAsFake(t *testing.T) {
	f := fake.New().WithCities(bg.City{ID: "35", Name: "Русе", PostCode: "7000"}, bg.City{ID: "41", Name: "София", PostCode: "1000"})

	byName, _ := f.Cities(context.Background(), "рус", 20)
	byCode, _ := f.Cities(context.Background(), "1000", 20)
	if f.Name() != "fake" || len(byName) != 1 || byCode[0].ID != "41" {
		t.Fatalf("got %v %v", byName, byCode)
	}
}

func TestIsSafeForConcurrentUse(t *testing.T) {
	f := fake.New()
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { _, _ = f.As("speedy").CreateShipment(context.Background(), testkit.OfficeToOffice("1", "2")) })
	}
	wg.Wait()
	f.AssertShipmentCreatedTimes(t, 20, nil)
}

func TestReportsFailedAssertions(t *testing.T) {
	f := fake.New()
	rec := &recorder{TB: t}
	f.AssertShipmentCreated(rec, nil)
	f.AssertCancelled(rec, "X")
	f.AssertPickupRequested(rec, nil)
	if rec.errors != 3 {
		t.Fatalf("expected 3 failed assertions, got %d", rec.errors)
	}
}

type recorder struct {
	testing.TB
	errors int
}

func (r *recorder) Errorf(string, ...any) { r.errors++ }
func (r *recorder) Helper()               {}
