// Package config — загрузка и проверка конфигурации gitbulk.
//
// Поддерживаются два формата:
//   - legacy (gitbulk.yml) — полная совместимость с ruby-версией;
//   - sync (gitbulk.sync.yml) — режим синхронизации по спецификации (PROJECT.md, §17).
//
// Неизвестные поля в обоих форматах игнорируются (обратная совместимость).
package config

import (
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// LegacyConfig — конфигурация legacy-режима зеркалирования (gitbulk.yml),
// полностью совместимая с ruby-версией утилиты.
type LegacyConfig struct {
	// Workdir — рабочий каталог, в котором клонируются и хранятся зеркала.
	Workdir string `yaml:"workdir"`
	// Repositories — список репозиториев для зеркалирования.
	// Может быть пустым: «нечего делать» — валидная конфигурация.
	Repositories []LegacyRepo `yaml:"repositories"`
}

// LegacyRepo — источник (git) и его зеркала (mirrors).
type LegacyRepo struct {
	Git     string       `yaml:"git"`     // origin: scp-подобный синтаксис или URL
	Mirrors []string     `yaml:"mirrors"` // может отсутствовать/быть пустым — тогда только fetch
	TwoWay  TolerantBool `yaml:"twoway"`  // yaml-bool ИЛИ строка 'true'/'yes' (ruby-формат)
}

// UnmarshalYAML — разбор с точным указанием пути до ошибочного поля
// (например, repositories[1].twoway). Неизвестные поля игнорируются.
func (c *LegacyConfig) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("ожидался объект (отображение ключей), получен %s (строка %d)", nodeKind(node.Kind), node.Line)
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, val := node.Content[i], node.Content[i+1]
		switch key.Value {
		case "workdir":
			if err := val.Decode(&c.Workdir); err != nil {
				return fmt.Errorf("workdir: %w", err)
			}
		case "repositories":
			if val.Tag == "!!null" {
				continue // repositories: без значения — пустой список
			}
			if val.Kind != yaml.SequenceNode {
				return fmt.Errorf("repositories: ожидался список (строка %d)", val.Line)
			}
			c.Repositories = make([]LegacyRepo, 0, len(val.Content))
			for idx, item := range val.Content {
				var repo LegacyRepo
				if err := item.Decode(&repo); err != nil {
					return fmt.Errorf("repositories[%d]: %w", idx, err)
				}
				c.Repositories = append(c.Repositories, repo)
			}
		default:
			// Неизвестные поля сознательно игнорируем.
		}
	}
	return nil
}

// UnmarshalYAML — разбор репозитория; путь до поля добавляется к ошибкам.
func (r *LegacyRepo) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("ожидался объект, получен %s (строка %d)", nodeKind(node.Kind), node.Line)
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, val := node.Content[i], node.Content[i+1]
		switch key.Value {
		case "git":
			if err := val.Decode(&r.Git); err != nil {
				return fmt.Errorf("git: %w", err)
			}
		case "mirrors":
			if val.Tag == "!!null" {
				continue // mirrors: без значения — пустой список
			}
			if val.Kind != yaml.SequenceNode {
				return fmt.Errorf("mirrors: ожидался список (строка %d)", val.Line)
			}
			if err := val.Decode(&r.Mirrors); err != nil {
				return fmt.Errorf("mirrors: %w", err)
			}
		case "twoway":
			if err := val.Decode(&r.TwoWay); err != nil {
				return fmt.Errorf("twoway: %w", err)
			}
		default:
			// Неизвестные поля сознательно игнорируем.
		}
	}
	return nil
}

// LoadLegacy читает и разбирает legacy-конфигурацию.
// Валидация выполняется отдельно (Validate).
// Пустой файл даёт zero-конфиг без ошибки.
func LoadLegacy(path string) (*LegacyConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("чтение конфигурации %s: %w", path, err)
	}
	var c LegacyConfig
	if err := yaml.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("разбор конфигурации %s: %w", path, err)
	}
	return &c, nil
}

// Validate проверяет legacy-конфигурацию.
//
// Правила: workdir непустой; repositories может быть пустым (нечего делать);
// git непустой; элементы mirrors непустые. Дубликаты git не запрещаем —
// это право пользователя, а не ошибка формата.
func (c *LegacyConfig) Validate() error {
	if strings.TrimSpace(c.Workdir) == "" {
		return fmt.Errorf("workdir: обязателен и не может быть пустым")
	}
	for i, repo := range c.Repositories {
		if strings.TrimSpace(repo.Git) == "" {
			return fmt.Errorf("repositories[%d].git: обязателен и не может быть пустым", i)
		}
		for j, m := range repo.Mirrors {
			if strings.TrimSpace(m) == "" {
				return fmt.Errorf("repositories[%d].mirrors[%d]: не может быть пустым", i, j)
			}
		}
	}
	return nil
}
