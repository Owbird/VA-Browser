PREFIX ?= $(HOME)/.local
UNIT_DIR ?= $(HOME)/.config/systemd/user
.PHONY: build test lint install uninstall service-install service-uninstall linux-amd64 linux-arm64
build:
	go build -trimpath -o bin/va-browser ./cmd/va-browser
test:
	go test ./...
lint:
	go vet ./...
install: build
	install -Dm755 bin/va-browser $(DESTDIR)$(PREFIX)/bin/va-browser
uninstall:
	rm -f $(DESTDIR)$(PREFIX)/bin/va-browser
service-install:
	install -Dm644 packaging/systemd/va-browser.service $(UNIT_DIR)/va-browser.service
	systemctl --user daemon-reload
	systemctl --user enable --now va-browser.service
service-uninstall:
	systemctl --user disable --now va-browser.service
	rm -f $(UNIT_DIR)/va-browser.service
	systemctl --user daemon-reload
linux-amd64:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o bin/va-browser-linux-amd64 ./cmd/va-browser
linux-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o bin/va-browser-linux-arm64 ./cmd/va-browser
