// Package evropat is the Evropat courier, JSON API at https://api.evropat.com.
//
// Every method is a POST with the API key ("clientKey") in the body. Answers are
// {error, errorMessage, response}; the error code names the field, for example
// INVALID_RECIPIENT_PHONE becomes "recipientPhone".
package evropat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strings"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/internal/core"
)

// Name is the courier name.
const Name = "evropat"

// DefaultBaseURL is the Evropat API host.
const DefaultBaseURL = "https://api.evropat.com"

const (
	shipmentTypeParcels = 2
	minWeightKg         = 0.5
	printChunk          = 200
)

// Config holds the Evropat settings.
type Config struct {
	// APIKey is generated in online.evropat.com (Settings), after Evropat sales enable it.
	APIKey  string
	BaseURL string
	// ClientNumber is your contract number: prices and payment by invoice. Empty means cash
	// prices.
	ClientNumber string
	// SenderFileID is a sender from your client library (getclientaddresses).
	SenderFileID string
	// SenderDestinationID is the sender city when the sender has neither an office nor an
	// address city id.
	SenderDestinationID string
	// PaperSize is A4 by default.
	PaperSize string
}

// String hides the API key.
func (c Config) String() string {
	return fmt.Sprintf("evropat.Config{APIKey:%s BaseURL:%q ClientNumber:%q}", core.Secret(c.APIKey), c.BaseURL, c.ClientNumber)
}

// GoString hides the API key.
func (c Config) GoString() string { return c.String() }

// LogValue hides the API key in slog records.
func (c Config) LogValue() slog.Value { return slog.StringValue(c.String()) }

// FromEnv reads EVROPAT_API_KEY, EVROPAT_BASE_URL, EVROPAT_CLIENT_NUMBER,
// EVROPAT_SENDER_FILE_ID, EVROPAT_SENDER_DESTINATION_ID and EVROPAT_PAPER_SIZE.
func FromEnv(getenv func(string) string) Config {
	return Config{
		APIKey:              getenv("EVROPAT_API_KEY"),
		BaseURL:             getenv("EVROPAT_BASE_URL"),
		ClientNumber:        getenv("EVROPAT_CLIENT_NUMBER"),
		SenderFileID:        getenv("EVROPAT_SENDER_FILE_ID"),
		SenderDestinationID: getenv("EVROPAT_SENDER_DESTINATION_ID"),
		PaperSize:           getenv("EVROPAT_PAPER_SIZE"),
	}
}

// Courier is the Evropat courier. It is safe for concurrent use.
type Courier struct {
	core.Base
	cfg  Config
	http *core.Client
}

var _ bg.Courier = (*Courier)(nil)
var _ bg.Syncer = (*Courier)(nil)

// New returns the Evropat courier. A missing API key is reported by the first call.
func New(cfg Config, options ...bg.Option) *Courier {
	c := &Courier{
		Base: core.Base{Courier: Name, Caps: []bg.Capability{
			bg.CapCities, bg.CapStreets, bg.CapOffices, bg.CapQuote, bg.CapCreateShipment, bg.CapLabel, bg.CapTracking, bg.CapCancel, bg.CapPickup,
		}},
		cfg: cfg,
	}
	c.http = &core.Client{
		Name:     Name,
		Settings: bg.NewSettings(options...),
		BaseURL:  func() (string, error) { return strings.TrimRight(core.Or(cfg.BaseURL, DefaultBaseURL), "/"), nil },
		Secrets:  func() []string { return []string{cfg.APIKey} },
	}

	return c
}

// Limits are offices and addresses, up to 10 parcels and 2000 kg per shipment.
func (c *Courier) Limits() bg.Limits {
	return bg.Limits{Destinations: []bg.Destination{bg.ToOffice, bg.ToAddress}, MaxWeightKg: 2000, MaxParcels: 10}
}

