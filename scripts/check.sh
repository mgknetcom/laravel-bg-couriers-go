#!/bin/sh
# Every check this package needs before a push or a release. It runs inside the golang Docker
# image (make check) and in the release workflow. It needs Go and git.
set -eu

STATICCHECK_VERSION=v0.8.2
GOVULNCHECK_VERSION=v1.11.0

step() { printf '\n== %s\n' "$1"; }

step "gofmt"
unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then
	echo "These files need gofmt -w:"
	echo "$unformatted"
	exit 1
fi

step "go mod tidy and verify"
go mod tidy -diff
go mod verify

step "go vet"
go vet ./...

step "staticcheck $STATICCHECK_VERSION"
go run "honnef.co/go/tools/cmd/staticcheck@$STATICCHECK_VERSION" ./...

step "no long dashes (U+2014)"
dash=$(printf '\342\200\224')
if grep -rIl --exclude-dir=.git -e "$dash" . ; then
	echo "Use a hyphen, a colon or commas instead of the long dash."
	exit 1
fi

step "go test -race"
go test -race -cover ./...

step "govulncheck $GOVULNCHECK_VERSION"
go run "golang.org/x/vuln/cmd/govulncheck@$GOVULNCHECK_VERSION" ./...

printf '\nAll checks passed.\n'
