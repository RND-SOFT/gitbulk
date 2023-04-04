# Gitbulk

Консольная утилита для серкалирования git-репозиториев.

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


