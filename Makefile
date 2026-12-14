# Copyright 2026 Marc-Antoine Ruel. All rights reserved.
# Use of this source code is governed under the Apache License, Version 2.0
# that can be found in the LICENSE file.

# Format, verify and test Go sources and the agent index.

.DEFAULT_GOAL := help
.PHONY: custom-gcl fix git-hooks help test verify

# golangci-lint with the module plugins of .custom-gcl.yml. The binary is not
# reproducible, so hash its inputs to know when to rebuild it.
custom-gcl:
	@version=$$(go list -m -f '{{.Version}}' github.com/golangci/golangci-lint/v2) || exit 1; \
	want=$$({ cat .custom-gcl.yml; echo "$$version"; go env GOVERSION; } | git hash-object --stdin); \
	if [ -x custom-gcl ] && [ "$$want" = "$$(cat .custom-gcl.sha 2>/dev/null)" ]; then exit 0; fi; \
	echo 'Building custom-gcl with the module plugins...'; \
	go tool golangci-lint custom --version "$$version" && echo "$$want" > .custom-gcl.sha

verify: custom-gcl
	@go tool release check
	@go mod tidy -diff
	@go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12
	@./custom-gcl run --show-stats=false ./...
	@go test -run '^$$' ./...
	@go tool addlicense -ignore pyproject.toml -ignore '.venv/**' -ignore '.ruff_cache/**' -check .
	@uv run --locked python scripts/lint_binaries.py
	@uv run --locked python scripts/update_agents_file_index.py --check
	@uv run --locked ruff check --quiet scripts
	@uv run --locked ruff format --check --quiet scripts

fix: custom-gcl
	@# Regroup methods first: golangci-lint cannot apply that fix across files.
	@go run github.com/maruel/methodfilecheck/cmd/methodfilecheck@$$(awk '/maruel\/methodfilecheck$$/ {getline; print $$2}' .custom-gcl.yml) -fix ./...
	@./custom-gcl run --show-stats=false --fix ./...
	@./custom-gcl fmt
	@uv run --locked ruff check --quiet --fix scripts
	@uv run --locked ruff format scripts >/dev/null
	@uv run --locked python scripts/update_agents_file_index.py

test:
	@go test -timeout=600s -v -covermode=count -coverprofile coverage.txt -bench=. -benchtime=1x ./...

help:
	@printf '  %-14s - %s\n' 'make help' 'Show available targets'
	@printf '  %-14s - %s\n' 'make fix' 'Format sources and refresh the agent index'
	@printf '  %-14s - %s\n' 'make verify' 'Run static checks without tests'
	@printf '  %-14s - %s\n' 'make test' 'Run tests with coverage and benchmark smoke tests'
	@printf '  %-14s - %s\n' 'make git-hooks' 'Install Git hooks'

git-hooks:
	@./scripts/install-git-hooks.sh
