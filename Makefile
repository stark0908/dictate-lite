GO ?= go
CMAKE ?= cmake
PYTHON ?= python3

.DEFAULT_GOAL := build
.PHONY: build stage install uninstall test

build:
	$(CMAKE) -S fcitx-addon -B build/addon -DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_LIBDIR=lib
	$(CMAKE) --build build/addon
	$(GO) build -o build/groq-dictate-direct .

stage: build
	$(CMAKE) --install build/addon --prefix "$(CURDIR)/build/stage"

install: stage
	$(PYTHON) setup/desktop.py install

uninstall:
	$(PYTHON) setup/desktop.py uninstall

test: stage
	$(GO) vet ./...
	$(PYTHON) tests/integration/run.py --go "$(GO)"
