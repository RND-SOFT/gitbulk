package cli

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

// captureOutput подменяет точки вывода CLI на буферы.
func captureOutput(t *testing.T) (stdout, stderr *bytes.Buffer) {
	t.Helper()
	var out, errBuf bytes.Buffer
	Stdout, Stderr = &out, &errBuf
	t.Cleanup(func() {
		Stdout, Stderr = os.Stdout, os.Stderr
	})
	return &out, &errBuf
}

func TestMirrorDefaults(t *testing.T) {
	captureOutput(t)
	var got MirrorOptions
	called := false
	code := Execute(nil, Deps{RunMirror: func(ctx context.Context, o MirrorOptions) (int, error) {
		got, called = o, true
		return 0, nil
	}})
	if code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0 (stderr: %s)", code, Stderr)
	}
	if !called {
		t.Fatal("RunMirror не вызван")
	}
	if got.ConfigPath != "./gitbulk.yml" {
		t.Errorf("ConfigPath = %q, ожидался дефолт %q", got.ConfigPath, "./gitbulk.yml")
	}
	if got.DryRun || got.TwoWay {
		t.Errorf("DryRun/TwoWay должны быть false по умолчанию: %+v", got)
	}
	if got.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %v, ожидался info", got.LogLevel)
	}
}

func TestMirrorFlagOverEnvOverDefault(t *testing.T) {
	captureOutput(t)
	t.Setenv("GITBULK_CONFIG", "/from-env.yml")
	t.Setenv("GITBULK_DRYRUN", "yes")
	t.Setenv("GITBULK_TWOWAY", "0") // толерантный false из ENV

	var got MirrorOptions
	code := Execute([]string{"--config", "/from-flag.yml"}, Deps{RunMirror: func(ctx context.Context, o MirrorOptions) (int, error) {
		got = o
		return 0, nil
	}})
	if code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0 (stderr: %s)", code, Stderr)
	}
	// явный флаг сильнее ENV
	if got.ConfigPath != "/from-flag.yml" {
		t.Errorf("ConfigPath = %q, ожидался /from-flag.yml (флаг > ENV)", got.ConfigPath)
	}
	// незаданный флаг берёт ENV
	if !got.DryRun {
		t.Errorf("DryRun = false, ожидался true из ENV GITBULK_DRYRUN=yes")
	}
	if got.TwoWay {
		t.Errorf("TwoWay = true, ожидался false из ENV GITBULK_TWOWAY=0")
	}
}

func TestMirrorEnvOnly(t *testing.T) {
	captureOutput(t)
	t.Setenv("GITBULK_CONFIG", "/from-env.yml")
	t.Setenv("GITBULK_DRYRUN", "on")

	var got MirrorOptions
	code := Execute(nil, Deps{RunMirror: func(ctx context.Context, o MirrorOptions) (int, error) {
		got = o
		return 0, nil
	}})
	if code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0", code)
	}
	if got.ConfigPath != "/from-env.yml" {
		t.Errorf("ConfigPath = %q, ожидался /from-env.yml из ENV", got.ConfigPath)
	}
	if !got.DryRun {
		t.Errorf("DryRun = false, ожидался true из ENV (on)")
	}
}

func TestMirrorSubcommand(t *testing.T) {
	captureOutput(t)
	var got MirrorOptions
	called := false
	code := Execute([]string{"mirror", "--dryrun", "--twoway", "--config", "/m.yml"}, Deps{
		RunMirror: func(ctx context.Context, o MirrorOptions) (int, error) {
			got, called = o, true
			return 0, nil
		},
		RunSync: func(ctx context.Context, o SyncOptions) (int, error) {
			t.Error("RunSync не должен вызываться")
			return 1, nil
		},
	})
	if code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0", code)
	}
	if !called {
		t.Fatal("RunMirror не вызван")
	}
	if !got.DryRun || !got.TwoWay || got.ConfigPath != "/m.yml" {
		t.Errorf("MirrorOptions = %+v", got)
	}
}

