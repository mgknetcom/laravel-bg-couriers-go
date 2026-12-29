# Changelog

All notable changes to this package are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.1.0] - 2026-12-29

### Added

- Go port of [mgknetcom/laravel-bg-couriers](https://github.com/mgknetcom/laravel-bg-couriers) for
  Laravel Go.
- `Courier` interface with cities, streets, offices, lockers, quote, create shipment, label,
  labels, tracking, cancel and pickup request, plus `Supports`, `Capabilities` and `Limits`.
- Couriers: Econt, Speedy (also DPD Bulgaria and Rapido), BOX NOW, Sameday, Express One and Evropat,
  one package each, usable without the framework.
- Laravel Go package: settings from the same environment variables as the PHP package, a `Manager`
  service (`From(ctx)`), the application cache for lists and login tokens, the application HTTP
  client and the `bg-couriers:sync` command.
- In-memory fake with assertions (`Manager.Fake()` and the `fake` package).
- Typed errors (`ErrValidation`, `ErrAuthentication`, `ErrUnavailable`, `ErrMissingConfig`,
  `ErrUnsupported`, `ErrInvalidRequest`, `ErrUnknownCourier`) with `*Error` details. Phone numbers,
  email addresses and the configured credentials never reach an error.
- Reads are retried after connection errors and 5xx answers; writes are sent once and report an
  unknown outcome when their answer is unclear.
- Money in integer cents; price breakdown (delivery, cash on delivery fee, insurance, VAT) where the
  courier gives it.

[Unreleased]: https://github.com/mgknetcom/laravel-bg-couriers-go/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/mgknetcom/laravel-bg-couriers-go/releases/tag/v0.1.0