// Cities searches by part of the name or the post code on the Evropat side.
func (c *Courier) Cities(ctx context.Context, query string, limit int) ([]bg.City, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []bg.City{}, nil
	}
	data, err := c.Call(ctx, "getdestinations", map[string]any{"prefix": query, "limit": max(1, limit)})
	if err != nil {
		return nil, err
	}
	cities := []bg.City{}
	for _, row := range core.Rows(data) {
		cities = append(cities, bg.City{
			Courier:     Name,
			ID:          core.Str(row["destinationID"]),
			Name:        core.Str(row["destinationName"]),
			NameEn:      core.Str(row["destinationNameInEnglish"]),
			PostCode:    core.Str(row["destinationPostCode"]),
			Region:      core.Str(row["destinationProvince"]),
			CountryCode: "BG",
			Raw:         core.Raw(row),
		})
	}

	return cities, nil
}

var quarterType = regexp.MustCompile(`^(кв|ж\.?к)`)

// Streets searches the addresses (streets and quarters) of a destination.
func (c *Courier) Streets(ctx context.Context, cityID, query string, limit int) ([]bg.Street, error) {
	data, err := c.Call(ctx, "getaddresses", core.Filled(core.M{"destinationID": core.Atoi(cityID), "prefix": strings.TrimSpace(query), "limit": max(1, limit)}))
	if err != nil {
		return nil, err
	}
	streets := []bg.Street{}
	for _, row := range core.Rows(data) {
		kind := bg.StreetTypeStreet
		if quarterType.MatchString(core.Str(row["typeName"])) {
			kind = bg.StreetTypeQuarter
		}
		streets = append(streets, bg.Street{
			Courier: Name,
			ID:      core.Str(row["addressID"]),
			Name:    core.Or(core.Str(row["addressFull"]), core.Str(row["address"])),
			CityID:  core.Or(core.Str(row["destinationID"]), cityID),
			Type:    kind,
			Raw:     core.Raw(row),
		})
	}

	return streets, nil
}

// Offices lists Evropat offices, from the cached country list.
func (c *Courier) Offices(ctx context.Context, cityID string) ([]bg.Office, error) {
	all, err := core.Remember(ctx, c.http, "offices", func(ctx context.Context) ([]bg.Office, error) {
		data, err := c.call(ctx, "getoffices", core.M{"limit": -1}, true)
		if err != nil {
			return nil, err
		}
		offices := []bg.Office{}
		for _, row := range core.Rows(data) {
			offices = append(offices, office(row))
		}

		return offices, nil
	})
	if err != nil || cityID == "" {
		return all, err
	}
	out := []bg.Office{}
	for _, o := range all {
		if o.CityID == cityID {
			out = append(out, o)
		}
	}

	return out, nil
}

// Quote calls calculateprice.
func (c *Courier) Quote(ctx context.Context, r bg.ShipmentRequest) (bg.Quote, error) {
	if err := r.Validate(); err != nil {
		return bg.Quote{}, err
	}
	from, err := c.destinationOf(ctx, r.Sender, "sender")
	if err != nil {
		return bg.Quote{}, err
	}
	to, err := c.destinationOf(ctx, r.Receiver, "receiver")
	if err != nil {
		return bg.Quote{}, err
	}
	payer, method := 1, 2
	if r.Payer != bg.PayerSender {
		payer = 2
	}
	if c.cfg.ClientNumber != "" {
		method = 1
	}
	payload := core.Filled(core.M{
		"fromDestID":     from,
		"toDestID":       to,
		"weight":         max(minWeightKg, r.TotalWeightKg()),
		"shipmentType":   shipmentTypeParcels,
		"payer":          payer,
		"method":         method,
		"clientNumber":   c.cfg.ClientNumber,
		"deliveryType":   deliveryType(r),
		"parcelsCount":   len(r.Parcels),
		"cashOnDelivery": money(r.HasCOD(), r.CODCents),
		"insurance":      money(r.HasDeclaredValue(), r.DeclaredValueCents),
	})
	for k, v := range size(r, "sizeL", "sizeW", "sizeH") {
		payload[k] = v
	}
	data, err := c.Call(ctx, "calculateprice", core.Merge(payload, r.Options))
	if err != nil {
		return bg.Quote{}, err
	}

	return price(core.Obj(data), r.ServiceCode), nil
}

