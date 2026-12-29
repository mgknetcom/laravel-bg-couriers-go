# Security policy

## Reporting a vulnerability

Please do not open a public issue for a security problem. Report it privately through GitHub:
open the [Security tab](https://github.com/mgknetcom/laravel-bg-couriers-go/security) of this
repository and choose **Report a vulnerability**.

Include what you found, how to reproduce it and what an attacker could do with it. You will get an
answer as soon as possible, and a fix is released before the details are made public.

## Supported versions

Only the latest release gets security fixes while the package is below 1.0.

## What this package protects

- Errors never hold full phone numbers, email addresses, passwords, tokens or API keys, and never
  wrap the HTTP error (whose text holds the URL).
- `Config` values print their secrets as `[secret]`, also in `slog` records.
- Logs of the Laravel Go HTTP client show only the scheme and host of a courier URL, because some
  couriers put the API key in the query.
