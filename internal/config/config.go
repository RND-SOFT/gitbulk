// Package config — загрузка и проверка конфигурации gitbulk (gitbulk.yml).
//
// Формат един для всех целей: список целей repositories и общие для них
// настройки (workdir, twoway, log_level, timeout).
//
// Источник конфигурации — файл (--config) либо встроенный документ в
// переменной окружения GITBULK_CONFIG. JSON является подмножеством YAML,
// поэтому встроенный JSON разбирается тем же парсером, что и файл.
//
// Неизвестные поля игнорируются, но перечисляются в UnknownFields —
// вызывающая сторона может предупредить о вероятной опечатке.
package config

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/RnD-Soft/gitbulk/internal/logging"
)

// DefaultWorkdir — рабочий каталог, если workdir не задан.
const DefaultWorkdir = "repos"

// reservedRemoteName — имя, которое не может стать ref-компонентом remote
// (refs/remotes/<name>/heads/* зарезервировано самой схемой refs движка).
const reservedRemoteName = "heads"

// mergeKey — ключ слияния отображений YAML («<<: *anchor»); yaml.v3
// помечает его тегом mergeTag (закавыченный «<<" — обычный строковый ключ).
const (
	mergeKey = "<<"
	mergeTag = "!!merge"
)

// maxMergeDepth — предел вложенности слияний: защищает от зацикленных
// alias'ов («&x {<<: *x}»).
const maxMergeDepth = 16

// Config — конфигурация gitbulk.
type Config struct {
	// Workdir — каталог, в котором создаётся интеграционный репозиторий
	// каждой цели (по умолчанию DefaultWorkdir).
	Workdir string `yaml:"workdir"`
	// TwoWay — режим по умолчанию для всех целей repositories
	// (не задан — true); цель переопределяет его собственным twoway.
	TwoWay *TolerantBool `yaml:"twoway"`
	// LogLevel — уровень логирования: debug, info (по умолчанию), warn, error.
	LogLevel string `yaml:"log_level"`
	// Timeout — таймаут сетевых git-команд (например 15m).
	Timeout string `yaml:"timeout"`
	// Repositories — цели синхронизации. Может быть пустым: «нечего
	// делать» — валидная конфигурация.
	Repositories []Target `yaml:"repositories"`

	// unknown — неизвестные поля документа (игнорируются, см. UnknownFields).
	unknown []string
}

// Target — цель синхронизации: репозиторий git и его зеркала mirrors.
//
// twoway=true: git и mirrors — равноправные remote одного интеграционного
// репозитория (объединение изменений, baseline, распространение удалений).
//
// twoway=false: git — базовый репозиторий; его ветки и теги доставляются
// в зеркала mirrors, обратное направление не синхронизируется.
type Target struct {
	Git     string        `yaml:"git"`     // адрес репозитория: scp-подобный синтаксис или URL
	Mirrors []string      `yaml:"mirrors"` // может отсутствовать/быть пустым — тогда только клонирование
	TwoWay  *TolerantBool `yaml:"twoway"`  // не задан — TwoWay конфигурации

	// unknown — неизвестные поля цели.
	unknown []string
}