// CreateShipment creates the waybill. It is sent once.
func (c *Courier) CreateShipment(ctx context.Context, r bg.ShipmentRequest) (bg.Shipment, error) {
	if err := r.Validate(); err != nil {
		return bg.Shipment{}, err
	}
	payload, err := c.waybill(ctx, r)
	if err != nil {
		return bg.Shipment{}, err
	}
	ctx = bg.WithoutRetries(ctx)
	data, err := c.Call(ctx, "createshipment", core.Merge(payload, r.Options))
	if err != nil {
		return bg.Shipment{}, err
	}
	// The standard answer is ["barcode"], the extended answer is an object.
	row := core.Obj(data)
	if list, ok := data.([]any); ok {
		row = core.M{}
		if len(list) > 0 {
			row["barcode"] = list[0]
		}
	}
	barcode := core.Str(row["barcode"])
	if barcode == "" {
		return bg.Shipment{}, c.http.Error(ctx, bg.ErrValidation, "Evropat did not return a waybill number.", 0)
	}
	s := bg.Shipment{Courier: Name, TrackingNumber: barcode, ParcelIDs: []string{barcode}, Raw: core.Raw(row)}
	if total, ok := core.Cents(row["priceTotal"]); ok {
		s.Price = &bg.Quote{Courier: Name, Total: bg.Money{Cents: total, Currency: c.http.Settings.Currency}, Raw: core.Raw(row)}
	}

	return s, nil
}

// Label prints one waybill.
func (c *Courier) Label(ctx context.Context, trackingNumber string, size bg.PaperSize) (bg.Label, error) {
	labels, err := c.Labels(ctx, []string{trackingNumber}, size)
	if err != nil {
		return bg.Label{}, err
	}

	return labels[0], nil
}

// Labels prints one PDF for up to 200 waybills.
func (c *Courier) Labels(ctx context.Context, trackingNumbers []string, size bg.PaperSize) ([]bg.Label, error) {
	labels := []bg.Label{}
	if len(trackingNumbers) == 0 {
		return labels, nil
	}
	key, err := core.Require(Name, "api_key", "EVROPAT_API_KEY", c.cfg.APIKey)
	if err != nil {
		return nil, err
	}
	for start := 0; start < len(trackingNumbers); start += printChunk {
		chunk := trackingNumbers[start:min(start+printChunk, len(trackingNumbers))]
		barcodes, _ := json.Marshal(chunk)
		resp, err := c.http.Do(ctx, core.Request{
			Method: "GET", Path: "print", Accept: "application/pdf, application/json",
			Query: url.Values{"clientKey": {key}, "barcodes": {string(barcodes)}, "format": {string(core.PaperSize(size, c.cfg.PaperSize, bg.A4))}},
		})
		if err != nil {
			return nil, err
		}
		if !bytes.HasPrefix(resp.Body, []byte("%PDF")) {
			if _, err := c.handle(ctx, resp); err != nil {
				return nil, err
			}

			return nil, c.http.Error(ctx, bg.ErrValidation, "Evropat did not return a PDF label.", resp.Status)
		}
		label := bg.Label{Courier: Name, TrackingNumber: chunk[0], Contents: resp.Body, MimeType: "application/pdf"}
		if len(chunk) > 1 {
			label.TrackingNumbers = chunk
		}
		labels = append(labels, label)
	}

	return labels, nil
}

// Track returns the shipment history, oldest first.
func (c *Courier) Track(ctx context.Context, trackingNumber string) ([]bg.TrackingEvent, error) {
	data, err := c.Call(ctx, "getshipmenthistory", map[string]any{"shipmentBarCode": trackingNumber})
	if err != nil {
		return nil, err
	}
	events := []bg.TrackingEvent{}
	for _, row := range core.Rows(data) {
		state := core.Str(row["stateName"])
		events = append(events, bg.TrackingEvent{
			Courier:     Name,
			Status:      core.StatusFromText(state),
			Description: strings.TrimSpace(state + " " + core.Str(row["additionalInformation"])),
			OccurredAt:  core.ParseTime(core.Str(row["dateAndTime"]), core.Sofia),
			Code:        state,
			Raw:         core.Raw(row),
		})
	}

	return core.OldestFirst(events), nil
}