func TestLogLevelPrecedence(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		env     string
		want    slog.Level
		wantArg string // уточнение только для аргументов
	}{
		{name: "дефолт", env: "", want: slog.LevelInfo},
		{name: "ENV debug", env: "debug", want: slog.LevelDebug},
		{name: "ENV WARN", env: "WARN", want: slog.LevelWarn},
		{name: "ENV error", env: "error", want: slog.LevelError},
		{name: "флаг --debug", args: []string{"--debug"}, env: "warn", want: slog.LevelDebug},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			captureOutput(t)
			if tc.env == "" {
				t.Setenv("LOG_LEVEL", "")
			} else {
				t.Setenv("LOG_LEVEL", tc.env)
			}
			var got slog.Level
			code := Execute(tc.args, Deps{RunMirror: func(ctx context.Context, o MirrorOptions) (int, error) {
				got = o.LogLevel
				return 0, nil
			}})
			if code != 0 {
				t.Fatalf("код возврата = %d, ожидался 0 (stderr: %s)", code, Stderr)
			}
			if got != tc.want {
				t.Errorf("LogLevel = %v, ожидался %v", got, tc.want)
			}
		})
	}

	t.Run("мусорный LOG_LEVEL — код 2", func(t *testing.T) {
		captureOutput(t)
		t.Setenv("LOG_LEVEL", "verbose")
		code := Execute(nil, Deps{RunMirror: func(ctx context.Context, o MirrorOptions) (int, error) {
			t.Error("RunMirror не должен вызываться")
			return 0, nil
		}})
		if code != 2 {
			t.Fatalf("код возврата = %d, ожидался 2", code)
		}
	})
}

func TestSyncOptions(t *testing.T) {
	t.Run("флаги", func(t *testing.T) {
		captureOutput(t)
		var got SyncOptions
		code := Execute([]string{"sync", "--config", "/s.yml", "--interval", "90m", "--debug"}, Deps{
			RunSync: func(ctx context.Context, o SyncOptions) (int, error) {
				got = o
				return 0, nil
			},
			RunMirror: func(ctx context.Context, o MirrorOptions) (int, error) {
				t.Error("RunMirror не должен вызываться")
				return 1, nil
			},
		})
		if code != 0 {
			t.Fatalf("код возврата = %d, ожидался 0 (stderr: %s)", code, Stderr)
		}
		if got.ConfigPath != "/s.yml" || got.Interval != 90*time.Minute || got.LogLevel != slog.LevelDebug {
			t.Errorf("SyncOptions = %+v", got)
		}
	})

	t.Run("ENV", func(t *testing.T) {
		captureOutput(t)
		t.Setenv("GITBULK_SYNC_CONFIG", "/env-sync.yml")
		var got SyncOptions
		code := Execute([]string{"sync"}, Deps{RunSync: func(ctx context.Context, o SyncOptions) (int, error) {
			got = o
			return 0, nil
		}})
		if code != 0 {
			t.Fatalf("код возврата = %d, ожидался 0", code)
		}
		if got.ConfigPath != "/env-sync.yml" {
			t.Errorf("ConfigPath = %q, ожидался /env-sync.yml из ENV", got.ConfigPath)
		}
		if got.Interval != 0 {
			t.Errorf("Interval = %v, ожидался 0 (не задан)", got.Interval)
		}
	})

	t.Run("дефолт", func(t *testing.T) {
		captureOutput(t)
		var got SyncOptions
		code := Execute([]string{"sync"}, Deps{RunSync: func(ctx context.Context, o SyncOptions) (int, error) {
			got = o
			return 0, nil
		}})
		if code != 0 {
			t.Fatalf("код возврата = %d, ожидался 0", code)
		}
		if got.ConfigPath != "./gitbulk.sync.yml" {
			t.Errorf("ConfigPath = %q, ожидался дефолт", got.ConfigPath)
		}
	})

	t.Run("отрицательный интервал", func(t *testing.T) {
		captureOutput(t)
		code := Execute([]string{"sync", "--interval", "-5s"}, Deps{RunSync: func(ctx context.Context, o SyncOptions) (int, error) {
			t.Error("RunSync не должен вызываться")
			return 0, nil
		}})
		if code != 2 {
			t.Fatalf("код возврата = %d, ожидался 2", code)
		}
	})

	t.Run("кривое значение интервала", func(t *testing.T) {
		captureOutput(t)
		code := Execute([]string{"sync", "--interval", "5x"}, Deps{RunSync: func(ctx context.Context, o SyncOptions) (int, error) {
			t.Error("RunSync не должен вызываться")
			return 0, nil
		}})
		if code != 2 {
			t.Fatalf("код возврата = %d, ожидался 2", code)
		}
	})
}

func TestUnknownCommandAndFlag(t *testing.T) {
	_, stderr := captureOutput(t)
	deps := Deps{
		RunMirror: func(ctx context.Context, o MirrorOptions) (int, error) {
			t.Error("RunMirror не должен вызываться")
			return 0, nil
		},
		RunSync: func(ctx context.Context, o SyncOptions) (int, error) {
			t.Error("RunSync не должен вызываться")
			return 0, nil
		},
	}
	if code := Execute([]string{"несуществующая"}, deps); code != 2 {
		t.Errorf("неизвестная команда: код = %d, ожидался 2", code)
	}
	if code := Execute([]string{"--bogus"}, deps); code != 2 {
		t.Errorf("неизвестный флаг: код = %d, ожидался 2", code)
	}
	out := stderr.String()
	if !strings.Contains(out, "gitbulk help") {
		t.Errorf("stderr должен содержать подсказку «gitbulk help»: %q", out)
	}
}

