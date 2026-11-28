package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// remoteNameRe — форма канонического имени (ref-компонент).
var remoteNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_]*$`)

func writeConfig(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const full = `workdir: repositories
unknown_top: игнорируется
twoway: false
log_level: debug
timeout: 90s
repositories:
  - git: "git@example.com:myorg/repo1.git"
    mirrors:
      - "git@example2.com:myorg/repo1.git"
    twoway: true
    unknown_repo: игнорируется
  - git: "git@example.com:myorg/repo2.git"
    mirrors:
      - "git@example2.com:myorg/repo2.git"
      - "git@example3.com:myorg/repo2.git"
    twoway: "yes"
  - git: "git@example.com:myorg/repo3.git"
`

func TestLoadFull(t *testing.T) {
	c, err := Load(writeConfig(t, "gitbulk.yml", full))
	if err != nil {
		t.Fatal(err)
	}
	if c.Workdir != "repositories" {
		t.Errorf("Workdir = %q, ожидалось %q", c.Workdir, "repositories")
	}
	if c.TwoWayEnabled() {
		t.Errorf("TwoWayEnabled() = true, ожидалось false (twoway: false)")
	}
	if c.LogLevel != "debug" || c.Timeout != "90s" {
		t.Errorf("LogLevel/Timeout = %q/%q", c.LogLevel, c.Timeout)
	}
	if d := c.TimeoutDuration(); d != 90*time.Second {
		t.Errorf("TimeoutDuration() = %v; ожидалось 90s", d)
	}
	if len(c.Repositories) != 3 {
		t.Fatalf("репозиториев %d, ожидалось 3", len(c.Repositories))
	}
	r0, r1, r2 := c.Repositories[0], c.Repositories[1], c.Repositories[2]
	// собственный twoway цели сильнее twoway конфигурации
	if !r0.TwoWayEnabled(c.TwoWayEnabled()) {
		t.Errorf("repositories[0].twoway = false, ожидалось true (yaml-bool)")
	}
	if !r1.TwoWayEnabled(c.TwoWayEnabled()) {
		t.Errorf("repositories[1].twoway = false, ожидалось true (строка \"yes\")")
	}
	if r2.TwoWay != nil {
		t.Errorf("repositories[2].twoway задан (%v), ожидалось «не задан»", *r2.TwoWay)
	}
	// не задан — наследует режим конфигурации
	if r2.TwoWayEnabled(c.TwoWayEnabled()) {
		t.Errorf("repositories[2] должна наследовать twoway: false конфигурации")
	}
	if len(r1.Mirrors) != 2 {
		t.Errorf("repositories[1].mirrors: длина %d, ожидалось 2", len(r1.Mirrors))
	}
	if len(r2.Mirrors) != 0 {
		t.Errorf("repositories[2].mirrors: ожидался пустой список, получено %v", r2.Mirrors)
	}
	if err := c.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

// TestLoadDefaults — незаданные поля получают значения по умолчанию:
// workdir «repos», twoway true.
func TestLoadDefaults(t *testing.T) {
	for name, content := range map[string]string{
		"только git": `repositories:
  - git: "git@example.com:myorg/repo.git"
`,
		"явные пустые": `workdir: ""
twoway:
repositories:
  - git: "git@example.com:myorg/repo.git"
    twoway:
`,
	} {
		c, err := Load(writeConfig(t, "gitbulk.yml", content))
		if err != nil {
			t.Fatalf("%s: Load: %v", name, err)
		}
		if c.Workdir != DefaultWorkdir {
			t.Errorf("%s: Workdir = %q, ожидался дефолт %q", name, c.Workdir, DefaultWorkdir)
		}
		if !c.TwoWayEnabled() {
			t.Errorf("%s: TwoWayEnabled() = false, ожидался дефолт true", name)
		}
		if !c.Repositories[0].TwoWayEnabled(c.TwoWayEnabled()) {
			t.Errorf("%s: цель без twoway должна inherit true", name)
		}
		if d := c.TimeoutDuration(); d != 0 {
			t.Errorf("%s: TimeoutDuration() = %v; ожидалось 0", name, d)
		}
	}
}

func TestLoadEmptyDocuments(t *testing.T) {
	for name, content := range map[string]string{
		"пустой файл":        "",
		"только комментарии": "# ничего нет\n",
		"пустой документ":    "---\n",
		"пустой объект":      "{}\n",
		"пустой json":        "{ }\n",
	} {
		c, err := Load(writeConfig(t, "gitbulk.yml", content))
		if err != nil {
			t.Fatalf("%s: Load: %v", name, err)
		}
		if c.Workdir != DefaultWorkdir || len(c.Repositories) != 0 || !c.TwoWayEnabled() {
			t.Fatalf("%s: ожидались дефолты и пустой список, получено %+v", name, c)
		}
		if err := c.Validate(); err != nil {
			t.Errorf("%s: пустой список repositories валиден («нечего делать»): %v", name, err)
		}
	}
}

// TestLoadInlineJSON — конфигурация прямо в источнике (GITBULK_CONFIG),
// а не в файле: тот же разбор, те же значения по умолчанию.
func TestLoadInlineJSON(t *testing.T) {
	c, err := Load(`{"workdir": "/srv/repos", "twoway": false, "log_level": "warn", "timeout": "1m",
	  "repositories": [
	    {"git": "git@example.com:myorg/repo1.git", "mirrors": ["git@example2.com:myorg/repo1.git"], "twoway": true},
	    {"git": "https://gitverse.ru/rndsoft/lusnoc"}
	  ]}`)
	if err != nil {
		t.Fatal(err)
	}
	if c.Workdir != "/srv/repos" || c.LogLevel != "warn" || c.TimeoutDuration() != time.Minute {
		t.Errorf("поля = %q/%q/%v", c.Workdir, c.LogLevel, c.TimeoutDuration())
	}
	if c.TwoWayEnabled() {
		t.Errorf("twoway должен быть false")
	}
	if len(c.Repositories) != 2 || len(c.Repositories[0].Mirrors) != 1 {
		t.Fatalf("repositories = %+v", c.Repositories)
	}
	if !c.Repositories[0].TwoWayEnabled(c.TwoWayEnabled()) || c.Repositories[1].TwoWayEnabled(c.TwoWayEnabled()) {
		t.Errorf("twoway целей разобран неверно: %+v", c.Repositories)
	}
	if err := c.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

func TestLoadNullCollections(t *testing.T) {
	content := `workdir: repositories
repositories:
`
	c, err := Load(writeConfig(t, "gitbulk.yml", content))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Repositories) != 0 {
		t.Errorf("repositories: ожидался пустой список, получено %v", c.Repositories)
	}
	if err := c.Validate(); err != nil {
		t.Errorf("пустой список repositories валиден («нечего делать»): %v", err)
	}

	c, err = Load(writeConfig(t, "gitbulk.yml", "repositories: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		t.Errorf("repositories: [] валиден: %v", err)
	}
}

func TestLoadMissingFile(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "нет-такого.yml"))
	if err == nil {
		t.Fatal("ожидалась ошибка чтения")
	}
	if !strings.Contains(err.Error(), "чтение конфигурации") {
		t.Errorf("ошибка должна пояснять, что не удалось прочитать файл: %v", err)
	}
}

func TestLoadNoSource(t *testing.T) {
	if _, err := Load("  "); err == nil {
		t.Fatal("пустой источник — ошибка")
	}
}

func TestLoadBadJSON(t *testing.T) {
	if _, err := Load(`{"twoway": "maybe"}`); err == nil {
		t.Fatal("ожидалась ошибка для twoway: maybe")
	}
}

func TestLoadBadTwoWay(t *testing.T) {
	content := `workdir: repositories
repositories:
  - git: "git@example.com:myorg/repo1.git"
    twoway: maybe