// Cancel cancels a waybill. Only waybills in status "Created" or "Printed" can be cancelled. It
// is sent once.
func (c *Courier) Cancel(ctx context.Context, trackingNumber string) error {
	ctx = bg.WithoutRetries(ctx)
	data, err := c.Call(ctx, "cancelshipment", map[string]any{"shipmentBarcode": trackingNumber})
	if err != nil {
		return err
	}
	if done, _ := data.(bool); !done {
		return c.http.Error(ctx, bg.ErrValidation, "Evropat did not cancel the waybill.", 0)
	}

	return nil
}

// RequestPickup creates a courier request. It takes the first waybill as its template
// (address, office); later waybills with the same data are added to it by Evropat. It is sent
// once.
func (c *Courier) RequestPickup(ctx context.Context, r bg.PickupRequest) (bg.Pickup, error) {
	if err := r.Validate(); err != nil {
		return bg.Pickup{}, err
	}
	payload := core.M{
		"pickupDate":     r.Date.Format("2006-01-02"),
		"pickupTimeFrom": r.ReadyFrom,
		"pickupTimeTo":   r.ReadyUntil,
	}
	if len(r.TrackingNumbers) > 0 {
		payload["shipmentBarcode"] = r.TrackingNumbers[0]
	}
	if r.Contact != nil {
		payload["personName"] = r.Contact.Name
		payload["phone"] = bg.InternationalPhone(r.Contact.Phone)
	}
	ctx = bg.WithoutRetries(ctx)
	data, err := c.Call(ctx, "createcourierrequest", core.Merge(core.Filled(payload), r.Options))
	if err != nil {
		return bg.Pickup{}, err
	}
	id := core.Str(data)
	if id == "" {
		return bg.Pickup{}, c.http.Error(ctx, bg.ErrValidation, "Evropat did not return a courier request id.", 0)
	}

	return bg.Pickup{Courier: Name, ID: id, TrackingNumbers: r.TrackingNumbers, From: r.FromTime(), Until: r.UntilTime()}, nil
}

// Sync reloads the office list into the cache.
func (c *Courier) Sync(ctx context.Context) ([]bg.ListCount, error) {
	return core.Sync(ctx, core.SyncLists(c))
}

// Call sends any Evropat method with the API key and returns the "response" of the answer.
// Wrap ctx with bg.WithoutRetries for methods that change data.
func (c *Courier) Call(ctx context.Context, method string, payload map[string]any) (any, error) {
	return c.call(ctx, method, payload, false)
}

func (c *Courier) call(ctx context.Context, method string, payload core.M, list bool) (any, error) {
	key, err := core.Require(Name, "api_key", "EVROPAT_API_KEY", c.cfg.APIKey)
	if err != nil {
		return nil, err
	}
	body := core.M{}
	for k, v := range payload {
		body[k] = v
	}
	body["clientKey"] = key
	req := core.Request{Method: "POST", Path: strings.TrimLeft(method, "/"), JSON: body}
	if list {
		req.Timeout = c.http.Settings.ListTimeout
	}
	resp, err := c.http.Do(ctx, req)
	if err != nil {
		return nil, err
	}

	return c.handle(ctx, resp)
}

// handle unwraps {error, errorMessage, response}.
func (c *Courier) handle(ctx context.Context, resp *core.Response) (any, error) {
	if err := c.http.Transport(ctx, resp, true); err != nil {
		return nil, err
	}
	decoded, err := c.http.Decode(ctx, resp)
	if err != nil {
		return nil, err
	}
	answer := core.Obj(decoded)
	code := core.Str(answer["error"])
	if code == "" {
		if !resp.OK() {
			return nil, c.http.Error(ctx, bg.ErrValidation, fmt.Sprintf("Evropat rejected the request (HTTP %d).", resp.Status), resp.Status)
		}

		return answer["response"], nil
	}
	if code == "INVALID_CLIENT_KEY" {
		return nil, c.http.Coded(ctx, bg.ErrAuthentication, "Evropat rejected the API key.", resp.Status, code)
	}
	message := core.Or(core.Str(answer["errorMessage"]), code)

	return nil, c.http.Coded(ctx, bg.ErrValidation, message, resp.Status, code, bg.FieldError{Field: FieldOf(code), Message: message})
}

