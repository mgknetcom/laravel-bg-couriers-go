package bgcouriers

import "slices"

// Capability is an operation a courier can do. Check it with Courier.Supports.
type Capability string

// The operations of the Courier interface.
const (
	CapCities         Capability = "cities"
	CapStreets        Capability = "streets"
	CapOffices        Capability = "offices"
	CapLockers        Capability = "lockers"
	CapQuote          Capability = "quote"
	CapCreateShipment Capability = "create_shipment"
	CapLabel          Capability = "label"
	CapTracking       Capability = "tracking"
	CapCancel         Capability = "cancel"
	CapPickup         Capability = "pickup"
)

// AllCapabilities lists every capability in a fixed order.
func AllCapabilities() []Capability {
	return []Capability{CapCities, CapStreets, CapOffices, CapLockers, CapQuote, CapCreateShipment, CapLabel, CapTracking, CapCancel, CapPickup}
}

// Destination is where a courier can deliver.
type Destination string

// The destinations.
const (
	ToOffice  Destination = "office"
	ToAddress Destination = "address"
	ToLocker  Destination = "locker"
)

// OfficeType tells staffed offices from automated lockers.
type OfficeType string

// The office types. The zero value is treated as OfficeTypeOffice.
const (
	// OfficeTypeOffice is a staffed office or partner point (PUDO).
	OfficeTypeOffice OfficeType = "office"
	// OfficeTypeLocker is an automated parcel locker (Econtomat, Speedy APT, BOX NOW, easybox, EXOBOX).
	OfficeTypeLocker OfficeType = "locker"
)

// PaperSize is a label paper size. Couriers that print one fixed size ignore it.
// The zero value means the courier's configured default.
type PaperSize string

// The paper sizes.
const (
	A4 PaperSize = "A4"
	A6 PaperSize = "A6"
)

// Payer says who pays for the delivery. The zero value is PayerReceiver.
type Payer string

// The payers.
const (
	PayerSender   Payer = "sender"
	PayerReceiver Payer = "receiver"
)

// StreetType tells streets from quarters.
type StreetType string

// The street types. The zero value is treated as StreetTypeStreet.
const (
	StreetTypeStreet  StreetType = "street"
	StreetTypeQuarter StreetType = "quarter"
)

// TrackingStatus is a normalised tracking status. The courier's own code stays in
// TrackingEvent.Code.
type TrackingStatus string

// The tracking statuses.
const (
	StatusCreated        TrackingStatus = "created"
	StatusInTransit      TrackingStatus = "in_transit"
	StatusAtOffice       TrackingStatus = "at_office"
	StatusOutForDelivery TrackingStatus = "out_for_delivery"
	StatusDelivered      TrackingStatus = "delivered"
	StatusFailedAttempt  TrackingStatus = "failed_attempt"
	StatusRefused        TrackingStatus = "refused"
	StatusReturned       TrackingStatus = "returned"
	StatusCancelled      TrackingStatus = "cancelled"
	StatusUnknown        TrackingStatus = "unknown"
)

// AllStatuses lists every tracking status.
func AllStatuses() []TrackingStatus {
	return []TrackingStatus{
		StatusCreated, StatusInTransit, StatusAtOffice, StatusOutForDelivery, StatusDelivered,
		StatusFailedAttempt, StatusRefused, StatusReturned, StatusCancelled, StatusUnknown,
	}
}

// Final reports whether tracking ends with this status: delivered, returned or cancelled.
// A refused shipment is still on its way back to the sender.
func (s TrackingStatus) Final() bool {
	return slices.Contains([]TrackingStatus{StatusDelivered, StatusReturned, StatusCancelled}, s)
}