// UnmarshalYAML — разбор с точным указанием пути до ошибочного поля
// (например, repositories[1].twoway). Неизвестные поля запоминаются
// (UnknownFields).
func (c *Config) UnmarshalYAML(node *yaml.Node) error {
	pairs, err := mappingPairs(node, 0)
	if err != nil {
		return err
	}
	anchors := aliasTargets(node)
	for _, p := range pairs {
		key, val := p.key.Value, p.val
		switch key {
		case "workdir":
			if err := val.Decode(&c.Workdir); err != nil {
				return fmt.Errorf("workdir: %w", err)
			}
		case "twoway":
			if err := val.Decode(&c.TwoWay); err != nil {
				return fmt.Errorf("twoway: %w", err)
			}
		case "log_level":
			if err := val.Decode(&c.LogLevel); err != nil {
				return fmt.Errorf("log_level: %w", err)
			}
		case "timeout":
			if err := val.Decode(&c.Timeout); err != nil {
				return fmt.Errorf("timeout: %w", err)
			}
		case "repositories":
			// Список может быть задан через alias («repositories: *targets»).
			seq := resolveAlias(val)
			if seq.Tag == "!!null" {
				continue // repositories: без значения — пустой список
			}
			if seq.Kind != yaml.SequenceNode {
				return fmt.Errorf("repositories: ожидался список (строка %d)", val.Line)
			}
			c.Repositories = make([]Target, 0, len(seq.Content))
			for idx, item := range seq.Content {
				var t Target
				// Цели alias'ов — от корня документа: якорь может быть
				// определён в одной цели, а использован в другой.
				if err := t.decode(item, anchors); err != nil {
					return fmt.Errorf("repositories[%d]: %w", idx, err)
				}
				for _, f := range t.unknown {
					c.unknown = append(c.unknown, fmt.Sprintf("repositories[%d].%s", idx, f))
				}
				c.Repositories = append(c.Repositories, t)
			}
		default:
			if anchors[val] {
				continue // определение якоря для слияний — не опечатка
			}
			c.unknown = append(c.unknown, key)
		}
	}
	return nil
}

// aliasTargets — узлы, на которые ссылаются alias'ы документа. Ключ,
// значением которого является такой узел, — определение якоря (например,
// «defaults: &d {...}» при «<<: *d»), а не неизвестное поле.
func aliasTargets(node *yaml.Node) map[*yaml.Node]bool {
	targets := make(map[*yaml.Node]bool)
	visited := make(map[*yaml.Node]bool)
	var walk func(n *yaml.Node)
	walk = func(n *yaml.Node) {
		if n == nil || visited[n] {
			return
		}
		visited[n] = true
		if n.Kind == yaml.AliasNode && n.Alias != nil {
			targets[n.Alias] = true
		}
		for _, child := range n.Content {
			walk(child)
		}
	}
	walk(node)
	return targets
}

// UnmarshalYAML — разбор цели; путь до поля добавляется к ошибкам.
// Крайние пробелы адресов отбрасываются: в адресе репозитория они
// смысла не имеют.
func (t *Target) UnmarshalYAML(node *yaml.Node) error {
	return t.decode(node, aliasTargets(node))
}

// decode — разбор цели; anchors — узлы документа, на которые ссылаются
// alias'ы: ключ, значением которого является такой узел, — определение
// якоря (быть может, для другой цели), а не неизвестное поле.
func (t *Target) decode(node *yaml.Node, anchors map[*yaml.Node]bool) error {
	pairs, err := mappingPairs(node, 0)
	if err != nil {
		return err
	}
	for _, p := range pairs {
		key, val := p.key.Value, p.val
		switch key {
		case "git":
			if err := val.Decode(&t.Git); err != nil {
				return fmt.Errorf("git: %w", err)
			}
			t.Git = strings.TrimSpace(t.Git)
		case "mirrors":
			// Список может быть задан через alias («mirrors: *common»).
			if seq := resolveAlias(val); seq.Tag == "!!null" || seq.Kind != yaml.SequenceNode {
				if seq.Tag == "!!null" {
					continue // mirrors: без значения — пустой список
				}
				return fmt.Errorf("mirrors: ожидался список (строка %d)", val.Line)
			}
			if err := val.Decode(&t.Mirrors); err != nil {
				return fmt.Errorf("mirrors: %w", err)
			}
			for i := range t.Mirrors {
				t.Mirrors[i] = strings.TrimSpace(t.Mirrors[i])
			}
		case "twoway":
			if err := val.Decode(&t.TwoWay); err != nil {
				return fmt.Errorf("twoway: %w", err)
			}
		default:
			if anchors[val] {
				continue // определение якоря — не опечатка
			}
			t.unknown = append(t.unknown, key)
		}
	}
	return nil
}

// kv — пара отображения YAML (ключ, значение).
type kv struct {
	key, val *yaml.Node
}