// FieldOf turns an error code into the field it names: INVALID_RECIPIENT_PHONE becomes
// "recipientPhone".
func FieldOf(code string) string {
	words := strings.Split(strings.ToLower(strings.TrimPrefix(code, "INVALID_")), "_")
	var b strings.Builder
	for i, w := range words {
		if w == "" {
			continue
		}
		if i > 0 && b.Len() > 0 {
			w = strings.ToUpper(w[:1]) + w[1:]
		}
		b.WriteString(w)
	}

	return b.String()
}

func office(row core.M) bg.Office {
	hours := ""
	if from, to := core.Str(row["officeWorkTimeFrom"]), core.Str(row["officeWorkTimeTo"]); from != "" && to != "" {
		hours = from + "-" + to
	}

	return bg.Office{
		Courier:      Name,
		ID:           core.Str(row["officeID"]),
		Type:         bg.OfficeTypeOffice,
		Name:         core.Str(row["officeName"]),
		CityID:       core.Str(row["officeDestinationID"]),
		Address:      core.Str(row["officeAddress"]),
		Latitude:     core.FloatPtr(row["lat"]),
		Longitude:    core.FloatPtr(row["lng"]),
		WorkingHours: core.WeekHours(hours, "", ""),
		Raw:          core.Raw(row),
	}
}

func euro(currency any) bool {
	c := strings.ToUpper(core.Str(currency))

	return c == "EUR" || c == "EURO"
}

// price picks the price in euro from the main or the second currency of the answer. The
// service prices are only in the main currency, so they are used only when that is euro.
func price(data core.M, serviceCode string) bg.Quote {
	main := data["mainCurrency"]
	if main == nil {
		main = "EUR"
	}
	var amount any
	currency := "EUR"
	switch {
	case euro(main):
		amount = data["price"]
	case euro(data["secondCurrency"]):
		amount = data["priceSecondCurrency"]
	default:
		amount, currency = data["price"], core.Str(main)
	}
	line := func(key string) *bg.PriceLine {
		cents, ok := core.Cents(data[key])
		if !euro(main) || !ok {
			return nil
		}

		return &bg.PriceLine{Amount: bg.Money{Cents: cents, Currency: "EUR"}}
	}
	total, _ := core.Cents(amount)

	return bg.Quote{
		Courier:      Name,
		Total:        bg.Money{Cents: total, Currency: currency},
		ServiceCode:  serviceCode,
		Raw:          core.Raw(data),
		Delivery:     line("mainServicePrice"),
		CODFee:       line("cashOnDeliveryPrice"),
		InsuranceFee: line("insurancePrice"),
	}
}

