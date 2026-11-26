package config

import (
	"strings"
	"testing"
	"time"
)

const syncFull = `local:
  path: /var/lib/gitbulk/integration.git
remotes:
  - name: github
    url: "git@github.com:myorg/myrepo.git"
  - name: gitlab
    url: "git@gitlab.com:myorg/myrepo.git"
  - name: gitflic
    url: "ssh://git@gitflic.ru/myorg/myrepo.git"
schedule: 1h
log_level: info
timeout: 15m
`

func TestLoadSyncFull(t *testing.T) {
	c, err := LoadSync(writeConfig(t, "gitbulk.sync.yml", syncFull))
	if err != nil {
		t.Fatal(err)
	}
	if c.Local.Path != "/var/lib/gitbulk/integration.git" {
		t.Errorf("local.path = %q", c.Local.Path)
	}
	if len(c.Remotes) != 3 {
		t.Fatalf("remotes: %d, ожидалось 3", len(c.Remotes))
	}
	if c.Remotes[0].Name != "github" || c.Remotes[2].Name != "gitflic" {
		t.Errorf("remotes: %+v", c.Remotes)
	}
	if c.Schedule != "1h" || c.LogLevel != "info" || c.Timeout != "15m" {
		t.Errorf("schedule/log_level/timeout = %q/%q/%q", c.Schedule, c.LogLevel, c.Timeout)
	}
	if err := c.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
	if d, ok := c.Interval(); !ok || d != time.Hour {
		t.Errorf("Interval() = %v,%v; ожидалось 1h,true", d, ok)
	}
	if d := c.TimeoutDuration(); d != 15*time.Minute {
		t.Errorf("TimeoutDuration() = %v; ожидалось 15m", d)
	}
}

func TestLoadSyncEmptyFile(t *testing.T) {
	c, err := LoadSync(writeConfig(t, "gitbulk.sync.yml", ""))
	if err != nil {
		t.Fatalf("LoadSync: %v", err)
	}
	if c.Local.Path != "" || len(c.Remotes) != 0 {
		t.Fatalf("ожидался zero-конфиг: %+v", c)
	}
	if err := c.Validate(); err == nil {
		t.Fatal("zero-конфиг невалиден: нет local.path и remotes")
	}
	if _, ok := c.Interval(); ok {
		t.Error("Interval(): ok должен быть false без schedule")
	}
	if d := c.TimeoutDuration(); d != 0 {
		t.Errorf("TimeoutDuration() = %v; ожидалось 0", d)
	}
}