// mappingPairs — пары отображения с развёрнутым слиянием YAML.
//
// Ключ «<<» (merge key) подмешивает пары других отображений: они идут
// первыми, собственные ключи отображения их перекрывают — как в штатном
// разборе YAML. В отличие от ручного обхода «вслепую», молчаливые
// потери значений исключены: подмешанное «twoway: false» не потеряется.
//
// Пары возвращаются по возрастанию приоритета (последние перекрывают
// первые), поэтому при слиянии нескольких отображений более ранние
// обрабатываются последними — как требует YAML.
//
// Дубликат ключа в одном отображении — ошибка (а не «последний побеждает»):
// повтор ключа почти всегда означает опечатку или неудалённую строку.
func mappingPairs(node *yaml.Node, depth int) ([]kv, error) {
	if node.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("ожидался объект (отображение ключей), получен %s (строка %d)", nodeKind(node.Kind), node.Line)
	}
	if depth > maxMergeDepth {
		return nil, fmt.Errorf("слишком глубокая вложенность слияний «%s» (строка %d)", mergeKey, node.Line)
	}

	var own []kv
	var merges []*yaml.Node
	seen := make(map[string]bool)
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, val := node.Content[i], node.Content[i+1]
		if key.Tag == mergeTag {
			if len(merges) > 0 {
				return nil, fmt.Errorf("дубликат ключа %q (строка %d)", key.Value, key.Line)
			}
			merges = append(merges, val)
			continue
		}
		if seen[key.Value] {
			return nil, fmt.Errorf("дубликат ключа %q (строка %d)", key.Value, key.Line)
		}
		seen[key.Value] = true
		own = append(own, kv{key, val})
	}

	var pairs []kv
	// Мержи обрабатываются с конца к началу: более ранний alias (и более
	// ранний ключ «<<») перекрывает более поздний.
	for i := len(merges) - 1; i >= 0; i-- {
		mm, err := mergedMappings(merges[i])
		if err != nil {
			return nil, err
		}
		for j := len(mm) - 1; j >= 0; j-- {
			mp, err := mappingPairs(mm[j], depth+1)
			if err != nil {
				return nil, err
			}
			pairs = append(pairs, mp...)
		}
	}
	return append(pairs, own...), nil
}

// mergedMappings — отображения, подмешанные значением merge-ключа: alias
// отображения, само отображение, либо список того и другого (порядок
// списка — порядок приоритета, более ранние перекрывают более поздние;
// сам порядок учитывается в mappingPairs).
func mergedMappings(node *yaml.Node) ([]*yaml.Node, error) {
	invalid := func() error {
		return fmt.Errorf("значение ключа «%s»: ожидалось отображение, alias отображения или их список (строка %d)", mergeKey, node.Line)
	}
	isMapping := func(n *yaml.Node) bool { return resolveAlias(n) != nil && resolveAlias(n).Kind == yaml.MappingNode }
	switch node.Kind {
	case yaml.AliasNode, yaml.MappingNode:
		if !isMapping(node) {
			return nil, invalid()
		}
		return []*yaml.Node{resolveAlias(node)}, nil
	case yaml.SequenceNode:
		out := make([]*yaml.Node, 0, len(node.Content))
		for _, item := range node.Content {
			if !isMapping(item) {
				return nil, invalid()
			}
			out = append(out, resolveAlias(item))
		}
		return out, nil
	default:
		return nil, invalid()
	}
}

// resolveAlias — узел, на который указывает цепочка alias'ов (или сам узел).
func resolveAlias(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	return n
}

// Default — конфигурация со значениями по умолчанию (workdir, twoway).
func Default() *Config {
	twoWay := TolerantBool(true)
	return &Config{Workdir: DefaultWorkdir, TwoWay: &twoWay}
}

