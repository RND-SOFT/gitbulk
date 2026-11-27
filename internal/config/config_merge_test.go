package config

// config_merge_test.go — слияния YAML («<<»), alias'ы на коллекции и
// защита источника конфигурации от подмены путём содержимым.

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadBadMerge(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		// «<<» с сырым скаляром вместо отображения — понятная ошибка
		{"сырой скаляр", "workdir: x\n<<: 42\n", "ключа"},
		// список с не-отображением
		{"список с не-отображением", "a: &a {workdir: x}\n<<: [*a, 1]\n", "ключа"},
		// alias отображения, ссылающегося на себя, — не зацикливает разбор
		{"циклическое слияние", "x: &x\n  <<: *x\n  workdir: a\n<<: *x\n", ""},
		// два «<<» в одном отображении — как повтор ключа, ошибка (совпадает
		// с yaml.v3)
		{"два merge-ключа", "a: &a {workdir: x}\nb: &b {timeout: 1m}\n<<: *a\n<<: *b\n", "дубликат"},
		// merge-ключ указывает на не-отображение
		{"alias на скаляр", "v: &v 42\n<<: *v\n", "ключа"},
		// merge-ключ указывает на список не-отображений
		{"список скаляров", "v: &v [1]\n<<: *v\n", "ключа"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(writeConfig(t, "gitbulk.yml", tc.content))
			if err == nil {
				t.Fatal("ожидалась ошибка")
			}
			if tc.want != "" && !strings.Contains(err.Error(), tc.want) {
				t.Errorf("ошибка %q не содержит %q", err.Error(), tc.want)
			}
		})
	}

	// Само отображение и inline-отображения в списке слияния — допустимы
	// (как в yaml.v3); более ранний элемент списка перекрывает более поздний.
	c, err := Load(writeConfig(t, "gitbulk.yml", "defaults: &d {timeout: 2m}\n<<: {workdir: from-inline}\n"))
	if err != nil {
		t.Fatalf("inline-отображение в merge: %v", err)
	}
	if c.Workdir != "from-inline" {
		t.Errorf("workdir = %q, ожидался from-inline", c.Workdir)
	}
	c, err = Load(writeConfig(t, "gitbulk.yml",
		"a: &a {timeout: 2m, workdir: from-a}\n<<: [{workdir: from-list}, *a]\n"))
	if err != nil || c.Workdir != "from-list" || c.Timeout != "2m" {
		t.Errorf("список с inline-отображением: err=%v workdir=%q timeout=%q", err, c.Workdir, c.Timeout)
	}

	// Закавыченный «<<" — обычный строковый ключ (не merge): неизвестное поле.
	c, err = Load(writeConfig(t, "gitbulk.yml", "\"<<\": 1\n"))
	if err != nil || len(c.UnknownFields()) != 1 {
		t.Errorf("закавыченный «<<»: err=%v unknown=%v", err, c.UnknownFields())
	}
}

// TestLoadAliasOnCollections — alias на список («mirrors: *common»,
// «repositories: *targets») и на скаляр — обычный YAML с якорями.
func TestLoadAliasOnCollections(t *testing.T) {
	content := `common: &common ["git@example2.com:myorg/common.git"]
no: &no false
targets: &targets
  - git: "git@example.com:myorg/repo1.git"
    mirrors: *common
  - git: "git@example.com:myorg/repo2.git"
    twoway: *no
repositories: *targets
`
	c, err := Load(writeConfig(t, "gitbulk.yml", content))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Repositories) != 2 {
		t.Fatalf("repositories: %d, ожидалось 2", len(c.Repositories))
	}
	if len(c.Repositories[0].Mirrors) != 1 || c.Repositories[1].TwoWayEnabled(true) {
		t.Errorf("alias на списки/скаляры разобран неверно: %+v", c.Repositories)
	}
	if err := c.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}

	// alias на не-список там, где нужен список, — ошибка с путём поля
	_, err = Load(writeConfig(t, "gitbulk.yml", "x: &x 42\nrepositories:\n  - git: a\n    mirrors: *x\n"))
	if err == nil || !strings.Contains(err.Error(), "repositories[0]") || !strings.Contains(err.Error(), "mirrors") {
		t.Errorf("ожидалась ошибка «mirrors: ожидался список», получено %v", err)
	}
	_, err = Load(writeConfig(t, "gitbulk.yml", "x: &x {git: a}\nrepositories: *x\n"))
	if err == nil || !strings.Contains(err.Error(), "repositories") || !strings.Contains(err.Error(), "список") {
		t.Errorf("ожидалась ошибка «repositories: ожидался список», получено %v", err)
	}
}

