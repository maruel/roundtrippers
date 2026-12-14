# Pending roundtrippers release notes

## Breaking changes

- `RetryPolicy.ShouldRetry` receives the request instead of its context. Use `req.Context()`.
- `Retry` also retries after HTTP 500, 520 to 523 and lost connections by default, for `GET`, `HEAD`, `OPTIONS`, `TRACE` and requests with an `Idempotency-Key` header. Other requests are not repeated because the server may have processed them.

## Features

- `ExponentialBackoff.Jitter` randomizes the delay. `DefaultRetryPolicy` shortens each delay by up to 25%.

## Fixes

- `http.Client.CloseIdleConnections` works through every transport. It did nothing.
- `ExponentialBackoff` no longer truncates its delay to whole seconds. `Exp: 1.5` waited 1, 1, 2 and 3 seconds.