`
	_, err := Load(writeConfig(t, "gitbulk.yml", content))
	if err == nil {
		t.Fatal("ожидалась ошибка для twoway: maybe")
	}
	// ошибка обязана указывать путь поля и значение
	for _, want := range []string{"repositories[0]", "twoway", "maybe"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("ошибка %q не содержит %q", err.Error(), want)
		}
	}
}

func TestLoadTwoWayNumber(t *testing.T) {
	_, err := Load(`{"repositories": [{"git": "g", "twoway": 2}]}`)
	if err == nil {
		t.Fatal("ожидалась ошибка для twoway: 2")
	}
}

func TestLoadNotMapping(t *testing.T) {
	if _, err := Load(writeConfig(t, "gitbulk.yml", "- просто\n- список\n")); err == nil {
		t.Fatal("ожидалась ошибка: корень конфига должен быть объектом")
	}
	if _, err := Load(`["не", "объект"]`); err == nil {
		t.Fatal("ожидалась ошибка: встроенный документ должен быть объектом")
	}
}

func TestLoadUnknownFieldsIgnored(t *testing.T) {
	// в файле
	if _, err := Load(writeConfig(t, "gitbulk.yml", full+"unknown_field: значение\n")); err != nil {
		t.Errorf("неизвестные поля должны игнорироваться: %v", err)
	}
	// во встроенном JSON
	if _, err := Load(`{"unknown": 1, "repositories": [{"git": "g", "unknown": 2}]}`); err != nil {
		t.Errorf("неизвестные поля JSON должны игнорироваться: %v", err)
	}
}

// TestUnknownFields — неизвестные поля перечисляются с путём (опечатка
// вида «repository» не остаётся незамеченной), а определения якорей
// для слияний неизвестными не считаются.
func TestUnknownFields(t *testing.T) {
	content := `repository: []
two_way: true
repositories:
  - git: "git@example.com:myorg/repo.git"
    twoway: "yes"
    mirror: ["git@example2.com:myorg/repo.git"]
`
	c, err := Load(writeConfig(t, "gitbulk.yml", content))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"repository", "two_way", "repositories[0].mirror"}
	if strings.Join(c.UnknownFields(), "|") != strings.Join(want, "|") {
		t.Errorf("UnknownFields() = %v, ожидалось %v", c.UnknownFields(), want)
	}

	c, err = Load(`{"workdir": "x", "repositories": [{"git": "g", "unknown": 1}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.UnknownFields(), "|") != "repositories[0].unknown" {
		t.Errorf("UnknownFields() (JSON) = %v", c.UnknownFields())
	}
	if len(Default().UnknownFields()) != 0 {
		t.Errorf("у конфигурации по умолчанию не должно быть неизвестных полей: %v", Default().UnknownFields())
	}
}

// TestLoadMergeKeys — YAML merge («<<») разворачивается по правилам YAML:
// подмешанные значения применяются, собственные ключи их перекрывают,
// при слиянии нескольких отображений более раннее перекрывает более позднее.
func TestLoadMergeKeys(t *testing.T) {
	content := `defaults: &defaults
  workdir: from-anchor
  twoway: false
  timeout: 5m
common: &common
  twoway: true
  mirrors: ["git@example2.com:myorg/common.git"]
less: &less
  twoway: false

<<: *defaults
repositories:
  - <<: *common
    git: "git@example.com:myorg/repo1.git"
  - <<: [*common, *less]
    git: "git@example.com:myorg/repo2.git"
  - git: "git@example.com:myorg/repo3.git"
    <<: *less
    mirrors: ["git@example.com:myorg/other.git"]
`
	c, err := Load(writeConfig(t, "gitbulk.yml", content))
	if err != nil {
		t.Fatal(err)
	}
	// корень: значения из якоря (потерянный twoway: false включил бы
	// более агрессивный режим молча)
	if c.Workdir != "from-anchor" || c.TwoWayEnabled() || c.Timeout != "5m" {
		t.Errorf("корень: workdir=%q twoway=%v timeout=%q", c.Workdir, c.TwoWayEnabled(), c.Timeout)
	}
	r0, r1, r2 := c.Repositories[0], c.Repositories[1], c.Repositories[2]
	// цель 1: twoway и mirrors из якоря
	if !r0.TwoWayEnabled(false) || len(r0.Mirrors) != 1 {
		t.Errorf("цель 1: twoway=%v mirrors=%v", r0.TwoWayEnabled(false), r0.Mirrors)
	}
	// цель 2: список слияний — более ранний (*common) перекрывает более поздний (*less)
	if !r1.TwoWayEnabled(false) || len(r1.Mirrors) != 1 {
		t.Errorf("цель 2: twoway=%v mirrors=%v", r1.TwoWayEnabled(false), r1.Mirrors)
	}
	if c.LogLevel != "" {
		t.Errorf("log_level корня не должен изменяться слияниями целей: %q", c.LogLevel)
	}
	// цель 3: собственные ключи перекрывают подмешанные независимо от положения «<<»
	if r2.TwoWayEnabled(true) || len(r2.Mirrors) != 1 || r2.Mirrors[0] != "git@example.com:myorg/other.git" {
		t.Errorf("цель 3: twoway=%v mirrors=%v", r2.TwoWayEnabled(true), r2.Mirrors)
	}
	if err := c.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
	// определения якорей — не неизвестные поля
	if len(c.UnknownFields()) != 0 {
		t.Errorf("определения якорей посчитаны неизвестными полями: %v", c.UnknownFields())
	}
}

