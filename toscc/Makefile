GO ?= go
RVM ?= ../tinyos-script/build/rvm.exe

.PHONY: build test bench rvm-aot clean

build:
	$(GO) build ./...

test:
	$(GO) test ./...

bench:
	$(GO) run ./cmd/bench -cases tests/cases -rvm "$(RVM)"

rvm-aot:
	$(GO) run ./cmd/aot -o build/rvm-aot.elf -I compat/rvm -I ../tinyos-script/src ../tinyos-script/src/rvm.c

clean:
	rm -rf build
