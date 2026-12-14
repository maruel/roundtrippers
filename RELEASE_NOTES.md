# Pending roundtrippers release notes

## Features

- `ExponentialBackoff.Jitter` randomizes the delay. `DefaultRetryPolicy` shortens each delay by up to 25%.

## Fixes

- `http.Client.CloseIdleConnections` works through every transport. It did nothing.
- `ExponentialBackoff` no longer truncates its delay to whole seconds. `Exp: 1.5` waited 1, 1, 2 and 3 seconds.