// TestLoadSourceIsNotPath — в источник (GITBULK_CONFIG) ошибочно положили
// текст конфигурации, не являющийся JSON: понятная ошибка без содержимого
// (в адресах могут быть учётные данные).
func TestLoadSourceIsNotPath(t *testing.T) {
	secret := "S" + "3cret"
	credURL := "https://user:" + secret + "@example.com/o/r.git"
	for name, src := range map[string]string{
		"многострочный YAML": "workdir: x\nrepositories:\n  - git: \"" + credURL + "\"\n",
		"YAML в одну строку": "repositories: [{git: \"" + credURL + "\"}]",
		"поток YAML":         "[{\"git\": \"" + credURL + "\"}]",
		"слишком длинный":    strings.Repeat("a", 5000),
	} {
		_, err := Load(src)
		if err == nil {
			t.Errorf("%s: ожидалась ошибка", name)
			continue
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("%s: ошибка раскрывает содержимое источника: %v", name, err)
		}
		if !strings.Contains(err.Error(), "не является путём") {
			t.Errorf("%s: ожидалась ошибка «источник не является путём», получено %v", name, err)
		}
	}

	// путь с двоеточием — это путь, а не YAML «ключ: значение»
	path := filepath.Join(t.TempDir(), "a:b.yml")
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("путь с двоеточием должен называться в ошибке как путь: %v", err)
	}
	// многострочный JSON — допустимый встроенный документ
	c, err := Load("{\n  \"workdir\": \"x\"\n}\n")
	if err != nil || c.Workdir != "x" {
		t.Errorf("многострочный JSON: err=%v workdir=%q", err, c.Workdir)
	}
}

// TestAnchorDefinedInAnotherTarget — якорь, определённый в одной цели под
// неизвестным ключом и использованный в другой, — не «неизвестное поле»:
// цели alias'ов собираются по всему документу.
func TestAnchorDefinedInAnotherTarget(t *testing.T) {
	content := `repositories:
  - git: "git@example.com:myorg/repo1.git"
    common: &m ["git@example2.com:myorg/common.git"]
  - git: "git@example.com:myorg/repo2.git"
    mirrors: *m
`
	c, err := Load(writeConfig(t, "gitbulk.yml", content))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Repositories[1].Mirrors) != 1 {
		t.Errorf("alias на якорь другой цели не развёрнут: %+v", c.Repositories)
	}
	if len(c.UnknownFields()) != 0 {
		t.Errorf("определение якоря в цели 1 посчитано неизвестным полем: %v", c.UnknownFields())
	}
	// настоящее неизвестное поле в цели по-прежнему сообщается
	c, err = Load(writeConfig(t, "gitbulk.yml", "repositories:\n  - git: a\n    two_way: true\n"))
	if err != nil || len(c.UnknownFields()) != 1 || c.UnknownFields()[0] != "repositories[0].two_way" {
		t.Errorf("неизвестное поле цели: err=%v unknown=%v", err, c.UnknownFields())
	}
}

// TestLoadCompactContentAndBOM — компактное содержимое без пробела после
// двоеточия — тоже не путь; BOM перед документом игнорируется.
func TestLoadCompactContentAndBOM(t *testing.T) {
	secret := "S" + "3cret"
	compact := `repositories:[{"git":"https://user:` + secret + `@example.com/o/r.git"}]`
	_, err := Load(compact)
	if err == nil || strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "не является путём") {
		t.Errorf("компактное содержимое: %v", err)
	}
	_, err = Load(`{"git":"x"}: 1`) // начинается с «{», но не JSON — ошибка разбора без содержимого
	if err == nil || strings.Contains(err.Error(), `"git"`) {
		t.Errorf("ожидалась ошибка разбора без содержимого, получено %v", err)
	}

	// BOM + JSON — допустимый встроенный документ
	c, err := Load("\ufeff{\"workdir\": \"x\"}\n")
	if err != nil || c.Workdir != "x" {
		t.Errorf("JSON с BOM: err=%v workdir=%q", err, c.Workdir)
	}
	// BOM + YAML — не путь
	_, err = Load("\ufeffworkdir: x\n")
	if err == nil || !strings.Contains(err.Error(), "не является путём") {
		t.Errorf("YAML с BOM: %v", err)
	}
	// BOM перед путём к файлу не мешает чтению
	path := writeConfig(t, "gitbulk.yml", "workdir: x\n")
	c, err = Load("\ufeff" + path)
	if err != nil || c.Workdir != "x" {
		t.Errorf("путь с BOM: err=%v workdir=%q", err, c.Workdir)
	}
}
