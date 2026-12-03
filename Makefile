CC      ?= cc
CFLAGS  ?= -std=c99 -Wall -Wextra -Werror -O2 -Iui/include -Iui/vendor/clay
GO      ?= go
PREFIX  ?= /usr/local
BIN_DIR := bin

CLAY_H        := ui/vendor/clay/clay.h
CLAY_SDL3_C   := ui/vendor/clay/clay_renderer_SDL3.c
UI_SRCS       := $(wildcard ui/src/*.c)

# Detect LuaJIT first, fallback to Lua 5.4
LUA_PKG := $(shell pkg-config --exists luajit && echo luajit || (pkg-config --exists lua5.4 && echo lua5.4 || echo lua))
SDL3_TTF_PKG := $(shell pkg-config --exists sdl3-ttf && echo sdl3-ttf || (pkg-config --exists SDL3_ttf && echo SDL3_ttf || echo sdl3-ttf))

.PHONY: all daemon ui vendor-clay test test-daemon test-lua cross-daemon e2e install uninstall clean check-ui-deps

all: daemon ui

$(BIN_DIR):
	mkdir -p $(BIN_DIR)

daemon: $(BIN_DIR)
	cd daemon && $(GO) build -o ../$(BIN_DIR)/harnessd ./cmd/harnessd

vendor-clay:
	curl -fsSL https://raw.githubusercontent.com/nicbarker/clay/main/clay.h -o $(CLAY_H)
	curl -fsSL https://raw.githubusercontent.com/nicbarker/clay/main/renderers/SDL3/clay_renderer_SDL3.c -o $(CLAY_SDL3_C)

check-ui-deps:
	@test -f $(CLAY_H) || { echo "Missing $(CLAY_H). Run 'make vendor-clay' or copy manually."; exit 1; }
	@test -f $(CLAY_SDL3_C) || { echo "Missing $(CLAY_SDL3_C). Run 'make vendor-clay' or copy manually."; exit 1; }
	@pkg-config --exists sdl3 || { echo "Missing pkg-config 'sdl3'."; exit 1; }
	@pkg-config --exists $(SDL3_TTF_PKG) || { echo "Missing pkg-config 'sdl3-ttf' / 'SDL3_ttf'. Install SDL3_ttf."; exit 1; }
	@pkg-config --exists $(LUA_PKG) || { echo "Missing pkg-config '$(LUA_PKG)' (luajit or lua5.4)."; exit 1; }

ui: $(BIN_DIR) check-ui-deps
	@test -n "$(UI_SRCS)" || { echo "No C sources in ui/src/ yet."; exit 1; }
	$(CC) $(CFLAGS) $(UI_SRCS) \
		$$(pkg-config --cflags --libs sdl3 $(SDL3_TTF_PKG) $(LUA_PKG)) \
		-lm -o $(BIN_DIR)/harness-ui

test: test-daemon test-lua

test-daemon:
	cd daemon && $(GO) test -count=1 -race ./... && $(GO) vet ./...

test-lua:
	@if command -v luajit >/dev/null 2>&1; then \
		for f in $$(find ui/lua -name '*.lua'); do luajit -bl "$$f" >/dev/null || exit 1; done; \
		echo "LuaJIT syntax check OK"; \
		luajit ui/lua/test_smoke.lua; \
	elif command -v luac >/dev/null 2>&1; then \
		for f in $$(find ui/lua -name '*.lua'); do luac -p "$$f" || exit 1; done; \
		echo "Lua syntax check OK"; \
	else \
		echo "Skipping Lua check: no luajit or luac found"; \
	fi

cross-daemon:
	cd daemon && GOOS=windows GOARCH=amd64 $(GO) build ./...
	cd daemon && GOOS=darwin GOARCH=arm64 $(GO) build ./...
	@echo "Cross-platform daemon build OK (windows/amd64, darwin/arm64)"

e2e: all
	bash bash/e2e_test.sh

install: all
	install -d "$(DESTDIR)$(PREFIX)/bin" "$(DESTDIR)$(PREFIX)/share/harness/lua"
	install -m 755 $(BIN_DIR)/harnessd "$(DESTDIR)$(PREFIX)/bin/harnessd"
	install -m 755 $(BIN_DIR)/harness-ui "$(DESTDIR)$(PREFIX)/bin/harness-ui"
	cp -R ui/lua/. "$(DESTDIR)$(PREFIX)/share/harness/lua/"

uninstall:
	rm -f "$(DESTDIR)$(PREFIX)/bin/harnessd" "$(DESTDIR)$(PREFIX)/bin/harness-ui"
	rm -rf "$(DESTDIR)$(PREFIX)/share/harness/lua"

clean:
	rm -rf $(BIN_DIR)
