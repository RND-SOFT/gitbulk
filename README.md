# Gitbulk

<p align="center">
  <a href="README.en.md">English</a> |
  <a href="README.md">Русский</a> 
</p>

Gitbulk — консольная утилита для ДВУСТОРОННЕЙ синхронизации нескольких git-репозиториев:
новые ветки, коммиты, теги и удаления расходятся по всем remote,
независимые изменения одной ветки из разных репозиториев объединяются
автоматически. Ставится одним бинарником. Хостинг
может быть любым: gitbulk видит в нём обычный remote и не использует
платформенные API. История не перезаписывается: ни один успешно полученный
коммит не теряется.

- **Ничего не теряется.** Интеграция — только merge и fast-forward;
  force push запрещён, перезапись истории — ошибка.
- **Любые платформы, любое число remote.** GitHub, GitLab, GitFlic, GitVerse,
  self-hosted — для утилиты это просто git-remote; платформенной логики нет.
- **Без базы данных.** Всё состояние синхронизации хранится в служебном git-репозитории в `workdir`.
- **Статический бинарник.** Чистый Go без cgo, ~6 МБ (linux/amd64);
  нужны только git ≥ 2.38 и штатная git-авторизация.

Пример конфига:

```yaml
# gitbulk.yml — двусторонняя синхронизация репозитория между несколькими хостингами
repositories:
  - git: https://br.rnds.pro/ruby/gitbulk.git
    mirrors:
      - git@github.com:RND-SOFT/gitbulk.git
      - git@gitflic.ru:rndsoft/gitbulk.git
      - git@gitverse.ru:rndsoft/gitbulk.git
```

```bash
gitbulk   # один проход: ветки, теги и удаления разошлись по всем remote
```

## Требования

- git ≥ 2.38 (используется `git merge-tree --write-tree`);
- авторизация — штатная git (ssh-agent, credentials из окружения
  пользователя); утилита не хранит секреты и не настраивает доступ сама.

## Установка

Через `go install` (нужен Go 1.27+):

```bash
go install github.com/RnD-Soft/gitbulk/cmd/gitbulk@latest
```