func TestHelpOutput(t *testing.T) {
	stdout, _ := captureOutput(t)
	code := Execute([]string{"help"}, Deps{})
	if code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0", code)
	}
	help := stdout.String()
	for _, want := range []string{"mirror", "sync", "version", "GITBULK_CONFIG", "ПРИМЕРЫ", "ПЕРЕМЕННЫЕ ОКРУЖЕНИЯ", "LOG_LEVEL"} {
		if !strings.Contains(help, want) {
			t.Errorf("справка не содержит %q:\n%s", want, help)
		}
	}

	stdout, _ = captureOutput(t)
	code = Execute([]string{"help", "sync"}, Deps{})
	if code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0", code)
	}
	syncHelp := stdout.String()
	for _, want := range []string{"GITBULK_SYNC_CONFIG", "--interval", "gitbulk.sync.yml"} {
		if !strings.Contains(syncHelp, want) {
			t.Errorf("справка sync не содержит %q:\n%s", want, syncHelp)
		}
	}

	stdout, _ = captureOutput(t)
	code = Execute([]string{"help", "mirror"}, Deps{})
	if code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0", code)
	}
	if !strings.Contains(stdout.String(), "GITBULK_TWOWAY") {
		t.Errorf("справка mirror не содержит GITBULK_TWOWAY:\n%s", stdout.String())
	}

	// --help эквивалентен help
	stdout, _ = captureOutput(t)
	if code := Execute([]string{"--help"}, Deps{}); code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0", code)
	}
	if !strings.Contains(stdout.String(), "GITBULK_CONFIG") {
		t.Errorf("--help должен печатать ту же справку:\n%s", stdout.String())
	}
}

func TestVersionOutput(t *testing.T) {
	stdout, _ := captureOutput(t)
	code := Execute([]string{"version"}, Deps{})
	if code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0", code)
	}
	out := stdout.String()
	if !strings.Contains(out, "gitbulk "+Version+"\n") {
		t.Errorf("version должна печатать «gitbulk %s»: %q", Version, out)
	}
	if !strings.Contains(out, runtime.Version()) {
		t.Errorf("version должна печатать версию Go %s: %q", runtime.Version(), out)
	}
}

func TestDepsExitCodes(t *testing.T) {
	cases := []struct {
		name    string
		code    int
		err     error
		wantRet int
	}{
		{"успех", 0, nil, 0},
		{"ошибка с кодом", 2, errFake("модуль в разработке"), 2},
		{"ошибка без кода — 1", 0, errFake("сбой"), 1},
		{"код без ошибки", 1, nil, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			captureOutput(t)
			got := Execute(nil, Deps{RunMirror: func(ctx context.Context, o MirrorOptions) (int, error) {
				return tc.code, tc.err
			}})
			if got != tc.wantRet {
				t.Errorf("код возврата = %d, ожидался %d", got, tc.wantRet)
			}
		})
	}
}

func TestMirrorBadEnvBool(t *testing.T) {
	captureOutput(t)
	t.Setenv("GITBULK_DRYRUN", "наверное")
	code := Execute(nil, Deps{RunMirror: func(ctx context.Context, o MirrorOptions) (int, error) {
		t.Error("RunMirror не должен вызываться при мусорном ENV")
		return 0, nil
	}})
	if code != 2 {
		t.Fatalf("код возврата = %d, ожидался 2", code)
	}
}

func TestSyncFlagBeatsLegacyDefault(t *testing.T) {
	// у sync свой --config: ENV legacy-режима не должен на него влиять
	captureOutput(t)
	t.Setenv("GITBULK_CONFIG", "/legacy.yml")
	var got SyncOptions
	code := Execute([]string{"sync"}, Deps{RunSync: func(ctx context.Context, o SyncOptions) (int, error) {
		got = o
		return 0, nil
	}})
	if code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0", code)
	}
	if got.ConfigPath != "./gitbulk.sync.yml" {
		t.Errorf("ConfigPath = %q, ожидался sync-дефолт, а не legacy ENV", got.ConfigPath)
	}
}

func TestHelpUnknownTopic(t *testing.T) {
	stdout, _ := captureOutput(t)
	code := Execute([]string{"help", "нет-такой-команды"}, Deps{})
	if code != 0 {
		// поведение cobra: вывод подсказки, код 0
		t.Fatalf("код возврата = %d, ожидался 0", code)
	}
	if !strings.Contains(stdout.String(), "Неизвестная тема справки") {
		t.Errorf("ожидалось сообщение о неизвестной теме: %q", stdout.String())
	}
}

type errFake string

func (e errFake) Error() string { return string(e) }
