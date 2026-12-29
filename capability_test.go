package bgcouriers_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
)

// The capability tables in both READMEs must match what the couriers say they support.

var rows = map[string]bg.Capability{
	"Cities": bg.CapCities, "Streets": bg.CapStreets, "Offices": bg.CapOffices, "Lockers": bg.CapLockers,
	"Quote": bg.CapQuote, "Create shipment": bg.CapCreateShipment, "Label PDF": bg.CapLabel, "Tracking": bg.CapTracking,
	"Cancel": bg.CapCancel, "Pickup request": bg.CapPickup,
	"Населени места": bg.CapCities, "Улици": bg.CapStreets, "Офиси": bg.CapOffices, "Автомати": bg.CapLockers,
	"Цена": bg.CapQuote, "Създаване на пратка": bg.CapCreateShipment, "Етикет PDF": bg.CapLabel, "Проследяване": bg.CapTracking,
	"Анулиране": bg.CapCancel, "Заявка за куриер": bg.CapPickup,
}

func TestTheReadmeTablesMatchTheCapabilities(t *testing.T) {
	for _, file := range []string{"README.md", "README.bg.md"} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		checked := map[bg.Capability]bool{}
		for line := range strings.Lines(string(data)) {
			cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
			if len(cells) != len(names)+1 {
				continue
			}
			capability, ok := rows[strings.TrimSpace(cells[0])]
			if !ok {
				continue
			}
			checked[capability] = true
			for i, name := range names {
				want := newCourier(name, "http://127.0.0.1:1", 0).Supports(capability)
				cell := strings.TrimSpace(cells[i+1])
				got := cell == "yes" || cell == "да"
				if got != want {
					t.Errorf("%s: %s says %q for %s, the courier says %v", file, name, cell, capability, want)
				}
			}
		}
		if len(checked) != len(bg.AllCapabilities()) {
			t.Errorf("%s: the table has %d of %d operations", file, len(checked), len(bg.AllCapabilities()))
		}
	}
}

func TestUnsupportedOperationsSayWhy(t *testing.T) {
	for _, name := range names {
		c := newCourier(name, "http://127.0.0.1:1", 0)
		for _, capability := range bg.AllCapabilities() {
			if c.Supports(capability) {
				continue
			}
			if err := call(c, capability); err == nil || !strings.Contains(err.Error(), "Check Supports first") {
				t.Errorf("%s %s: got %v", name, capability, err)
			}
		}
	}
}

func call(c bg.Courier, capability bg.Capability) error {
	ctx := context.Background()
	var err error
	switch capability {
	case bg.CapCities:
		_, err = c.Cities(ctx, "Русе", 5)
	case bg.CapStreets:
		_, err = c.Streets(ctx, "1", "", 5)
	case bg.CapOffices:
		_, err = c.Offices(ctx, "")
	case bg.CapLockers:
		_, err = c.Lockers(ctx, "")
	case bg.CapQuote:
		_, err = c.Quote(ctx, request(bg.Parcel{WeightKg: 1}))
	case bg.CapPickup:
		_, err = c.RequestPickup(ctx, bg.PickupRequest{})
	default:
		return errors.New("every courier supports " + string(capability))
	}

	return err
}
