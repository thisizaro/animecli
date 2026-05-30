# animecli Makefile — builds for Linux, macOS, Windows

APP     := animecli
GOFILES := $(wildcard *.go)

.PHONY: all linux mac windows clean install

all: linux mac windows

linux:
	GOOS=linux   GOARCH=amd64 go build -ldflags="-s -w" -o dist/$(APP)-linux-amd64   .
	GOOS=linux   GOARCH=arm64 go build -ldflags="-s -w" -o dist/$(APP)-linux-arm64   .

mac:
	GOOS=darwin  GOARCH=amd64 go build -ldflags="-s -w" -o dist/$(APP)-macos-amd64   .
	GOOS=darwin  GOARCH=arm64 go build -ldflags="-s -w" -o dist/$(APP)-macos-arm64   .

windows:
	GOOS=windows GOARCH=amd64 go build -ldflags="-s -w" -o dist/$(APP)-windows.exe   .

current:
	go build -ldflags="-s -w" -o $(APP) .

install: current
	install -m755 $(APP) /usr/local/bin/$(APP)
	@echo "Installed to /usr/local/bin/$(APP)"

clean:
	rm -rf dist/ $(APP) $(APP).exe