func TestSyncValidateOK(t *testing.T) {
	c := &SyncConfig{
		Local:   LocalConfig{Path: "/tmp/integration.git"},
		Remotes: []Remote{{Name: "a", URL: "u1"}, {Name: "b-2", URL: "u2"}, {Name: "c_3.d", URL: "u3"}},
	}
	if err := c.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

func TestSyncValidateErrors(t *testing.T) {
	validRemote := func(name string) Remote { return Remote{Name: name, URL: "git@example.com:o/r.git"} }

	cases := []struct {
		name    string
		mutate  func(c *SyncConfig)
		wantErr []string
	}{
		{
			name:    "пустой local.path",
			mutate:  func(c *SyncConfig) { c.Local = LocalConfig{} },
			wantErr: []string{"local.path"},
		},
		{
			name:    "нет remote",
			mutate:  func(c *SyncConfig) { c.Remotes = nil },
			wantErr: []string{"remotes"},
		},
		{
			name:    "пустое имя",
			mutate:  func(c *SyncConfig) { c.Remotes[1].Name = "" },
			wantErr: []string{"remotes[1]"},
		},
		{
			name:    "имя с ..",
			mutate:  func(c *SyncConfig) { c.Remotes[1].Name = "a..b" },
			wantErr: []string{"remotes[1]", ".."},
		},
		{
			name:    "имя из точек",
			mutate:  func(c *SyncConfig) { c.Remotes[1].Name = ".." },
			wantErr: []string{"remotes[1]"},
		},
		{
			name:    "суффикс .lock",
			mutate:  func(c *SyncConfig) { c.Remotes[1].Name = "mirror.lock" },
			wantErr: []string{"remotes[1]", ".lock"},
		},
		{
			name:    "зарезервированное heads",
			mutate:  func(c *SyncConfig) { c.Remotes[1].Name = "heads" },
			wantErr: []string{"remotes[1]", "heads"},
		},
		{
			name:    "пробел в имени",
			mutate:  func(c *SyncConfig) { c.Remotes[1].Name = "my remote" },
			wantErr: []string{"remotes[1]"},
		},
		{
			name:    "имя начинается с дефиса",
			mutate:  func(c *SyncConfig) { c.Remotes[1].Name = "-remote" },
			wantErr: []string{"remotes[1]"},
		},
		{
			name: "дубликат без учёта регистра",
			mutate: func(c *SyncConfig) {
				c.Remotes = []Remote{validRemote("GitHub"), validRemote("github")}
			},
			wantErr: []string{"remotes[1]", "GitHub", "github"},
		},
		{
			name:    "пустой url",
			mutate:  func(c *SyncConfig) { c.Remotes[1].URL = "" },
			wantErr: []string{"remotes[1].url"},
		},
		{
			name:    "кривой schedule",
			mutate:  func(c *SyncConfig) { c.Schedule = "5x" },
			wantErr: []string{"schedule", "5x"},
		},
		{
			name:    "нулевый schedule",
			mutate:  func(c *SyncConfig) { c.Schedule = "0s" },
			wantErr: []string{"schedule"},
		},
		{
			name:    "кривой timeout",
			mutate:  func(c *SyncConfig) { c.Timeout = "abc" },
			wantErr: []string{"timeout", "abc"},
		},
		{
			name:    "нулевый timeout",
			mutate:  func(c *SyncConfig) { c.Timeout = "-1h" },
			wantErr: []string{"timeout"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &SyncConfig{
				Local:   LocalConfig{Path: "/tmp/integration.git"},
				Remotes: []Remote{validRemote("a"), validRemote("b"), validRemote("c")},
			}
			tc.mutate(c)
			err := c.Validate()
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

func TestSyncIntervalAndTimeout(t *testing.T) {
	c := &SyncConfig{Local: LocalConfig{Path: "p"}, Remotes: []Remote{{Name: "a", URL: "u"}}}

	// без schedule — интервала нет
	if d, ok := c.Interval(); ok || d != 0 {
		t.Errorf("Interval() = %v,%v; ожидалось 0,false", d, ok)
	}

	c.Schedule = "30m"
	if d, ok := c.Interval(); !ok || d != 30*time.Minute {
		t.Errorf("Interval() = %v,%v; ожидалось 30m,true", d, ok)
	}

	// неразбираемый schedule: Validate ловит, Interval безопасно возвращает false
	c.Schedule = "криво"
	if _, ok := c.Interval(); ok {
		t.Error("Interval(): ok должен быть false для неразбираемого schedule")
	}
	if err := c.Validate(); err == nil {
		t.Error("Validate должен ловить кривой schedule")
	}

	c.Schedule = ""
	c.Timeout = "90s"
	if d := c.TimeoutDuration(); d != 90*time.Second {
		t.Errorf("TimeoutDuration() = %v; ожидалось 90s", d)
	}
	c.Timeout = "мусор"
	if d := c.TimeoutDuration(); d != 0 {
		t.Errorf("TimeoutDuration() = %v; ожидалось 0 для мусора", d)
	}
}

func TestSyncUnknownFieldsIgnored(t *testing.T) {
	content := syncFull + "unknown_field: значение\n"
	if _, err := LoadSync(writeConfig(t, "gitbulk.sync.yml", content)); err != nil {
		t.Errorf("неизвестные поля должны игнорироваться: %v", err)
	}
}
