# Makefile gitbulk — обычные цели для разработчика и пользователя.
# (Прокси/песочница здесь не учитывается: локальная сборка предполагает
# настроенный доступ к модулям Go.)

BINARY := gitbulk
PKG    := ./cmd/gitbulk
PKGS   := ./cmd/... ./internal/...

.PHONY: all build test vet fmt tidy clean

all: build

## build — собрать бинарник gitbulk
build:
	go build -o $(BINARY) $(PKG)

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
