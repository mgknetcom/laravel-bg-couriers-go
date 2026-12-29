package bgcouriers

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Money is an amount in integer cents with its ISO 4217 currency, such as EUR.
type Money struct {
	Cents    int64  `json:"cents"`
	Currency string `json:"currency"`
}

// String formats the amount with two decimals, like "25.50 EUR".
func (m Money) String() string {
	return strings.TrimSpace(FormatCents(m.Cents) + " " + m.Currency)
}

// Address is a street address. CityID, StreetID and QuarterID are the courier's own ids, from
// Cities and Streets of the same courier; couriers with a street list deliver more reliably with
// them. Empty fields are left out.
type Address struct {
	CityName  string `json:"cityName"`
	PostCode  string `json:"postCode,omitempty"`
	Street    string `json:"street,omitempty"`
	StreetNo  string `json:"streetNo,omitempty"`
	Block     string `json:"block,omitempty"`
	Entrance  string `json:"entrance,omitempty"`
	Floor     string `json:"floor,omitempty"`
	Apartment string `json:"apartment,omitempty"`
	Note      string `json:"note,omitempty"`
	CityID    string `json:"cityId,omitempty"`
	StreetID  string `json:"streetId,omitempty"`
	Quarter   string `json:"quarter,omitempty"`
	QuarterID string `json:"quarterId,omitempty"`
	Region    string `json:"region,omitempty"`
	// CountryCode is the ISO 3166 alpha-2 code. Empty means BG.
	CountryCode string `json:"countryCode,omitempty"`
}

// Country returns the country code, BG when it is empty.
func (a Address) Country() string {
	if a.CountryCode == "" {
		return "BG"
	}

	return a.CountryCode
}

// Line is the whole address after the city, such as "Център ул. Борисова 10 бл. 5, вх. А".
func (a Address) Line() string {
	return join(" ", a.Quarter, a.Street, a.StreetNo, a.Details())
}

// Details joins block, entrance, floor, apartment and note, for couriers with one free text field.
func (a Address) Details() string {
	prefixed := func(prefix, value string) string {
		if strings.TrimSpace(value) == "" {
			return ""
		}

		return prefix + value
	}

	return join(", ", prefixed("бл. ", a.Block), prefixed("вх. ", a.Entrance), prefixed("ет. ", a.Floor), prefixed("ап. ", a.Apartment), a.Note)
}

// Validate checks that the address has a city name.
func (a Address) Validate() error {
	if strings.TrimSpace(a.CityName) == "" {
		return invalid("an address needs a city name")
	}

	return nil
}

func join(glue string, parts ...string) string {
	kept := slices.DeleteFunc(parts, func(part string) bool { return strings.TrimSpace(part) == "" })

	return strings.TrimSpace(strings.Join(kept, glue))
}

// Party is a sender or a receiver. Give either an Address (door delivery) or an OfficeID (an
// office or a locker of the same courier).
type Party struct {
	Name        string     `json:"name"`
	Phone       string     `json:"phone"`
	Email       string     `json:"email,omitempty"`
	Address     *Address   `json:"address,omitempty"`
	OfficeID    string     `json:"officeId,omitempty"`
	OfficeType  OfficeType `json:"officeType,omitempty"`
	CompanyName string     `json:"companyName,omitempty"`
}

// AtOffice is a party that hands in or collects the parcel at an office.
func AtOffice(name, phone, officeID string) Party {
	return Party{Name: name, Phone: phone, OfficeID: officeID, OfficeType: OfficeTypeOffice}
}

// AtLocker is a party that collects the parcel from a locker.
func AtLocker(name, phone, lockerID string) Party {
	return Party{Name: name, Phone: phone, OfficeID: lockerID, OfficeType: OfficeTypeLocker}
}

// AtAddress is a party at a door address.
func AtAddress(name, phone string, address Address) Party {
	return Party{Name: name, Phone: phone, Address: &address}
}

// ToOffice reports whether the party uses an office or a locker.
func (p Party) ToOffice() bool { return p.OfficeID != "" }

// ToLocker reports whether the party uses a locker.
func (p Party) ToLocker() bool { return p.ToOffice() && p.OfficeType == OfficeTypeLocker }

// Validate checks that the party has a name, a phone and a place.
func (p Party) Validate() error {
	if strings.TrimSpace(p.Name) == "" || strings.TrimSpace(p.Phone) == "" {
		return invalid("a party needs a name and a phone number")
	}
	if p.Address == nil && p.OfficeID == "" {
		return invalid("a party needs an address or an office id")
	}
	if p.Address != nil {
		return p.Address.Validate()
	}

	return nil
}

