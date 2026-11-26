package config

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// SyncConfig — конфигурация режима синхронизации по спецификации
// (PROJECT.md, §17): один постоянный локальный репозиторий
// и произвольное число равноправных удалённых.
type SyncConfig struct {
	Local    LocalConfig `yaml:"local"`     // путь к постоянному локальному репозиторию
	Remotes  []Remote    `yaml:"remotes"`   // произвольное число remote
	Schedule string      `yaml:"schedule"`  // период запуска, например "1h"; опционально
	LogLevel string      `yaml:"log_level"` // опционально: debug/info/warn/error
	Timeout  string      `yaml:"timeout"`   // опционально: таймаут сетевых git-команд
}

// LocalConfig — параметры локального интеграционного репозитория.
type LocalConfig struct {
	Path string `yaml:"path"`
}

// Remote — один удалённый репозиторий.
type Remote struct {
	Name string `yaml:"name"` // имя становится ref-компонентом: refs/remotes/<name>/...
	URL  string `yaml:"url"`
}

// remoteNameRe — допустимые символы имени remote. Имя превращается в компонент
// ref'ов, поэтому применяется часть правил git check-ref-format (см. validateRemoteName).
var remoteNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// LoadSync читает и разбирает конфигурацию режима синхронизации.
// Валидация выполняется отдельно (Validate). Пустой файл — zero-конфиг без ошибки.
func LoadSync(path string) (*SyncConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("чтение конфигурации %s: %w", path, err)
	}
	var c SyncConfig
	if err := yaml.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("разбор конфигурации %s: %w", path, err)
	}
	return &c, nil
}

// Validate проверяет конфигурацию синхронизации.
//
// Ошибки сообщаются с индексом и именем remote, чтобы конфиг легко править.
func (c *SyncConfig) Validate() error {
	if strings.TrimSpace(c.Local.Path) == "" {
		return fmt.Errorf("local.path: обязателен и не может быть пустым")
	}
	if len(c.Remotes) == 0 {
		return fmt.Errorf("remotes: требуется хотя бы один удалённый репозиторий")
	}

	// Имена уникальны без учёта регистра: remote превращается в ref-компонент,
	// а на case-insensitive файловых системах (macOS, Windows) коллизия имён
	// сломала бы refs/remotes/<name>/.
	seen := make(map[string]string, len(c.Remotes))
	for i, r := range c.Remotes {
		if err := validateRemoteName(r.Name); err != nil {
			return fmt.Errorf("remotes[%d]: %w", i, err)
		}
		lower := strings.ToLower(r.Name)
		if first, dup := seen[lower]; dup {
			return fmt.Errorf("remotes[%d].name: дубликат имени %q (без учёта регистра совпадает с %q)", i, r.Name, first)
		}
		seen[lower] = r.Name
		if strings.TrimSpace(r.URL) == "" {
			return fmt.Errorf("remotes[%d].url: обязателен и не может быть пустым (remote %q)", i, r.Name)
		}
	}

	if c.Schedule != "" {
		d, err := time.ParseDuration(c.Schedule)
		if err != nil {
			return fmt.Errorf("schedule: некорректный период %q (пример: 1h, 30m)", c.Schedule)
		}
		if d <= 0 {
			return fmt.Errorf("schedule: период должен быть положительным, получено %q", c.Schedule)
		}
	}
	if c.Timeout != "" {
		d, err := time.ParseDuration(c.Timeout)
		if err != nil {
			return fmt.Errorf("timeout: некорректное значение %q (пример: 15m, 90s)", c.Timeout)
		}
		if d <= 0 {
			return fmt.Errorf("timeout: значение должно быть положительным, получено %q", c.Timeout)
		}
	}
	return nil
}

// validateRemoteName — имя remote становится компонентом ref
// (refs/remotes/<name>/heads/*), поэтому применяется часть правил
// git check-ref-format: без "..", без суффикса .lock, не «heads».
func validateRemoteName(name string) error {
	if name == "" {
		return fmt.Errorf("name: обязателен")
	}
	if !remoteNameRe.MatchString(name) {
		return fmt.Errorf("name: недопустимое имя %q (допустимы латиница, цифры, точка, дефис и подчёркивание; первый символ — буква или цифра)", name)
	}
	if strings.Contains(name, "..") {
		return fmt.Errorf("name: недопустимое имя %q (последовательность \"..\" запрещена)", name)
	}
	if strings.HasSuffix(name, ".lock") {
		return fmt.Errorf("name: недопустимое имя %q (суффикс .lock зарезервирован git'ом)", name)
	}
	if strings.EqualFold(name, "heads") {
		return fmt.Errorf("name: недопустимое имя %q (зарезервированный ref-компонент)", name)
	}
	return nil
}

// Interval возвращает период из Schedule.
// ok=false, если schedule не задан (или не разбирается — корректность проверяет Validate).
func (c *SyncConfig) Interval() (time.Duration, bool) {
	if c.Schedule == "" {
		return 0, false
	}
	d, err := time.ParseDuration(c.Schedule)
	if err != nil || d <= 0 {
		return 0, false
	}
	return d, true
}

// TimeoutDuration возвращает таймаут сетевых git-команд из Timeout,
// либо 0 — значение по умолчанию задаётся на уровне реализации.
func (c *SyncConfig) TimeoutDuration() time.Duration {
	if c.Timeout == "" {
		return 0
	}
	d, err := time.ParseDuration(c.Timeout)
	if err != nil || d <= 0 {
		return 0
	}
	return d
}
