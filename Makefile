# Checks run locally, not on GitHub Actions. Docker is the only requirement.
GO_IMAGE ?= golang:1.27.5
DOCKER_RUN = docker run --rm -t \
	-v "$(CURDIR)":/src -w /src \
	-v bg-couriers-go-mod:/go/pkg/mod \
	-v bg-couriers-go-build:/root/.cache/go-build \
	-e GOFLAGS=-buildvcs=false \
	$(GO_IMAGE)

.PHONY: check test fmt hooks

## check: everything the pre-push hook and a release need (gofmt, tidy, vet, staticcheck, tests with -race, govulncheck)
check:
	$(DOCKER_RUN) sh scripts/check.sh

## test: only the tests, with the race detector
test:
	$(DOCKER_RUN) go test -race ./...

## fmt: format the code
fmt:
	$(DOCKER_RUN) gofmt -w .

## hooks: run make check before every git push
hooks:
	git config core.hooksPath .githooks
