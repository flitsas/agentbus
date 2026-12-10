VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
REPO    ?= $(shell git remote get-url origin 2>/dev/null | sed -E 's#.*github.com[:/]##; s#\.git$$##')
# Ubicación por defecto de la biblioteca para todo el equipo (se puede cambiar con `agentbus library path`)
LIBRARY ?= ~/.flitAi
# Repo git de la biblioteca del equipo: se clona y se actualiza solo (vacío = sin repo del equipo)
LIBRARY_REPO ?= flitsas/flitai
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.repo=$(REPO) -X agentbus/internal/paths.defaultLibrary=$(LIBRARY) -X agentbus/internal/library.teamRepo=$(LIBRARY_REPO)

.PHONY: build install test dist clean

build:
	go build -ldflags "$(LDFLAGS)" -o bin/agentbus .

# Instala el binario compilado en ~/.local/bin y configura los clientes.
install: build
	# cp + mv: reemplaza el binario aunque haya agentes en marcha usándolo
	mkdir -p $(HOME)/.local/bin && cp bin/agentbus $(HOME)/.local/bin/agentbus.new && mv -f $(HOME)/.local/bin/agentbus.new $(HOME)/.local/bin/agentbus
	$(HOME)/.local/bin/agentbus install

test:
	go vet ./... && go test ./...

# Lo mismo que publica un release (útil para probar sin GitHub).
dist:
	@mkdir -p dist
	@for p in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do \
		os=$${p%/*}; arch=$${p#*/}; ext=; [ $$os = windows ] && ext=.exe; \
		echo "-> $$os/$$arch"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -ldflags "$(LDFLAGS)" -o dist/agentbus_$${os}_$${arch}$$ext . || exit 1; \
	done
	@cd dist && sha256sum agentbus_* > checksums.txt

clean:
	rm -rf bin dist
