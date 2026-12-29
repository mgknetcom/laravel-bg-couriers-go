package core

import (
	"context"
	"slices"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
)

// Base answers every operation with ErrUnsupported. Couriers embed it and override what they
// can do.
type Base struct {
	Courier string
	Caps    []bg.Capability
}

func (b Base) Name() string                           { return b.Courier }
func (b Base) Capabilities() []bg.Capability          { return slices.Clone(b.Caps) }
func (b Base) Supports(capability bg.Capability) bool { return slices.Contains(b.Caps, capability) }
func (b Base) Limits() bg.Limits                      { return bg.DefaultLimits() }

func (b Base) Cities(context.Context, string, int) ([]bg.City, error) {
	return nil, bg.Unsupported(b.Courier, bg.CapCities, "")
}

func (b Base) Streets(context.Context, string, string, int) ([]bg.Street, error) {
	return nil, bg.Unsupported(b.Courier, bg.CapStreets, "")
}

func (b Base) Offices(context.Context, string) ([]bg.Office, error) {
	return nil, bg.Unsupported(b.Courier, bg.CapOffices, "")
}

func (b Base) Lockers(context.Context, string) ([]bg.Office, error) {
	return nil, bg.Unsupported(b.Courier, bg.CapLockers, "")
}

func (b Base) Quote(context.Context, bg.ShipmentRequest) (bg.Quote, error) {
	return bg.Quote{}, bg.Unsupported(b.Courier, bg.CapQuote, "")
}

func (b Base) CreateShipment(context.Context, bg.ShipmentRequest) (bg.Shipment, error) {
	return bg.Shipment{}, bg.Unsupported(b.Courier, bg.CapCreateShipment, "")
}

func (b Base) Label(context.Context, string, bg.PaperSize) (bg.Label, error) {
	return bg.Label{}, bg.Unsupported(b.Courier, bg.CapLabel, "")
}

func (b Base) Labels(context.Context, []string, bg.PaperSize) ([]bg.Label, error) {
	return nil, bg.Unsupported(b.Courier, bg.CapLabel, "")
}

func (b Base) Track(context.Context, string) ([]bg.TrackingEvent, error) {
	return nil, bg.Unsupported(b.Courier, bg.CapTracking, "")
}

func (b Base) Cancel(context.Context, string) error {
	return bg.Unsupported(b.Courier, bg.CapCancel, "")
}

func (b Base) RequestPickup(context.Context, bg.PickupRequest) (bg.Pickup, error) {
	return bg.Pickup{}, bg.Unsupported(b.Courier, bg.CapPickup, "")
}

// Secret shows whether a credential is set without showing it, for String methods of configs.
func Secret(value string) string {
	if value == "" {
		return `""`
	}

	return "[secret]"
}

// String names the courier without its settings, so printing a courier never shows a secret.
func (b Base) String() string { return b.Courier + " courier" }

// GoString is String, for %#v.
func (b Base) GoString() string { return b.String() }
