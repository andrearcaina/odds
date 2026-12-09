.PHONY: build run docker-run docker-logs docker-down docker-clean test fmt fmt-check vet tidy check clean
.PHONY: precommit security-check gitleaks govulncheck gosec trivy-fs trivy-config

build:
	mkdir -p bin
	go build -o bin/odds ./cmd/server

run: build
	ODDS_START_SIDECAR=1 ./bin/odds

docker-run:
	docker compose up --build -d

docker-logs:
	docker compose logs -f

docker-down:
	docker compose down

docker-clean:
	docker compose down --volumes --remove-orphans

test:
	go test ./...

fmt:
	gofmt -w cmd internal

fmt-check:
	test -z "$$(gofmt -l cmd internal)"

vet:
	go vet ./...

tidy:
	go mod tidy

check: fmt-check tidy test vet build

clean:
	rm -rf bin

security-check: gitleaks govulncheck gosec trivy-fs trivy-config

gitleaks:
	gitleaks git --redact --exit-code 1

govulncheck:
	govulncheck ./...

gosec:
	gosec ./...

trivy-fs:
	trivy fs --scanners vuln --severity HIGH,CRITICAL --ignore-unfixed --exit-code 1 .

trivy-config:
	trivy config --severity HIGH,CRITICAL --exit-code 1 .

precommit: check security-check
