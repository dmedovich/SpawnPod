.PHONY: test demo test-short vet check-docs check release

test:
	go test ./...
demo:
	@go test -count=1 -v ./tests/demo
test-short:
	go test -short ./...
vet:
	go vet ./...
check-docs:
	@version=$$(cat VERSION) && test -n "$$version" && \
	for file in README.md docs/SPEC.md docs/INSTALL.md docs/RELEASE.md "docs/releases/$$version.md"; do \
		grep -Fq -- "$$version" "$$file" || { echo "Missing $$version in $$file" >&2; exit 1; }; \
	done
check: check-docs test vet
	go mod verify
	git diff --check
release:
	./scripts/release.sh
