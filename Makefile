.PHONY: build build-probe build-hub build-probe-arm64 build-hub-arm64 clean

build: build-probe build-hub

build-probe:
	go build -o bin/probe ./cmd/probe

build-hub:
	go build -o bin/hub ./cmd/hub

build-probe-arm64:
	GOOS=linux GOARCH=arm64 go build -o bin/probe-linux-arm64 ./cmd/probe

build-hub-arm64:
	GOOS=linux GOARCH=arm64 go build -o bin/hub-linux-arm64 ./cmd/hub

clean:
	rm -rf bin/
