# vinculum workflow runs in Go (abakuc/vinculum cmd/vinculum, make build); it needs
# no Python interpreter.
VINCULUM ?= ../vinculum/bin/vinculum
GO ?= go
PULUMI ?= pulumi
PROVIDER_BIN ?= /tmp/abakuc-provider-build/pulumi-resource-abakuc
SDK_OUT ?= /tmp/abakuc-sdk-generation

.PHONY: build test schema sdk
build:
	cd provider && $(GO) build -trimpath -o "$(PROVIDER_BIN)" ./cmd/pulumi-resource-abakuc
test:
	cd provider && $(GO) test -race ./... && $(GO) vet ./...
	cd engineering && $(GO) test -race ./...
schema: build
	@test "$$($(PULUMI) version)" = v3.278.0 || (echo "Use pinned Pulumi v3.278.0"; exit 1)
	$(PULUMI) package get-schema "$(PROVIDER_BIN)" > schema.json
sdk: schema
	$(PULUMI) package gen-sdk schema.json --language all --out "$(SDK_OUT)"
	@for language in go nodejs python dotnet java; do cp LICENSE "$(SDK_OUT)/$$language/LICENSE"; done

.PHONY: test-aws
test-aws:
	cd aws && GOWORK=off $(GO) test -race ./... && GOWORK=off $(GO) vet -tags floci ./...

.PHONY: plan status
plan:
	@test -n "$(DATABASE)" -a -n "$(RUN_ID)" -a -n "$(PROVIDERS)" || (echo "Set DATABASE outside source, fresh RUN_ID and installed pinned PROVIDERS"; exit 1)
	$(VINCULUM) workflow plan --database "$(DATABASE)" --id "$(RUN_ID)" --file engineering/session.json --providers "$(PROVIDERS)"
status:
	@test -n "$(DATABASE)" -a -n "$(RUN_ID)"
	$(VINCULUM) workflow status --database "$(DATABASE)" --id "$(RUN_ID)"
