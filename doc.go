// Package bgcouriers is one API for the Bulgarian couriers Econt, Speedy, BOX NOW, Sameday,
// Express One and Evropat: cities, streets, offices and lockers, quotes, shipments, labels,
// tracking, cancelling and courier pickups, with the same code for every courier.
//
// This package and the courier packages (econt, speedy, boxnow, sameday, expressone, evropat)
// work in any Go program. The laravel package installs them in a Laravel Go application, with
// settings from the environment, the application's cache and HTTP client, and the
// bg-couriers:sync command. The fake package is an in-memory courier for application tests.
//
// Money is always in integer cents. Errors are *[Error] values that match the sentinel errors
// ([ErrAuthentication], [ErrValidation], [ErrUnavailable], [ErrUnsupported], [ErrMissingConfig])
// with errors.Is. Error messages never hold credentials, and phone numbers and email addresses
// in them are masked.
//
// Reads are retried on network errors and 5xx answers. Writes (create, cancel, pickup) are sent
// once: when such a call fails without a clear answer, [Error.OutcomeUnknown] is true, because
// the courier may have done the work anyway.
package bgcouriers