// Load читает и разбирает конфигурацию из источника src: путь к файлу
// либо встроенный документ (JSON), если src начинается с «{».
// Валидация выполняется отдельно (Validate).
// Пустой документ даёт конфигурацию со значениями по умолчанию.
//
// Ошибки разбора не содержат самого встроенного документа: в адресах
// репозиториев могут быть учётные данные.
func Load(src string) (*Config, error) {
	// BOM (файл в UTF-8 с BOM, сохранённый редактором) не является частью
	// содержимого.
	src = strings.TrimPrefix(strings.TrimSpace(src), "\ufeff")
	if src == "" {
		return nil, errors.New("не задан источник конфигурации (--config или GITBULK_CONFIG)")
	}

	// Встроенный документ может содержать секреты (userinfo URL) — в
	// сообщениях об ошибках называется источник, а не содержимое.
	where := "(встроенная конфигурация)"
	data := []byte(src)
	if !isInline(src) {
		if !looksLikePath(src) {
			// В источник ошибочно положили текст конфигурации (не JSON):
			// подставлять его в сообщение нельзя — в адресах могут быть
			// учётные данные.
			return nil, errors.New("источник конфигурации не является путём к файлу и не начинается с «{»: " +
				"ожидается путь к gitbulk.yml (--config) либо JSON (GITBULK_CONFIG)")
		}
		where = src
		b, err := os.ReadFile(src)
		if err != nil {
			return nil, fmt.Errorf("чтение конфигурации %s: %w", src, err)
		}
		data = b
	}

	c := Default()
	if err := yaml.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("разбор конфигурации %s: %w", where, err)
	}
	c.normalize()
	return c, nil
}

// isInline — источник является встроенным документом (JSON-объект), а не путём.
func isInline(src string) bool { return strings.HasPrefix(src, "{") }

// mappingLikeRe — признак содержимого конфигурации в одной строке:
// «ключ: значение» (YAML) или компактная форма без пробела после двоеточия
// («ключ:[…]», «ключ:{…}», «key":…"»). В пути к файлу двоеточие перед
// пробелом, скобкой или кавычкой практически не встречается.
var mappingLikeRe = regexp.MustCompile(`(^|\s)[^\s:]+:(\s|$|\[|\{|"|')`)

// looksLikePath — src похож на путь к файлу, а не на текст конфигурации:
// без переводов строки, разумной длины, без признаков YAML-/JSON-документа.
func looksLikePath(src string) bool {
	if strings.ContainsAny(src, "\n\r") || len(src) > 4096 {
		return false
	}
	return !strings.HasPrefix(src, "[") && !mappingLikeRe.MatchString(src)
}

// normalize — значения по умолчанию для незаданных/пустых полей.
func (c *Config) normalize() {
	if strings.TrimSpace(c.Workdir) == "" {
		c.Workdir = DefaultWorkdir
	}
}

// UnknownFields — неизвестные поля документа (например, «repository» вместо
// «repositories» или «two_way» вместо «twoway»): они были проигнорированы.
// Путь указывается относительно корня: «repositories[2].some_key».
func (c *Config) UnknownFields() []string { return c.unknown }

// TwoWayEnabled — режим целей по умолчанию: twoway конфигурации,
// если задан, иначе true.
func (c *Config) TwoWayEnabled() bool {
	return c.TwoWay == nil || bool(*c.TwoWay)
}

// TimeoutDuration — таймаут сетевых git-команд; 0 — не задан (значение
// по умолчанию задаёт git-слой).
func (c *Config) TimeoutDuration() time.Duration {
	d, err := time.ParseDuration(c.Timeout)
	if err != nil || d <= 0 {
		return 0
	}
	return d
}