// Parcel is one physical package. Weight in kilograms, sizes in centimetres (0 means unknown).
type Parcel struct {
	WeightKg  float64 `json:"weightKg"`
	WidthCm   int     `json:"widthCm,omitempty"`
	HeightCm  int     `json:"heightCm,omitempty"`
	LengthCm  int     `json:"lengthCm,omitempty"`
	Reference string  `json:"reference,omitempty"`
}

// HasSize reports whether all three sides are known.
func (p Parcel) HasSize() bool { return p.WidthCm > 0 && p.HeightCm > 0 && p.LengthCm > 0 }

// Validate checks that the weight is a positive number and no side is negative.
func (p Parcel) Validate() error {
	if math.IsNaN(p.WeightKg) || math.IsInf(p.WeightKg, 0) || p.WeightKg <= 0 {
		return invalid("parcel weight must be greater than zero")
	}
	for side, cm := range map[string]int{"width": p.WidthCm, "height": p.HeightCm, "length": p.LengthCm} {
		if cm < 0 {
			return invalid("parcel " + side + " must be greater than zero")
		}
	}

	return nil
}

// ShipmentRequest is everything needed to quote or create a shipment. Money is in cents of
// Currency (EUR when empty).
//
// Options is merged last into the courier request body, so you can pass courier specific fields
// without waiting for a new version of this package.
type ShipmentRequest struct {
	Sender   Party
	Receiver Party
	Parcels  []Parcel
	// Contents describes the goods. Empty means "Goods".
	Contents           string
	CODCents           int64
	DeclaredValueCents int64
	Payer              Payer
	Reference          string
	ServiceCode        string
	Currency           string
	Options            map[string]any
}

// Validate checks the parties, the parcels and the amounts.
func (r ShipmentRequest) Validate() error {
	if len(r.Parcels) == 0 {
		return invalid("a shipment needs at least one parcel")
	}
	for _, parcel := range r.Parcels {
		if err := parcel.Validate(); err != nil {
			return err
		}
	}
	if r.CODCents < 0 {
		return invalid("cash on delivery cannot be negative")
	}
	if r.DeclaredValueCents < 0 {
		return invalid("declared value cannot be negative")
	}
	if err := r.Sender.Validate(); err != nil {
		return err
	}

	return r.Receiver.Validate()
}

// TotalWeightKg sums the parcel weights, rounded to grams.
func (r ShipmentRequest) TotalWeightKg() float64 {
	var sum float64
	for _, parcel := range r.Parcels {
		sum += parcel.WeightKg
	}

	return math.Round(sum*1000) / 1000
}

// HasCOD reports whether there is cash on delivery.
func (r ShipmentRequest) HasCOD() bool { return r.CODCents > 0 }

// HasDeclaredValue reports whether there is a declared value (insurance).
func (r ShipmentRequest) HasDeclaredValue() bool { return r.DeclaredValueCents > 0 }

// CurrencyOrDefault returns Currency, EUR when it is empty.
func (r ShipmentRequest) CurrencyOrDefault() string {
	if r.Currency == "" {
		return "EUR"
	}

	return r.Currency
}

// ContentsOrDefault returns Contents, "Goods" when it is empty.
func (r ShipmentRequest) ContentsOrDefault() string {
	if r.Contents == "" {
		return "Goods"
	}

	return r.Contents
}

// PickupRequest asks the courier to collect shipments. Times are "HH:MM" on Date; empty times
// mean 09:00 and 17:00.
type PickupRequest struct {
	Date       time.Time
	ReadyFrom  string
	ReadyUntil string
	// TrackingNumbers are the shipments to collect; some couriers need them.
	TrackingNumbers []string
	// Parcels and WeightKg are left out when zero.
	Parcels  int
	WeightKg float64
	// Contact is who hands over the parcels and where (needed by some couriers).
	Contact *Party
	Note    string
	// Options is merged last into the courier request.
	Options map[string]any
}

var clock = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// From returns the start of the window, ReadyFrom or 09:00.
func (r PickupRequest) From() string { return or(r.ReadyFrom, "09:00") }

// Until returns the end of the window, ReadyUntil or 17:00.
func (r PickupRequest) Until() string { return or(r.ReadyUntil, "17:00") }

// FromTime is the start as "2006-01-02 15:04:05".
func (r PickupRequest) FromTime() string {
	return r.Date.Format(time.DateOnly) + " " + r.From() + ":00"
}