func (c *Courier) waybill(ctx context.Context, r bg.ShipmentRequest) (core.M, error) {
	sender, receiver := r.Sender, r.Receiver
	fileID := c.cfg.SenderFileID
	recipientDest, err := c.destinationOf(ctx, receiver, "receiver")
	if err != nil {
		return nil, err
	}
	payload := core.M{}
	if fileID != "" {
		payload["senderFileID"] = core.Atoi(fileID)
	}
	if fileID == "" || sender.ToOffice() {
		dest, err := c.destinationOf(ctx, sender, "sender")
		if err != nil {
			return nil, err
		}
		payload["senderDestID"] = dest
	}
	if sender.ToOffice() {
		payload["senderOfficeID"] = core.Atoi(sender.OfficeID)
	}
	if fileID == "" {
		// Required even for an office sender; Evropat replaces it with the office address then.
		address := "офис " + sender.OfficeID
		if sender.Address != nil && sender.Address.Line() != "" {
			address = sender.Address.Line()
		}
		payload["senderAddress"] = address
		payload["senderName"] = sender.Name
		payload["senderPhone"] = bg.InternationalPhone(sender.Phone)
	}
	if sender.Address != nil {
		payload["senderAddressNumber"] = sender.Address.StreetNo
	}
	paymentWay := 1
	if r.Payer != bg.PayerSender {
		paymentWay = 2
	}
	if c.cfg.ClientNumber != "" {
		paymentWay += 2
	}
	fields := core.M{
		"senderFirm":          sender.CompanyName,
		"recipientDestID":     recipientDest,
		"recipientName":       receiver.Name,
		"recipientFirm":       receiver.CompanyName,
		"recipientPhone":      bg.InternationalPhone(receiver.Phone),
		"recipientEmail":      receiver.Email,
		"deliveryType":        deliveryType(r),
		"shipmentType":        shipmentTypeParcels,
		"paymentWay":          paymentWay,
		"clientNumber":        c.cfg.ClientNumber,
		"shipmentDescription": r.ContentsOrDefault(),
		"parcelCount":         len(r.Parcels),
		"shipmentWeight":      max(minWeightKg, r.TotalWeightKg()),
		"cashOnDelivery":      money(r.HasCOD(), r.CODCents),
		"shipmentValue":       money(r.HasDeclaredValue(), r.DeclaredValueCents),
		"shipmentMoreInfo":    r.Reference,
		"extendedResponse":    true,
	}
	for k, v := range fields {
		payload[k] = v
	}
	if receiver.ToOffice() {
		payload["recipientOfficeID"] = core.Atoi(receiver.OfficeID)
	}
	if receiver.Email != "" {
		payload["notification"] = true
	}
	for k, v := range size(r, "length", "width", "height") {
		payload[k] = v
	}
	if a := receiver.Address; !receiver.ToOffice() && a != nil {
		payload["recipientAddressID"] = core.Or(a.StreetID, a.QuarterID)
		payload["recipientAddress"] = core.Or(core.Or(a.Street, a.Quarter), a.Line())
		payload["recipientAddressNumber"] = a.StreetNo
		payload["recipientBuildingNumber"] = a.Block
		payload["recipientEntranceNumber"] = a.Entrance
		payload["recipientFloorNumber"] = a.Floor
		payload["recipientApartmentNumber"] = a.Apartment
		payload["recipientAddressAddition"] = a.Note
	} else {
		// Evropat replaces it with the office address; it is still a required field.
		payload["recipientAddress"] = "офис " + receiver.OfficeID
	}

	return core.Filled(payload), nil
}

// deliveryType is 1 office to office, 2 office to door, 3 door to office, 4 door to door.
func deliveryType(r bg.ShipmentRequest) int {
	switch from, to := r.Sender.ToOffice(), r.Receiver.ToOffice(); {
	case from && to:
		return 1
	case from:
		return 2
	case to:
		return 3
	}

	return 4
}

// destinationOf finds the city id Evropat needs. Offices are looked up in the cached office
// list.
func (c *Courier) destinationOf(ctx context.Context, party bg.Party, side string) (int, error) {
	if party.Address != nil && party.Address.CityID != "" {
		return core.Atoi(party.Address.CityID), nil
	}
	if party.ToOffice() {
		offices, err := c.Offices(ctx, "")
		if err != nil {
			return 0, err
		}
		for _, o := range offices {
			if o.ID == party.OfficeID && o.CityID != "" {
				return core.Atoi(o.CityID), nil
			}
		}
	}
	if side == "sender" && c.cfg.SenderDestinationID != "" {
		return core.Atoi(c.cfg.SenderDestinationID), nil
	}

	return 0, c.http.Error(ctx, bg.ErrValidation, fmt.Sprintf("Evropat needs the %s city id (destination) or a known office.", side), 0,
		bg.FieldError{Field: side + "DestID", Message: "required"})
}

// size is the size of a single parcel, in the field names of the method.
func size(r bg.ShipmentRequest, length, width, height string) core.M {
	p := r.Parcels[0]
	if len(r.Parcels) != 1 || p.LengthCm == 0 || p.WidthCm == 0 || p.HeightCm == 0 {
		return nil
	}

	return core.M{length: p.LengthCm, width: p.WidthCm, height: p.HeightCm}
}

func money(set bool, cents int64) any {
	if !set {
		return nil
	}

	return bg.CentsToFloat(cents)
}
