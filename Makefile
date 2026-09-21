GO ?= go
BUILD_FLAGS := -tags sqlite_fts5
LINK_FLAGS :=
ifeq ($(shell uname -s),Darwin)
# Go 1.22's internal linker can produce Mach-O files rejected by newer macOS.
LINK_FLAGS := -ldflags=-linkmode=external
endif

.PHONY: build run test vet eval
build:
	$(GO) build $(BUILD_FLAGS) $(LINK_FLAGS) -o bin/telelamabot ./cmd/bot
run:
	$(GO) run $(BUILD_FLAGS) $(LINK_FLAGS) ./cmd/bot
test:
	$(GO) test -race -timeout 90s $(BUILD_FLAGS) $(LINK_FLAGS) ./...
vet:
	$(GO) vet $(BUILD_FLAGS) ./...
eval:
	$(GO) run $(BUILD_FLAGS) $(LINK_FLAGS) ./cmd/eval $(EVAL_ARGS)
