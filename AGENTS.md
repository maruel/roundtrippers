# Working in roundtrippers

Install Go, Python 3.12 or later and uv. Run scripts with `python3` and ruff with `uv run --locked`.
Use `make help` to discover targets. Run `make fix`, `make verify`,
and `make test` before committing. Install versioned hooks with `make git-hooks`.
`make test` runs tests with coverage and benchmark smoke tests.

When changing user-visible behavior, record the outcome and any upgrade steps
in [RELEASE_NOTES.md](RELEASE_NOTES.md) in the same change. Preview a release
with `go tool release preview vX.Y.Z`.

## File index

[AGENTS_INDEX.md](AGENTS_INDEX.md) maps source files to their topics; nested
`AGENTS_INDEX.md` files cover large subdirectories. Read it to choose which files to open
before you list directories or search the repository.