// Validate проверяет конфигурацию.
//
// Правила: log_level и timeout (если заданы) корректны; repositories может
// быть пустым; git непустой; элементы mirrors непустые; имена
// интеграционных репозиториев целей уникальны; имена remote внутри цели
// непустые, не зарезервированы и уникальны (и то и другое — канонические
// формы адресов). Сообщения ссылаются на поля, а не на адреса: в адресе
// могут быть учётные данные.
func (c *Config) Validate() error {
	if _, err := logging.ParseLevel(c.LogLevel); err != nil {
		return fmt.Errorf("log_level: %w", err)
	}
	if c.Timeout != "" {
		if _, err := time.ParseDuration(c.Timeout); err != nil {
			return fmt.Errorf("timeout: некорректное значение %q (пример: 15m, 90s)", c.Timeout)
		}
		if c.TimeoutDuration() <= 0 {
			return fmt.Errorf("timeout: значение должно быть положительным, получено %q", c.Timeout)
		}
	}

	names := make(map[string]int, len(c.Repositories))
	for i := range c.Repositories {
		t := &c.Repositories[i]
		if t.Git == "" {
			return fmt.Errorf("repositories[%d].git: обязателен и не может быть пустым", i)
		}
		for j, m := range t.Mirrors {
			if m == "" {
				return fmt.Errorf("repositories[%d].mirrors[%d]: не может быть пустым", i, j)
			}
		}

		name := t.Name()
		if strings.Trim(name, "_") == "" {
			return fmt.Errorf("repositories[%d].git: не удалось вывести имя интеграционного репозитория", i)
		}
		if first, dup := names[name]; dup {
			return fmt.Errorf("repositories[%d].git: имя %q уже используется repositories[%d] — цели должны ссылаться на разные репозитории",
				i, name, first)
		}
		names[name] = i

		seen := make(map[string]string, len(t.Mirrors)+1) // имя remote → поле
		for j, url := range t.AllURLs() {
			field := "git"
			if j > 0 {
				field = fmt.Sprintf("mirrors[%d]", j-1)
			}
			rn := CanonicalName(url)
			if rn == "" || rn == reservedRemoteName {
				return fmt.Errorf("repositories[%d].%s: имя remote %q недопустимо%s", i, field, rn, reservedNote(rn))
			}
			if prev, dup := seen[rn]; dup {
				return fmt.Errorf("repositories[%d]: адреса полей %s и %s дают одно имя remote %q", i, prev, field, rn)
			}
			seen[rn] = field
		}
	}
	return nil
}

// reservedNote — пояснение для зарезервированного имени.
func reservedNote(name string) string {
	if name == reservedRemoteName {
		return " (зарезервировано)"
	}
	return ""
}

// Name — имя интеграционного репозитория цели: каноническая форма адреса git.
// Это же имя — каталог внутри workdir и идентификатор цели в логах.
func (t *Target) Name() string { return CanonicalName(t.Git) }

// TwoWayEnabled — режим цели: собственный twoway, если задан, иначе def
// (режим конфигурации по умолчанию).
func (t *Target) TwoWayEnabled(def bool) bool {
	if t.TwoWay != nil {
		return bool(*t.TwoWay)
	}
	return def
}

// AllURLs — git и mirrors одним списком в порядке конфигурации.
func (t *Target) AllURLs() []string {
	out := make([]string, 0, len(t.Mirrors)+1)
	out = append(out, t.Git)
	return append(out, t.Mirrors...)
}

// CanonicalName — каноническое имя из адреса репозитория: нижний регистр,
// без протокола, без userinfo (user@, user:token@), без расширения .git;
// каждый ASCII-символ, не являющийся буквой или цифрой, заменяется на «_».
//
//	git@br.rnds.pro:ruby/lusnoc.git → br_rnds_pro_ruby_lusnoc
//	https://gitverse.ru/rndsoft/lusnoc → gitverse_ru_rndsoft_lusnoc
//
// Отбрасывается только расширение .git: прочие точки принадлежат имени
// репозитория (v1.0 и v1 — разные репозитории) или домену. Ведущие и
// замыкающие «_» отбрасываются, чтобы имя было допустимым идентификатором
// (в частности, ref-компонентом) и для локальных путей («/tmp/a/b.git»).
// Порт входит в имя (ssh://git@host:2222/group/repo.git → host_2222_group_repo);
// не-ASCII буквы именем не становятся (заменяются на «_»).
//
// Так получаются имя каталога интеграционного репозитория цели в workdir и
// имена remote (ref-компоненты refs/remotes/<name>/…): результат содержит
// только [a-z0-9_], начинается с буквы или цифры и не зависит от порядка
// репозиториев в конфигурации. Userinfo в имя не попадает — учётные данные
// из адреса не оказываются в именах каталогов и refs.
func CanonicalName(url string) string {
	s := strings.ToLower(strings.TrimSpace(url))
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:] // протокол
	}
	// userinfo — в части адреса до первого «/» (и для scp-подобного
	// «git@host:group/repo», и для URL «https://user:token@host/…»);
	// «@» внутри пути (repo@v1) не затрагивается.
	authority, path := s, ""
	if i := strings.IndexByte(s, '/'); i >= 0 {
		authority, path = s[:i], s[i:]
	}
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		authority = authority[at+1:]
	}
	s = strings.TrimSuffix(strings.TrimRight(authority+path, "/"), ".git")

	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}