// UntilTime is the end as "2006-01-02 15:04:05".
func (r PickupRequest) UntilTime() string {
	return r.Date.Format(time.DateOnly) + " " + r.Until() + ":00"
}

// Validate checks the times, the window and the amounts.
func (r PickupRequest) Validate() error {
	if !clock.MatchString(r.From()) || !clock.MatchString(r.Until()) {
		return invalid(`pickup times must look like "09:30"`)
	}
	if r.From() >= r.Until() {
		return invalid("the pickup window must end after it starts")
	}
	if r.Parcels < 0 {
		return invalid("a pickup needs at least one parcel")
	}
	if r.WeightKg < 0 || math.IsNaN(r.WeightKg) || math.IsInf(r.WeightKg, 0) {
		return invalid("pickup weight must be greater than zero")
	}
	if r.Contact != nil {
		return r.Contact.Validate()
	}

	return nil
}

func or(value, fallback string) string {
	if value == "" {
		return fallback
	}

	return value
}

// City is a settlement from a courier's list.
type City struct {
	Courier      string          `json:"courier"`
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	NameEn       string          `json:"nameEn,omitempty"`
	PostCode     string          `json:"postCode,omitempty"`
	Region       string          `json:"region,omitempty"`
	Municipality string          `json:"municipality,omitempty"`
	CountryCode  string          `json:"countryCode,omitempty"`
	Raw          json.RawMessage `json:"raw,omitempty"`
}

// Street is a street or a quarter from the courier's own list. Put the id in Address.StreetID
// or Address.QuarterID.
type Street struct {
	Courier string          `json:"courier"`
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	CityID  string          `json:"cityId,omitempty"`
	Type    StreetType      `json:"type,omitempty"`
	NameEn  string          `json:"nameEn,omitempty"`
	Raw     json.RawMessage `json:"raw,omitempty"`
}

// Office is a staffed office, a partner point or a locker.
type Office struct {
	Courier  string     `json:"courier"`
	ID       string     `json:"id"`
	Type     OfficeType `json:"type"`
	Name     string     `json:"name"`
	CityID   string     `json:"cityId,omitempty"`
	CityName string     `json:"cityName,omitempty"`
	PostCode string     `json:"postCode,omitempty"`
	Address  string     `json:"address,omitempty"`
	// Latitude and Longitude are nil when the courier gives no coordinates.
	Latitude  *float64 `json:"latitude,omitempty"`
	Longitude *float64 `json:"longitude,omitempty"`
	// WorkingHours is keyed "mon" to "sun" with values like "09:00-18:00"; best effort.
	WorkingHours map[string]string `json:"workingHours,omitempty"`
	Raw          json.RawMessage   `json:"raw,omitempty"`
}

// IsLocker reports whether the office is an automated locker.
func (o Office) IsLocker() bool { return o.Type == OfficeTypeLocker }

// PriceLine is one part of a quote, in the currency of the quote.
//
// VATPercent is set only when the courier gives the amount before VAT together with the VAT
// rate (20 for 20%, 0 for an amount without VAT). Then WithVAT is the amount on the same basis
// as Quote.Total. When it is nil the amount is exactly as the courier gives it.
type PriceLine struct {
	Amount     Money    `json:"amount"`
	VATPercent *float64 `json:"vatPercent,omitempty"`
}

// WithVAT returns the amount with its VAT added, and false when the courier gives no VAT rate.
func (p PriceLine) WithVAT() (Money, bool) {
	if p.VATPercent == nil {
		return Money{}, false
	}

	return Money{Cents: int64(math.Round(float64(p.Amount.Cents) * (1 + *p.VATPercent/100))), Currency: p.Amount.Currency}, true
}

// Quote is a price from the courier. Total is the whole price. The breakdown fields are set only
// when the courier gives that part; the parts do not have to add up to the total, because
// couriers add surcharges and discounts that are not listed (see Raw).
type Quote struct {
	Courier     string `json:"courier"`
	Total       Money  `json:"total"`
	ServiceCode string `json:"serviceCode,omitempty"`
	// ExpectedDelivery is a date like "2026-12-30", empty when unknown.
	ExpectedDelivery string          `json:"expectedDelivery,omitempty"`
	Raw              json.RawMessage `json:"raw,omitempty"`
	// Delivery is the price of the delivery service itself.
	Delivery *PriceLine `json:"delivery,omitempty"`
	// CODFee is the fee for cash on delivery.
	CODFee *PriceLine `json:"codFee,omitempty"`
	// InsuranceFee is the fee for the declared value.
	InsuranceFee *PriceLine `json:"insuranceFee,omitempty"`
	// VAT is the VAT in the total, when the courier gives it.
	VAT *Money `json:"vat,omitempty"`
}

