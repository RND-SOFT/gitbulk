# Makefile gitbulk — обычные цели для разработчика и пользователя.
# (Прокси/песочница здесь не учитывается: локальная сборка предполагает
# настроенный доступ к модулям Go.)
#
# Версия НЕ передаётся ldflags: она читается из internal/version/VERSION
# через go:embed (гайд guides/VERSIONING.md). ldflags внедряют только
# метаданные сборки (коммит, время, версия Go).

BINARY := gitbulk
PKG    := ./cmd/gitbulk
PKGS   := ./cmd/... ./internal/...

# Метаданные сборки. Приоритет: переменная окружения → shell-команда → "unknown".
GIT_COMMIT ?= $(shell git rev-parse HEAD 2>/dev/null || echo "unknown")
BUILD_TIME ?= $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")
GOVERSION  := $(shell go env GOVERSION 2>/dev/null || echo "unknown")

LDFLAGS := \
	-X github.com/RnD-Soft/gitbulk/internal/version.GitCommit=$(GIT_COMMIT) \
	-X github.com/RnD-Soft/gitbulk/internal/version.BuildTime=$(BUILD_TIME) \
	-X github.com/RnD-Soft/gitbulk/internal/version.GoVersion=$(GOVERSION)

.PHONY: all build release test vet fmt tidy clean

all: build

## build — отладочная сборка gitbulk (оптимизации выключены, можно dlv)
build:
	go build -gcflags="all=-N -l" -ldflags "$(LDFLAGS)" -o $(BINARY) $(PKG)

## release — оптимизированная сборка без отладочной информации (-trimpath)
release:
	go build -trimpath -ldflags "-s -w $(LDFLAGS)" -o $(BINARY) $(PKG)

## test — прогнать все тесты
test:
	go test $(PKGS)

## vet — статический анализ
vet:
	go vet $(PKGS)

## fmt — отформатировать исходники gofmt'ом
fmt:
	gofmt -l -w cmd internal

## tidy — привести go.mod/go.sum в соответствие импортам
tidy:
	go mod tidy

## clean — удалить артефакты сборки
clean:
	rm -f $(BINARY)
	rm -rf dist