// TestLoadDuplicateKeys — повтор ключа в одном отображении — ошибка,
// а не «последний побеждает».
func TestLoadDuplicateKeys(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    []string
	}{
		{"корень", "twoway: false\ntwoway: true\n", []string{"дубликат ключа", "twoway"}},
		{"цель", "repositories:\n  - git: a\n    git: b\n", []string{"repositories[0]", "дубликат ключа", "git"}},
		{"json", `{"twoway": false, "twoway": true}`, []string{"дубликат ключа", "twoway"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(writeConfig(t, "gitbulk.yml", tc.content))
			if err == nil {
				t.Fatal("ожидалась ошибка дубликата ключа")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("ошибка %q не содержит %q", err.Error(), want)
				}
			}
		})
	}
}

// TestLoadErrorLocation — ошибка разбора называет источник: путь к файлу
// или «встроенная конфигурация»; содержимое встроенного документа
// (в адресах могут быть учётные данные) в ошибку не попадает.
func TestLoadErrorLocation(t *testing.T) {
	path := writeConfig(t, "gitbulk.yml", "repositories:\n  - git: g\n    twoway: maybe\n")
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("ошибка файла должна называть путь %q: %v", path, err)
	}

	secret := "https://user:S3cret@git@example.com/myorg/repo.git"
	_, err = Load(fmt.Sprintf(`{"repositories": [{"git": %q, "twoway": "maybe"}]}`, secret))
	if err == nil {
		t.Fatal("ожидалась ошибка разбора")
	}
	if !strings.Contains(err.Error(), "встроенная конфигурация") || !strings.Contains(err.Error(), "repositories[0]") || !strings.Contains(err.Error(), "twoway") {
		t.Errorf("ошибка должна называть источник и путь поля: %v", err)
	}
	if strings.Contains(err.Error(), "S3cret") || strings.Contains(err.Error(), secret) {
		t.Errorf("ошибка раскрывает содержимое встроенного документа: %v", err)
	}

	// неполный JSON
	if _, err := Load(`{"repositories": [{"git": "g"}]`); err == nil || strings.Contains(err.Error(), `"git"`) {
		t.Errorf("ожидалась ошибка разбора без содержимого документа: %v", err)
	}
}

