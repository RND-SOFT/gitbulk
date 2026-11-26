package config

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// TolerantBool — bool из YAML, принимающий кроме настоящего булева значения
// строку в духе ruby-метода to_bool: true/yes/y/1/on/t и false/no/n/0/off/f
// (регистронезависимо). Нужно для обратной совместимости с ruby-конфигами,
// где twoway: 'yes' — строка, а не YAML-bool.
type TolerantBool bool

// ParseTolerantBool разбирает толерантное булево значение из строки.
// Пустая строка — false (как nil/blank в ruby), мусор — ошибка.
func ParseTolerantBool(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "t", "yes", "y", "1", "on":
		return true, nil
	case "false", "f", "no", "n", "0", "off", "":
		return false, nil
	default:
		return false, fmt.Errorf("недопустимое булево значение %q (допустимы: true/yes/y/1/on/t, false/no/n/0/off/f)", s)
	}
}

// UnmarshalYAML реализует yaml.Unmarshaler.
func (b *TolerantBool) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return fmt.Errorf("ожидалось скалярное булево значение, получен %s (строка %d)", nodeKind(node.Kind), node.Line)
	}
	// Явный null (twoway:) трактуется как false — как nil в ruby.
	if node.Tag == "!!null" {
		*b = false
		return nil
	}
	v, err := ParseTolerantBool(node.Value)
	if err != nil {
		return fmt.Errorf("%w (строка %d)", err, node.Line)
	}
	*b = TolerantBool(v)
	return nil
}

// nodeKind — человекочитаемое имя узла YAML для сообщений об ошибках.
func nodeKind(k yaml.Kind) string {
	switch k {
	case yaml.DocumentNode:
		return "документ"
	case yaml.SequenceNode:
		return "список"
	case yaml.MappingNode:
		return "объект"
	case yaml.ScalarNode:
		return "скаляр"
	case yaml.AliasNode:
		return "alias"
	default:
		return fmt.Sprintf("узел типа %d", k)
	}
}
