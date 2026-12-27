# Contributing

Thanks for your interest in improving `at`. This guide covers the local workflow.

## Prerequisites

- Go 1.26 or newer
- (Optional) [golangci-lint](https://golangci-lint.run/) v2 for linting
- (Optional) Docker, to build the container image

## Common tasks

A [`Makefile`](Makefile) wraps the everyday commands:

```sh
make build   # compile all packages
make test    # go test -race -cover ./...
make cover   # tests, fails if coverage is below the minimum
make mutation  # mutation tests; run `make install-gremlins` once before
make vet     # go vet ./...
make fmt     # gofmt -w on all Go sources
make example # test the example project
make lint    # golangci-lint run
make tidy    # go mod tidy && go mod vendor
make docker  # build the Docker image
```

Before opening a pull request, make sure `make build`, `make cover`, `make mutation`, `make example`, and `make lint` all pass. CI runs the same checks.

The storage tests use SQLite. CI also runs them on PostgreSQL. To do the same locally, set `TEST_POSTGRES_DSN`; every test uses its own schema and removes it afterwards:

```sh
docker run -d --rm -p 5432:5432 -e POSTGRES_PASSWORD=test postgres:17
TEST_POSTGRES_DSN="host=localhost user=postgres password=test dbname=postgres sslmode=disable" go test ./pkg/storage
```

The minimums for coverage (`COVERAGE_MIN` in the `Makefile`) and mutation testing (`.gremlins.yaml`) are 90% and 85%. They must not be lowered.

## Project layout

- `cmd/` — entry points (backtesting, histdata import, IG and Coinbase runners)
- `pkg/broker` — the `Broker` interface and implementations; `pkg/paperwallet` simulates fills
- `pkg/strategy` — the `Strategy` interface and example strategies
- `pkg/trader` — the orchestrator connecting brokers and strategies
- `pkg/storage` — GORM implementations of the trader's repository interfaces
- `pkg/indicator` — the `Indicator` interface and implementations
- `pkg/{chart,pricing}` — chart rendering and price calculations
- `pkg/{ohlc,tick,eo,...}` — supporting libraries
- `internal/env` — reads the settings of the programs in `cmd/`
- `examples/custom-strategy` — a separate Go module that uses `at` like any other project

Everything in `pkg/` can be used by other projects and must not import `internal/`.

## Adding a strategy

1. Create a package under `pkg/strategy/<name>` with a type that implements the [`Strategy`](pkg/strategy/strategy.go) interface. [`pkg/strategy/rsi`](pkg/strategy/rsi) is a good template.
2. Add a name constant to [`pkg/strategy/strategy.go`](pkg/strategy/strategy.go).
3. Wire the new name into the `switch` in [`cmd/backtesting/main.go`](cmd/backtesting/main.go) so it can be selected via `STRATEGY`.
4. Add a `_test.go` file covering the decision logic.

## Adding an indicator

Implement the [`Indicator`](pkg/indicator/indicator.go) interface in a new package under `pkg/indicator/<name>`, and add tests. Existing indicators wrap [TA-Lib](https://pkg.go.dev/ta-lib.github.io/go) and are good references.

## Style

- Log with the standard library `log/slog`, not third-party loggers.
- Keep library code free of `log.Fatal`/`os.Exit`; return errors instead, and reserve `panic` for unreachable invariants.
- Run `make fmt` before committing.