// TestLoadTrimsURLs — крайние пробелы адресов не являются частью адреса.
func TestLoadTrimsURLs(t *testing.T) {
	c, err := Load(writeConfig(t, "gitbulk.yml",
		"repositories:\n  - git: \"  git@example.com:myorg/repo.git \\t\"\n    mirrors:\n      - \" git@example2.com:myorg/repo.git \"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Repositories[0].Git != "git@example.com:myorg/repo.git" || c.Repositories[0].Mirrors[0] != "git@example2.com:myorg/repo.git" {
		t.Errorf("адреса не очищены от крайних пробелов: %+v", c.Repositories[0])
	}
	if err := c.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
	// только пробелы — пустой адрес
	c, err = Load(`{"repositories": [{"git": "   "}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "repositories[0].git") {
		t.Errorf("ожидалась ошибка пустого адреса: %v", err)
	}
}

func TestValidateErrors(t *testing.T) {
	cases := []struct {
		name    string
		content string
		wantErr []string
	}{
		{
			name:    "пустой git",
			content: "repositories:\n  - git: \"\"\n",
			wantErr: []string{"repositories[0].git"},
		},
		{
			name:    "пустой mirror",
			content: "repositories:\n  - git: g\n    mirrors:\n      - \"\"\n",
			wantErr: []string{"repositories[0].mirrors[0]"},
		},
		{
			name:    "мусорный log_level",
			content: "log_level: verbose\n",
			wantErr: []string{"log_level", "verbose"},
		},
		{
			name:    "кривой timeout",
			content: "timeout: abc\n",
			wantErr: []string{"timeout", "abc"},
		},
		{
			name:    "нулевой timeout",
			content: "timeout: -1h\n",
			wantErr: []string{"timeout"},
		},
		{
			name: "одно имя каталога у двух целей",
			content: "repositories:\n" +
				"  - git: \"git@example.com:Group/Repo.git\"\n" +
				"  - git: \"git@example.com:group/repo\"\n",
			wantErr: []string{"repositories[1]", "group_repo", "repositories[0]"},
		},
		{
			name: "одно имя remote внутри цели",
			content: "repositories:\n" +
				"  - git: \"git@example.com:myorg/repo.git\"\n" +
				"    mirrors:\n" +
				"      - \"https://git@example.com/myorg/repo\"\n",
			wantErr: []string{"repositories[0]", "git", "mirrors[0]", "example_com_myorg_repo"},
		},
		{
			name:    "имя не выводится",
			content: "repositories:\n  - git: \"///\"\n  - git: \"__\"\n  - git: \".git\"\n",
			wantErr: []string{"repositories[0].git"},
		},
		{
			name:    "зарезервированное имя remote у git",
			content: "repositories:\n  - git: \"heads\"\n",
			wantErr: []string{"repositories[0].git"},
		},
		{
			name:    "зарезервированное имя remote у зеркала",
			content: "repositories:\n  - git: \"git@example.com:myorg/repo.git\"\n    mirrors: [\"heads\"]\n",
			wantErr: []string{"repositories[0].mirrors[0]", "зарезервировано"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Load(writeConfig(t, "gitbulk.yml", tc.content))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			err = c.Validate()
			if err == nil {
				t.Fatalf("Validate: ожидалась ошибка")
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("ошибка %q не содержит %q", err.Error(), want)
				}
			}
		})
	}
}

func TestTimeoutDuration(t *testing.T) {
	c := &Config{}
	c.Timeout = "90s"
	if d := c.TimeoutDuration(); d != 90*time.Second {
		t.Errorf("TimeoutDuration() = %v; ожидалось 90s", d)
	}
	c.Timeout = "мусор"
	if d := c.TimeoutDuration(); d != 0 {
		t.Errorf("TimeoutDuration() = %v; ожидалось 0 для мусора", d)
	}
}

// TestCanonicalName — правила каноникализации из требований:
// downcase, не-буквы/не-цифры → «_», убрать протокол и расширение.
func TestCanonicalName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		// примеры из требований
		{"git@br.rnds.pro:ruby/lusnoc.git", "br_rnds_pro_ruby_lusnoc"},
		{"https://gitverse.ru/rndsoft/lusnoc", "gitverse_ru_rndsoft_lusnoc"},
		// downcase
		{"git@GitHub.com:RND-SOFT/Lusnoc.GIT", "github_com_rnd_soft_lusnoc"},
		{"GIT@br.rnds.pro:ruby/lusnoc.git", "br_rnds_pro_ruby_lusnoc"},
		// протокол и userinfo
		{"ssh://git@br.rnds.pro/ruby/lusnoc.git", "br_rnds_pro_ruby_lusnoc"},
		{"https://user:token@gitverse.ru/rndsoft/lusnoc.git", "gitverse_ru_rndsoft_lusnoc"},
		{"ssh://git@host:2222/group/repo.git", "host_2222_group_repo"},
		{"http://example.com/a/b.git", "example_com_a_b"},
		// без протокола/userinfo
		{"host:repo.git", "host_repo"},
		{"/local/path/repo.git", "local_path_repo"}, // локальный путь: без ведущего «_»
		// расширение — только .git; точки домена и имени репозитория сохраняются
		{"gitverse.ru/rndsoft/lusnoc", "gitverse_ru_rndsoft_lusnoc"},
		{"host/group.name/repo", "host_group_name_repo"},
		{"host/group/v1.0", "host_group_v1_0"},
		{"host/group/repo/", "host_group_repo"},
		{"host/group/.git", "host_group"},
		// «@» внутри пути — не userinfo
		{"https://host/group/repo@v1", "host_group_repo_v1"},
		// все не-буквы/цифры → по одному «_» на символ
		{"a-b c.d", "a_b_c_d"},
		{"a//b", "a__b"},
		{"", ""},
		{"  ", ""},
		{"///", ""},
		{"___", ""},
		{"репо.git", ""}, // не-ASCII буквы тоже заменяются
	}
	for _, tc := range cases {
		if got := CanonicalName(tc.in); got != tc.want {
			t.Errorf("CanonicalName(%q) = %q, ожидалось %q", tc.in, got, tc.want)
		}
	}
}

func TestTargetHelpers(t *testing.T) {
	tgt := &Target{
		Git:     "git@br.rnds.pro:ruby/lusnoc.git",
		Mirrors: []string{"https://gitverse.ru/rndsoft/lusnoc", "git@github.com:rndsoft/lusnoc.git"},
	}
	if got := tgt.Name(); got != "br_rnds_pro_ruby_lusnoc" {
		t.Errorf("Name() = %q", got)
	}
	want := []string{tgt.Git, tgt.Mirrors[0], tgt.Mirrors[1]}
	if got := tgt.AllURLs(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("AllURLs() = %v, ожидалось %v", got, want)
	}
}

// TestExampleFile — gitbulk.yml.example из корня репозитория всегда
// разбирается, валиден и соответствует требованиям (режимы целей,
// канонические имена каталогов).
func TestExampleFile(t *testing.T) {
	c, err := Load(filepath.Join("..", "..", "gitbulk.yml.example"))
	if err != nil {
		t.Fatalf("example не разбирается: %v", err)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("example невалиден: %v", err)
	}
	if c.Workdir != DefaultWorkdir || c.LogLevel != "info" || c.TimeoutDuration() != time.Minute {
		t.Errorf("общие поля example: %+v", c)
	}
	if !c.TwoWayEnabled() {
		t.Errorf("в example twoway верхнего уровня должен быть true")
	}
	if len(c.Repositories) != 2 {
		t.Fatalf("в example %d цели, ожидалось 2", len(c.Repositories))
	}
	first, second := c.Repositories[0], c.Repositories[1]
	// первая цель: twoway=false (базовый репозиторий), есть зеркала
	if first.TwoWayEnabled(c.TwoWayEnabled()) || len(first.Mirrors) == 0 {
		t.Errorf("первая цель example: twoway=%v, зеркал %d", first.TwoWayEnabled(true), len(first.Mirrors))
	}
	// вторая цель: наследует twoway верхнего уровня (true), есть зеркала
	if !second.TwoWayEnabled(c.TwoWayEnabled()) || second.TwoWay != nil || len(second.Mirrors) == 0 {
		t.Errorf("вторая цель example: twoway задан=%v, зеркал %d", second.TwoWay != nil, len(second.Mirrors))
	}
	// каноническое имя каталога — из адреса первой цели example
	if got, want := first.Name(), "br_rnds_pro_ruby_gitbulk"; got != want {
		t.Errorf("Name() первой цели = %q, ожидалось %q", got, want)
	}
	// имена remote цели (git + mirrors) — допустимые ref-компоненты,
	// уникальные внутри цели; первый совпадает с именем каталога
	remoteNames := make([]string, 0, len(first.Mirrors)+1)
	for _, u := range first.AllURLs() {
		rn := CanonicalName(u)
		if !remoteNameRe.MatchString(rn) {
			t.Errorf("имя remote %q (из %q) не является допустимым ref-компонентом", rn, u)
		}
		remoteNames = append(remoteNames, rn)
	}
	if remoteNames[0] != first.Name() {
		t.Errorf("имя первого remote %q ≠ имени каталога %q", remoteNames[0], first.Name())
	}
	if len(remoteNames) != len(first.Mirrors)+1 {
		t.Fatalf("имена remote первой цели = %v", remoteNames)
	}
	for i := range remoteNames {
		for j := range remoteNames {
			if i != j && remoteNames[i] == remoteNames[j] {
				t.Errorf("имена remote первой цели не уникальны: %v", remoteNames)
			}
		}
	}
}
