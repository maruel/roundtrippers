# File index

Generated from first-line comments by `scripts/update_agents_file_index.py`. Do not edit below the heading.

- `.custom-gcl.yml`: Build the golangci-lint binary with the shared project linters.
- `.github/workflows/ci.yml`: Run Ubuntu checks, coverage and separate CodeQL analysis.
- `.github/workflows/release-start.yml`: Publish the Go module through the shared maruel/release workflow after push CI.
- `.golangci.yml`: Static analysis and formatting rules for the Go code.
- `AGENTS.md`: Working in roundtrippers
- `Makefile`: Format, verify and test Go sources and the agent index.
- `README.md`: RoundTrippers
- `RELEASE_NOTES.md`: Pending roundtrippers release notes
- `accept_compressed.go`: Negotiate and decode compressed HTTP responses.
- `accept_compressed_test.go`: Test compressed-response negotiation and decoding.
- `capture.go`: Capture HTTP requests and responses for replay.
- `capture_test.go`: Test HTTP request and response capture.
- `example_test.go`: Demonstrate HTTP transport composition.
- `header.go`: Add configured headers to HTTP requests.
- `header_test.go`: Test configured HTTP request headers.
- `log.go`: Log HTTP requests and responses.
- `log_test.go`: Test HTTP request and response logs.
- `post_compressed.go`: Compress HTTP request bodies.
- `post_compressed_test.go`: Test compressed HTTP request bodies.
- `pyproject.toml`: Locked Python development tools and repository script checks.
- `request_id.go`: Assign HTTP request identifiers.
- `request_id_test.go`: Test HTTP request identifiers.
- `retry.go`: Retry HTTP requests after transient failures.
- `retry_test.go`: Test HTTP retries after transient failures.
- `roundtrippers.go`: Compose HTTP transports with reusable request and response middleware.
- `roundtrippers_test.go`: Test contracts shared by all the transports.
- `scripts/check-staged.sh`: Checks that the staged snapshot has a current file index.
- `scripts/install-git-hooks.sh`: Configures this checkout to run the repository's versioned Git hooks.
- `scripts/lint_binaries.py`: Lint git-tracked files for unexpected binary data and executable files.
- `scripts/update_agents_file_index.py`: AGENTS_INDEX.md generation, first-line topic validation
- `throttle.go`: Throttle HTTP request rates.
- `throttle_test.go`: Test HTTP request rate throttling.
