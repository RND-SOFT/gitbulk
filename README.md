# Gitbulk

Консольная утилита для зеркалирования git-репозиториев.

## Usage

```bash
$ gitbulk --help

Usage: gitbulk [options] 
        --config=./gitbulk.yml       ENV[GITBULK_CONFIG]      Path to configuration file
        --dryrun                     ENV[GITBULK_DRYRUN]      Dry Run
        --debug                      ENV[LOG_LEVEL]           Verbose logs. ENV values: debug, info, warn, error
```

### Configuration

```yaml
workdir: repositories
repositories:
  - git: git@br.rnds.pro:ruby/lusnoc.git
    mirrors:
      - git@gitflic.ru:rndsoft/lusnoc.git
      - git@github.com:RND-SOFT/lusnoc.git
```

## Отличия Go-версии от ruby (legacy-режим)

Legacy-режим (запуск без подкоманды или `gitbulk mirror`, конфигурация
`gitbulk.yml`) сохраняет CLI, флаги, ENV и формат конфигурации ruby-версии.
Осознанные отличия:

- теги доставляются: кроме `git push --all` выполняется `git push --tags`
  (ruby в simple-режиме теги не отправлял) — зеркало без тегов бессмысленно;
  перезапись существующего тега с другим OID не выполняется (отказ);
- зеркала обрабатываются в порядке конфигурации, а не в случайном
  (ruby: `mirrors.shuffle`) — прогоны детерминированы;
- записи обрабатываются в порядке конфигурации (ruby перемешивала
  `repositories.shuffle`);
- `--dryrun` выполняет только чтения (fetch/clone — как в ruby) и не
  выполняет push: команды push печатаются с префиксом `DRYRUN`;
- URL источника без «:» больше не приводит к ошибке записи: имя каталога
  берётся из самого пути, в лог пишется предупреждение (ruby-версия
  здесь падала);
- переменная окружения `GITBULK_REPOS` выставляется в абсолютный путь
  `workdir` (ruby меняла каталог процесса и клала туда `Dir.getwd`):
  каталог процесса больше не меняется;
- ошибки отдельного зеркала не прерывают запись: остальные зеркала и записи
  обрабатываются дальше, итоговая сводка перечисляет ошибки записей.

## Installation

```ruby
gem 'gitbulk'
```

And then execute:

```bash
$ bundle install
```

Or install it yourself as:

```bash
$ gem install gitbulk
```