// HasBreakdown reports whether the courier gave at least one part of the price.
func (q Quote) HasBreakdown() bool {
	return q.Delivery != nil || q.CODFee != nil || q.InsuranceFee != nil || q.VAT != nil
}

// Shipment is a created shipment.
type Shipment struct {
	Courier        string          `json:"courier"`
	TrackingNumber string          `json:"trackingNumber"`
	ParcelIDs      []string        `json:"parcelIds,omitempty"`
	Price          *Quote          `json:"price,omitempty"`
	LabelURL       string          `json:"labelUrl,omitempty"`
	Raw            json.RawMessage `json:"raw,omitempty"`
}

// Label is a printable label. One label can hold several shipments when the courier prints them
// together; Covers lists them.
type Label struct {
	Courier        string `json:"courier"`
	TrackingNumber string `json:"trackingNumber"`
	Contents       []byte `json:"contents"`
	MimeType       string `json:"mimeType"`
	// TrackingNumbers lists all shipments in this document, when there is more than one.
	TrackingNumbers []string `json:"trackingNumbers,omitempty"`
}

// IsPDF reports whether the contents look like a PDF.
func (l Label) IsPDF() bool { return strings.HasPrefix(string(l.Contents), "%PDF") }

// Covers lists the shipments in this document.
func (l Label) Covers() []string {
	if len(l.TrackingNumbers) > 0 {
		return l.TrackingNumbers
	}

	return []string{l.TrackingNumber}
}

// TrackingEvent is one step of a shipment.
type TrackingEvent struct {
	Courier     string         `json:"courier"`
	Status      TrackingStatus `json:"status"`
	Description string         `json:"description"`
	// OccurredAt is the zero time when the courier gives no time.
	OccurredAt time.Time       `json:"occurredAt"`
	Location   string          `json:"location,omitempty"`
	Code       string          `json:"code,omitempty"`
	Raw        json.RawMessage `json:"raw,omitempty"`
}

// Pickup is a booked courier visit.
type Pickup struct {
	Courier         string          `json:"courier"`
	ID              string          `json:"id"`
	TrackingNumbers []string        `json:"trackingNumbers,omitempty"`
	From            string          `json:"from,omitempty"`
	Until           string          `json:"until,omitempty"`
	Raw             json.RawMessage `json:"raw,omitempty"`
}

// Limits are the known limits of a courier, as data the app can check before it offers the
// courier. Zero values mean the courier documents no fixed limit.
type Limits struct {
	Destinations []Destination `json:"destinations"`
	MaxWeightKg  float64       `json:"maxWeightKg,omitempty"`
	MaxParcels   int           `json:"maxParcels,omitempty"`
	// MaxSizeCm is the largest parcel, sorted from small to large. Nil means no limit.
	MaxSizeCm []int `json:"maxSizeCm,omitempty"`
	// PickupWithShipment means creating a shipment already books the collection.
	PickupWithShipment bool `json:"pickupWithShipment,omitempty"`
	// FlatPrice means there is no price API; the app sets the price.
	FlatPrice bool `json:"flatPrice,omitempty"`
}

// DefaultLimits delivers to offices, addresses and lockers without fixed limits.
func DefaultLimits() Limits {
	return Limits{Destinations: []Destination{ToOffice, ToAddress, ToLocker}}
}

// Delivers reports whether the courier delivers to the destination.
func (l Limits) Delivers(d Destination) bool { return slices.Contains(l.Destinations, d) }

// Fits reports whether the parcel is within the weight and size limits, in any orientation.
func (l Limits) Fits(p Parcel) bool {
	if l.MaxWeightKg > 0 && p.WeightKg > l.MaxWeightKg {
		return false
	}
	if len(l.MaxSizeCm) != 3 || !p.HasSize() {
		return true
	}
	size := []int{p.WidthCm, p.HeightCm, p.LengthCm}
	slices.Sort(size)

	return size[0] <= l.MaxSizeCm[0] && size[1] <= l.MaxSizeCm[1] && size[2] <= l.MaxSizeCm[2]
}

// ListCount is the number of entries a sync loaded into one list.
type ListCount struct {
	List  string
	Count int
}

// String formats the count like "120 offices".
func (c ListCount) String() string { return fmt.Sprintf("%d %s", c.Count, c.List) }
