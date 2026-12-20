# Copyright 2026 Marc-Antoine Ruel. All rights reserved.
# Use of this source code is governed under the Apache License, Version 2.0
# that can be found in the LICENSE file.

# Format, verify and test Go sources and the agent index.

.DEFAULT_GOAL := help
.DELETE_ON_ERROR:

GCL := custom-gcl$(if $(filter Windows_NT,$(OS)),.exe)

.PHONY: fix git-hooks help test verify

# Build the linter with its plugins.
$(GCL): .custom-gcl.yml Makefile go.mod
	@version=$$(go list -m -f '{{.Version}}' github.com/golangci/golangci-lint/v2) && \
		go tool golangci-lint custom --version "$$version"

# custom-gcl run also checks the gofmt and goimports formatters configured in
# .golangci.yml.
verify: $(GCL)
	@go tool release check
	@go mod tidy -diff
	@go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12
	@./$(GCL) config verify
	@./$(GCL) run --show-stats=false ./...
	@go tool addlicense -ignore pyproject.toml -ignore '.venv/**' -ignore '.ruff_cache/**' -check .
	@uv run --locked ruff check --quiet scripts
	@uv run --locked ruff format --check --quiet scripts
	@go tool shfmt -d $$(git ls-files '*.sh' 'scripts/hooks/*')
	@python3 scripts/lint_binaries.py
	@python3 scripts/update_agents_file_index.py --check

fix: $(GCL)
	@go mod tidy
	@# The standalone fixer can move methods across files.
	@go run github.com/maruel/methodfilecheck/cmd/methodfilecheck@$$(awk '/maruel\/methodfilecheck$$/ {getline; print $$2}' .custom-gcl.yml) -fix ./...
	@./$(GCL) run --show-stats=false --fix ./...
	@./$(GCL) fmt
	@uv run --locked ruff check --quiet --fix scripts
	@uv run --locked ruff format scripts >/dev/null
	@go tool shfmt -w $$(git ls-files '*.sh' 'scripts/hooks/*')
	@python3 scripts/update_agents_file_index.py

test:
	@go test -covermode=count -coverprofile coverage.txt -bench=. -benchtime=1x ./...

help:
	@printf '  %-14s - %s\n' 'make help' 'Show available targets'
	@printf '  %-14s - %s\n' 'make fix' 'Format sources and refresh the agent index'
	@printf '  %-14s - %s\n' 'make verify' 'Run static checks without tests'
	@printf '  %-14s - %s\n' 'make test' 'Run tests with coverage and benchmark smoke tests'
	@printf '  %-14s - %s\n' 'make git-hooks' 'Install Git hooks'

git-hooks:
	@./scripts/install-git-hooks.sh
