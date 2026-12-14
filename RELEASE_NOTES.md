# Pending roundtrippers release notes

## Breaking changes

- Go 1.27.3 or later is required.
- `Header` stops adding headers once a redirect leaves the domain of the initial request and its subdomains. It used to send credentials such as `Authorization` to any redirect target. Set `AllowCrossDomain` to keep adding headers that are not credentials.
- `RetryPolicy.Backoff` receives the response and returns `false` to give up. A custom policy now handles `Retry-After` itself, with `ParseRetryAfter`.
- `ExponentialBackoff.MaxDuration` includes the upcoming delay. `Retry` returns the last response immediately when the delay exceeds that budget or the context deadline. It used to sleep for as long as `Retry-After` requested.
- `Throttle.TimeAfter` receives the delay since the previous request, not the delay accumulated by all the waiting requests.
- `Log` no longer sets `dur` on the record of the outgoing request.

## Features

- `ParseRetryAfter` parses the `Retry-After` header, to schedule a request after `Retry` gives up.

## Fixes

- `AcceptCompressed` accepts compressed responses without a body: `HEAD`, 204, 304 and empty bodies. They failed with `EOF`.
- `Capture` and `Log` keep the connection writable after a protocol upgrade, such as WebSocket.
- `Capture` and `Log` report a response once when its body is closed more than once.
- `Log` reports the real duration. It always reported about zero with the standard `slog` handlers.
- `Log` redacts the password in the URL.
- `Retry`, `Capture`, `PostCompressed`, `Log` and `Throttle` close the request body in all cases.
- `Retry` no longer retries immediately when `Retry-After` is very large.
- `Throttle` frees the slot of a canceled request. Later requests used to wait for it.
