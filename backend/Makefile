# Static Linux binaries. Cross-compile for a Pi with: make GOARCH=arm64
GOARCH ?= amd64
LDFLAGS = -s -w
GO_BUILD = CGO_ENABLED=0 GOOS=linux GOARCH=$(GOARCH) go build -trimpath -ldflags "$(LDFLAGS)"

.PHONY: all web api agent agents vet clean
all: web api agent agents

web:
	cd ../frontend && npm ci && npm run build

api:
	$(GO_BUILD) -o bin/labhub-api-$(GOARCH) ./cmd/labhub-api

agent:
	$(GO_BUILD) -o bin/labhub-agent-$(GOARCH) ./cmd/labhub-agent

# Agent binaries the hub serves to the one-line installer (-agent-dir, default bin/agents).
agents:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/agents/labhub-agent-linux-amd64 ./cmd/labhub-agent
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/agents/labhub-agent-linux-arm64 ./cmd/labhub-agent

vet:
	go vet ./...

clean:
	rm -rf bin
