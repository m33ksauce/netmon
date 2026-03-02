.PHONY: build build-probe build-hub build-probe-arm64 build-hub-arm64 clean \
       deploy-hub docker-hub kind-cluster k8s-up k8s-down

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

# --- Deploy ---

deploy-hub:
	./deploy/deploy-hub.sh

# --- Kubernetes (kind) ---

docker-hub:
	docker build -f deploy/k8s/Dockerfile.hub -t netmon-hub:latest .

kind-cluster:
	kind create cluster --name netmon --config deploy/k8s/kind-config.yaml

k8s-up: docker-hub
	kind load docker-image netmon-hub:latest --name netmon
	kubectl apply -f deploy/k8s/namespace.yaml
	kubectl apply -f deploy/k8s/nats.yaml
	kubectl apply -f deploy/k8s/hub.yaml
	kubectl apply -f deploy/k8s/prometheus.yaml
	kubectl apply -f deploy/k8s/grafana.yaml

k8s-down:
	kind delete cluster --name netmon
