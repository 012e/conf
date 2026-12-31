default:
    @just --list

# Build the conf binary into dist/
build:
    go build -trimpath -o dist/conf .

# Install conf into $GOBIN / $GOPATH/bin
install:
    go install -trimpath .

# Run conf with arguments
run *args:
    go run . {{args}}

# Run unit tests with race detector
test *args='./...':
    go test -race -count=1 {{args}}

# Run hermetic binary/PTY/dbusmock integration tests with race detector
integration *args='./tests/integration/...':
    go test -race -count=1 {{args}}

# Run architecture checks
arch:
    go tool arch-go

# Build and run the Docker E2E test suite
e2e:
    docker build -f Dockerfile.e2e -t conf-e2e .
    docker run --rm conf-e2e

# Run golangci-lint
lint:
    golangci-lint run

# Verify go.mod and go.sum are tidy
tidy-check:
    go mod tidy -diff

# Tidy go.mod and go.sum
tidy:
    go mod tidy

# Run all CI checks (unit tests, lint, tidy check)
check: test lint tidy-check

# Remove build artifacts
clean:
    rm -rf dist