Готовый бинарник — из GitHub-релиза
([RND-SOFT/gitbulk/releases](https://github.com/RND-SOFT/gitbulk/releases)):

```bash
curl -fsSL https://github.com/RND-SOFT/gitbulk/releases/latest/download/gitbulk-linux-amd64 -o gitbulk
chmod +x gitbulk
sudo mv gitbulk /usr/local/bin/
```

## Быстрый старт

```bash
# 1. Опишите цели — что с чем синхронизировать
cat > gitbulk.yml <<'EOF'
workdir: repos
twoway: true
repositories:
  - git: git@github.com:RND-SOFT/gitbulk.git
    mirrors:
      - git@gitflic.ru:rndsoft/gitbulk.git
EOF

# 2. Пробный прогон: fetch и локальная интеграция выполняются,
#    в remote ничего не отправляется
gitbulk --dryrun

# 3. Рабочий запуск — один проход по всем целям, затем утилита завершается
gitbulk
```

## Запуск

```bash
gitbulk                                            # конфигурация ./gitbulk.yml
gitbulk --config /etc/gitbulk/gitbulk.yml
gitbulk --dryrun                                   # ничего не отправлять в remote
GITBULK_CONFIG='{"repositories": [{"git": "git@github.com:RND-SOFT/gitbulk.git", "mirrors": ["git@gitflic.ru:rndsoft/gitbulk.git"]}]}' gitbulk
```

Конфигурация — файл (`--config`) либо JSON (в переменной окружения
`GITBULK_CONFIG`; флаг `--config` тоже принимает JSON вместо пути).

| Флаг       | ENV              | Значение                                                                                 |
| ---------- | ---------------- | ---------------------------------------------------------------------------------------- |
| `--config` | `GITBULK_CONFIG` | путь к gitbulk.yml (по умолчанию `./gitbulk.yml`) или JSON                               |
| `--dryrun` | `GITBULK_DRYRUN` | ничего не отправлять в remote (ENV — толерантный bool: true/yes/y/1/on/t)                |
| `--debug`  | `LOG_LEVEL`      | `--debug` — отладочное логирование; `LOG_LEVEL` задаёт уровень: debug, info, warn, error |
| `--version`|                  | напечатать версию gitbulk и завершиться (вывод — как у команды `version`)                |
|           | `GITBULK_REPOS`  | выставляется утилитой: абсолютный путь `workdir` — для внешних скриптов и хуков          |

Приоритет: явный флаг > переменная окружения > конфигурация > значение
по умолчанию. Уровень логирования: `--debug`/`LOG_LEVEL` перекрывает
`log_level` конфигурации.

Логи цветные, если вывод идёт в терминал (TTY): старт цели — коричневый,
итоги (report) — ярко-зелёные, ошибки — красные, атрибуты `[цель=…]` —
тёмно-серые. `NO_COLOR=1` отключает цвет; при перенаправлении в файл/пайп
цвета не используются.

Коды возврата: 0 — все цели обработаны; 1 — есть цели с ошибками (в том
числе `PARTIAL_SUCCESS` цикла); 2 — ошибка использования (неизвестный флаг,
мусорная ENV), конфигурации или окружения (конфиг не читается или невалиден,
нельзя создать `workdir`, git непригоден). В последнем случае цели не
обрабатываются.

## Конфигурация (gitbulk.yml)

Пример с комментариями — [gitbulk.yml.example](gitbulk.yml.example).

```yaml
workdir: repos       # каталог интеграционных репозиториев; необязательное, по умолчанию "repos"
twoway: true         # режим по умолчанию для всех целей; необязательное, по умолчанию true
log_level: info      # debug, info (по умолчанию), warn, error
timeout: 1m          # таймаут сетевых git-команд; по умолчанию 15m
repositories:        # цели синхронизации — всегда список, даже из одного элемента
  - git: https://br.rnds.pro/ruby/gitbulk.git # адрес репозитория
    twoway: false    # режим данной цели; иначе — `twoway` верхнего уровня
    mirrors:
      - git@github.com:RND-SOFT/gitbulk.git
      - git@gitflic.ru:rndsoft/gitbulk.git
      - git@gitverse.ru:rndsoft/gitbulk.git
  - git: git@br.rnds.pro:ruby/worker_killer.git
    mirrors:
      - git@gitflic.ru:rndsoft/worker-killer.git
```

## Цели

gitbulk всегда работает со списком целей `repositories`, даже если в нём
один элемент. Цели обрабатываются по очереди и независимо: ошибка одной
цели не останавливает остальные; в конце печатается сводка по всем целям.

## Цикл двусторонней синхронизации

fetch всех remote → классификация изменений относительно baseline-refs
→ объединение независимых изменений одной ветки (merge, fast-forward)
→ распространение согласованных удалений → push по-веточно
→ синхронизация и восстановление тегов (теги никогда не удаляются)
→ подтверждение фактического состояния → обновление baseline только при подтверждении всеми N remote
→ отчёт.

## Сборка

```bash
make build          # ./gitbulk — отладочная сборка (можно dlv)
make release        # ./gitbulk — оптимизированная сборка (-trimpath)
make test           # тесты: go test ./cmd/... ./internal/...
# или
go build -o gitbulk ./cmd/gitbulk
```

## Зеркала

[![Github](https://lysander.rnds.pro/api/v1/badgen/github/@RND-SOFT/green?icon=git&label=Github)](https://github.com/RND-SOFT/gitbulk)
[![Gitflic](https://lysander.rnds.pro/api/v1/badgen/github/@RNDSOFT/blue?icon=git&label=Gitflic)](https://gitflic.ru/project/rndsoft/gitbulk)
[![Gitverse](https://lysander.rnds.pro/api/v1/badgen/github/@RNDSOFT/purple?icon=git&label=Gitverse)](https://gitverse.ru/rndsoft/gitbulk)

## Документация

- [IDEA.md](IDEA.md) — краткая спецификация: принципы, инварианты, модель данных.
