APP_NAME := tengine-panel
VERSION  ?= 1.0.0
LDFLAGS  := -s -w -X main.version=$(VERSION)
DIST_DIR := dist

.PHONY: all test build-linux-amd64 build-linux-arm64 release clean

all: test build-linux-amd64 build-linux-arm64

test:
	go test -v ./...

build-linux-amd64:
	mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/$(APP_NAME)-linux-amd64 ./cmd/panel

build-linux-arm64:
	mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/$(APP_NAME)-linux-arm64 ./cmd/panel

release: all
	cd $(DIST_DIR) && sha256sum $(APP_NAME)-linux-amd64 $(APP_NAME)-linux-arm64 > checksums.txt

clean:
	rm -rf $(DIST_DIR)
