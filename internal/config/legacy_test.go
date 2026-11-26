package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const legacyFull = `workdir: repositories
unknown_top: игнорируется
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

func TestLoadLegacyFull(t *testing.T) {
	c, err := LoadLegacy(writeConfig(t, "gitbulk.yml", legacyFull))
	if err != nil {
		t.Fatal(err)
	}
	if c.Workdir != "repositories" {
		t.Errorf("Workdir = %q, ожидалось %q", c.Workdir, "repositories")
	}
	if len(c.Repositories) != 3 {
		t.Fatalf("репозиториев %d, ожидалось 3", len(c.Repositories))
	}
	r0, r1, r2 := c.Repositories[0], c.Repositories[1], c.Repositories[2]
	if !r0.TwoWay {
		t.Errorf("repositories[0].twoway = false, ожидалось true (yaml-bool)")
	}
	if !r1.TwoWay {
		t.Errorf("repositories[1].twoway = false, ожидалось true (строка \"yes\" — ruby-формат)")
	}
	if r2.TwoWay {
		t.Errorf("repositories[2].twoway = true, ожидалось false (поле отсутствует)")
	}
	if len(r1.Mirrors) != 2 {
		t.Errorf("repositories[1].mirrors: длина %d, ожидалось 2", len(r1.Mirrors))
	}
	if len(r2.Mirrors) != 0 {
		// mirrors может отсутствовать — тогда только fetch
		t.Errorf("repositories[2].mirrors: ожидался пустой список, получено %v", r2.Mirrors)
	}
	if err := c.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

func TestLoadLegacyEmpty(t *testing.T) {
	for name, content := range map[string]string{
		"пустой файл":        "",
		"только комментарии": "# ничего нет\n",
		"пустой документ":    "---\n",
	} {
		c, err := LoadLegacy(writeConfig(t, "gitbulk.yml", content))
		if err != nil {
			t.Fatalf("%s: LoadLegacy: %v", name, err)
		}
		if c.Workdir != "" || len(c.Repositories) != 0 {
			t.Fatalf("%s: ожидался zero-конфиг, получено %+v", name, c)
		}
		// zero-конфиг разбирается без ошибки, но невалиден: workdir пуст
		if err := c.Validate(); err == nil {
			t.Errorf("%s: Validate должен требовать workdir", name)
		}
	}
}

func TestLoadLegacyNullCollections(t *testing.T) {
	content := `workdir: repositories
repositories:
`
	c, err := LoadLegacy(writeConfig(t, "gitbulk.yml", content))
	if err != nil {
		t.Fatal(err)
	}
	if c.Repositories != nil && len(c.Repositories) != 0 {
		t.Errorf("repositories: ожидался пустой список, получено %v", c.Repositories)
	}
	if err := c.Validate(); err != nil {
		t.Errorf("пустой список repositories валиден («нечего делать»): %v", err)
	}
}

func TestLoadLegacyEmptyRepositoriesList(t *testing.T) {
	c, err := LoadLegacy(writeConfig(t, "gitbulk.yml", "workdir: repositories\nrepositories: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		t.Errorf("repositories: [] валиден: %v", err)
	}
}

func TestLoadLegacyMissingFile(t *testing.T) {
	_, err := LoadLegacy(filepath.Join(t.TempDir(), "нет-такого.yml"))
	if err == nil {
		t.Fatal("ожидалась ошибка чтения")
	}
	if !strings.Contains(err.Error(), "чтение конфигурации") {
		t.Errorf("ошибка должна пояснять, что не удалось прочитать файл: %v", err)
	}
}

func TestLoadLegacyBadTwoWay(t *testing.T) {
	content := `workdir: repositories
repositories:
  - git: "git@example.com:myorg/repo1.git"
    twoway: maybe
`
	_, err := LoadLegacy(writeConfig(t, "gitbulk.yml", content))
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

func TestLoadLegacyTwoWayNumber(t *testing.T) {
	content := `workdir: repositories
repositories:
  - git: "g"
    twoway: 2
`
	_, err := LoadLegacy(writeConfig(t, "gitbulk.yml", content))
	if err == nil {
		t.Fatal("ожидалась ошибка для twoway: 2")
	}
}

func TestLoadLegacyNotMapping(t *testing.T) {
	_, err := LoadLegacy(writeConfig(t, "gitbulk.yml", "- просто\n- список\n"))
	if err == nil {
		t.Fatal("ожидалась ошибка: корень конфига должен быть объектом")
	}
}

func TestLegacyValidateErrors(t *testing.T) {
	cases := []struct {
		name    string
		content string
		wantErr []string
	}{
		{
			name:    "пустой git",
			content: "workdir: wd\nrepositories:\n  - git: \"\"\n",
			wantErr: []string{"repositories[0].git"},
		},
		{
			name:    "пустой mirror",
			content: "workdir: wd\nrepositories:\n  - git: g\n    mirrors:\n      - \"\"\n",
			wantErr: []string{"repositories[0].mirrors[0]"},
		},
	}
	for _, tc := range cases {
		c, err := LoadLegacy(writeConfig(t, "gitbulk.yml", tc.content))
		if err != nil {
			t.Fatalf("%s: LoadLegacy: %v", tc.name, err)
		}
		err = c.Validate()
		if err == nil {
			t.Fatalf("%s: Validate: ожидалась ошибка", tc.name)
		}
		for _, want := range tc.wantErr {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: ошибка %q не содержит %q", tc.name, err.Error(), want)
			}
		}
	}
}

// TestLegacyValidateDuplicatesAllowed — дубликаты git не запрещены (правило этапа).
func TestLegacyValidateDuplicatesAllowed(t *testing.T) {
	content := `workdir: wd
repositories:
  - git: "g"
  - git: "g"
`
	c, err := LoadLegacy(writeConfig(t, "gitbulk.yml", content))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		t.Errorf("дубликат git не должен быть ошибкой: %v", err)
	}
}
