---
title: Couriers
weight: 4
---

## Econt

Name `econt`. JSON API at `ee.econt.com/services`, demo at `demo.econt.com/ee/services`, Basic auth.

- Business errors come back as HTTP 517 with nested messages. They become `Fields` and are never
  retried.
- The whole country list of cities and offices is loaded once and cached; `Cities` and `Offices`
  filter it locally. The first call can take a while, so `BG_COURIERS_LIST_TIMEOUT` applies to it.
- Lockers are offices with `isAPS`.
- `Streets` loads all streets and quarters of a city once (cached) and filters them locally.
- Econt's address has one free text field (`other`) for block, entrance, floor, apartment and note.
- `Quote` sends the same label as `CreateShipment` in `calculate` mode, so the price matches the
  waybill.
- Price breakdown: the label's service lines of type `C` are `Delivery`, `CD` is `CODFee` and `OC`
  is `InsuranceFee`; lines of the same type are added up. There is no VAT field.
- The label is the `pdfURL` of the shipment status. `RequestPickup` needs a contact with an address.
- Test access: the demo user and password are on the public
  [Econt API page](https://demo.econt.com/ee/services/).
- The tests replay answers recorded from the public demo.

## Speedy

Name `speedy`. Web API v1 at `api.speedy.bg/v1`; credentials go in every JSON body. Also DPD
Bulgaria and Rapido.

- Errors usually come with HTTP 200 and an `error` object. The path of the bad field (`component`)
  becomes `FieldError.Field`.
- With `SPEEDY_CLIENT_ID` the sender is your contract client; otherwise the sender name and phone
  are sent.
- `Cities` searches by name, or by post code for digits (at most 10 matches). `Streets` searches the
  site's streets by name (at most 10).
- `Labels` prints every shipment in one request and one PDF, in A4 or A6.
- `RequestPickup` books a visit for the listed shipments, or for all of the user's shipments when the
  list is empty.
- Price breakdown from `price.details`: `net` is `Delivery`, `codPremium` is `CODFee`,
  `insurancePremium` is `InsuranceFee`, `price.vat` is `VAT`. Every line has `VATPercent` (Speedy's
  `0.2` becomes `20`).
- Test access: write to the API registration address at the top of the
  [Speedy Web API documentation](https://api.speedy.bg/web-api.html).

## BOX NOW

Name `boxnow`. Partner API v1 (manual v1.69), lockers only, OAuth2 client credentials.

- No price API and no city list: `Quote`, `Cities`, `Streets` and `Offices` fail with
  `ErrUnsupported`; `Limits()` says lockers only, 20 kg, 36 x 45 x 60 cm and `FlatPrice`.
- `Lockers` takes a post code or a city name as the filter.
- Phone numbers are sent in international format (`+359...`).
- Errors are `P` codes (for example `P402`), used as `Code` and as the field name.
- The access token is cached until it expires and renewed once after a 401.
- Test access: register with BOX NOW's integration support (see the
  [partner API manual](https://boxnow.bg/en/diy/eshops/api)).

## Sameday

Name `sameday`. Bulgarian API, demo at `sameday-api-bg.demo.zitec.com`.

- Offices (PUDO points) and lockers (easybox) both come from `ooh-locations`, filtered by city name
  or post code.
- The service id is chosen by the receiver: address, locker or PUDO point.
- Sameday only lets the client pay over the API, so `PayerReceiver` is not applied.
- The estimate has only the amount and the currency, so there is no price breakdown.
- Creating the waybill (AWB) books the collection from your pickup point, so `RequestPickup` fails
  with `ErrUnsupported` and `Limits().PickupWithShipment` is true.
- Form errors are flattened into fields such as `awbRecipient.phoneNumber`.
- Test access: ask your Sameday Bulgaria account manager for demo credentials and the ids.

## Express One

Name `expressone`. REST API v1 at `system.expressone.bg/api/web/1`.

- Login has two steps (`authorize`, then `accesstoken`); the token is cached and renewed once when
  it is refused.
- Lockers are EXOBOX locations of the office list.
- `Quote` prices by destination city, weight, cash on delivery and insurance; for an office receiver
  the city is looked up in the office list. Breakdown: `TAX_SERVICE`, `TAX_INSURANCE` and `TAX_VAT`.
- For an address from `Streets` pass its id as `StreetID` (or `QuarterID`); otherwise the whole
  address is sent as text.
- `Label` asks for the "PDF" format for A4 and the "label" format for A6.
- `RequestPickup` has no date: Express One plans the visit for the next working window.
- Test access: ask Express One for a REST API account (separate from the my.expressone.bg login).

## Evropat

Name `evropat`. JSON API at `api.evropat.com`; the API key is sent in every body.

- Evropat works with its own city ids ("destinations"). Take them from `Cities`; for an office
  sender or receiver the city is looked up in the cached office list.
- Without `EVROPAT_CLIENT_NUMBER` the delivery is paid in cash; with it, on the contract's invoice.
- Prices come in a main and a second currency; the EUR one is returned. The breakdown is filled
  only when the main currency is EUR.
- Errors such as `INVALID_RECIPIENT_PHONE` become the field `recipientPhone`; `INVALID_CLIENT_KEY`
  is `ErrAuthentication`.
- `Labels` prints up to 200 waybills in one PDF.
- Only waybills in status "Created" or "Printed" can be cancelled.
- Test access: create an account at `online.evropat.com`, then ask Evropat sales to enable the API.

## Other couriers

Add your own with `Config.Couriers` or `Manager.Extend`: anything that implements
`bgcouriers.Courier` works, and `bgcouriers.Syncer` makes it part of `bg-couriers:sync`.
