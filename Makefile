.PHONY: help ci staticcheck package test race crosscheck full

help:
	@echo 'make ci          Build, vet, lint, run short checks and test the module zip'
	@echo 'make staticcheck Check the host and compiled child with Staticcheck'
	@echo 'make package     Test installation from the committed tree (HEAD)'
	@echo 'make test        Run the full Go test suite'
	@echo 'make race        Run shared-state tests under the race detector'
	@echo 'make crosscheck  Compare search modes on the compiled scenarios'
	@echo 'make full        Run all of the above locally (can take hours)'

# Keep this list explicit. Even -short builds the compiled test suites.
ci:
	go mod verify
	go mod tidy -diff
	go build ./...
	go vet ./...
	go vet -tags schedtest_ssa ./...
	$(MAKE) staticcheck
	CGO_ENABLED=0 GOOS=linux GOARCH=386 go build ./...
	CGO_ENABLED=0 GOOS=linux GOARCH=386 go build -tags schedtest_ssa ./...
	go test -short -timeout 5m ./machine ./native ./linear ./protocol ./transport ./internal/search/... ./internal/contract ./internal/gosource
	$(MAKE) package

# Combine both builds so code used only by the child counts as live.
# The compiler and model fixtures include deliberately broken programs.
STATICCHECK = go run honnef.co/go/tools/cmd/staticcheck@v0.8.2
staticcheck:
	@set -e; packages=$$(go list -tags=release ./...); \
	packages=$$(printf '%s\n' "$$packages" | grep -Ev '/internal/(compilertest|modeltest)(/|$$)'); \
	printf '%s\n' 'host: -tags=release' 'child: -tags=release,schedtest_ssa' | \
		$(STATICCHECK) -matrix $$packages

package:
	@set -eu; dir=$$(mktemp -d); trap 'rm -rf "$$dir"' EXIT; \
	git archive -o "$$dir/source.tar" HEAD; \
	mkdir "$$dir/src"; tar -xf "$$dir/source.tar" -C "$$dir/src"; \
	cd "$$dir/src"; go mod download; \
	go test -count=1 -tags release -timeout 5m ./internal/releasetest

test:
	go test -timeout 1h ./...

race:
	CGO_ENABLED=1 go test -race -timeout 2h . ./internal/search ./internal/modeltest

crosscheck:
	go test -tags crosscheck -timeout 1h . ./internal/modeltest ./examples/...

full:
	$(MAKE) ci
	$(MAKE) test
	$(MAKE) race
	$(MAKE) crosscheck
