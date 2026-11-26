package logging

import (
	"bytes"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestParseLevel(t *testing.T) {
	cases := []struct {
		in   string
		want slog.Level
		ok   bool
	}{
		{"", slog.LevelInfo, true},
		{"info", slog.LevelInfo, true},
		{"INFO", slog.LevelInfo, true},
		{" Info ", slog.LevelInfo, true},
		{"debug", slog.LevelDebug, true},
		{"DEBUG", slog.LevelDebug, true},
		{"warn", slog.LevelWarn, true},
		{"warning", slog.LevelWarn, true},
		{"error", slog.LevelError, true},
		{"ERROR", slog.LevelError, true},
		{"verbose", slog.LevelInfo, false},
		{"инфо", slog.LevelInfo, false},
	}
	for _, tc := range cases {
		got, err := ParseLevel(tc.in)
		if tc.ok && err != nil {
			t.Errorf("ParseLevel(%q): неожиданная ошибка: %v", tc.in, err)
			continue
		}
		if !tc.ok && err == nil {
			t.Errorf("ParseLevel(%q): ожидалась ошибка, получен уровень %v", tc.in, got)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseLevel(%q) = %v, ожидалось %v", tc.in, got, tc.want)
		}
	}
}

// TestHandlerFormat — точный формат строки при фиксированных часах:
// время UTC конвертируется в MSK (12:04:05.123 UTC → 15:04:05.123 MSK).
func TestHandlerFormat(t *testing.T) {
	var buf bytes.Buffer
	h := newHandler(slog.LevelInfo, &buf)
	h.clock = func() time.Time {
		return time.Date(2026, 11, 27, 12, 4, 5, 123000000, time.UTC)
	}
	log := slog.New(h)
	log.Info("сообщение", slog.String("phase", "fetch"), slog.String("remote", "github"))

	want := "2026-11-27 15:04:05.123 MSK INFO [phase=fetch remote=github] сообщение\n"
	if buf.String() != want {
		t.Fatalf("получено:\n%q\nожидалось:\n%q", buf.String(), want)
	}
}

func TestHandlerLevelFilter(t *testing.T) {
	var buf bytes.Buffer
	h := newHandler(slog.LevelInfo, &buf)
	log := slog.New(h)
	log.Debug("не должно печататься")
	log.Info("печатается")
	log.Error("тоже печатается")
	lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("ожидалось 2 строки, получено %d: %q", len(lines), buf.String())
	}
	if !strings.Contains(lines[0], " INFO ") || !strings.Contains(lines[1], " ERROR ") {
		t.Fatalf("неожиданные уровни: %q", buf.String())
	}
}

func TestHandlerQuoting(t *testing.T) {
	var buf bytes.Buffer
	h := newHandler(slog.LevelInfo, &buf)
	h.clock = func() time.Time { return time.Unix(0, 0) }
	log := slog.New(h)
	log.Warn("двойное [скобки] в сообщении", "msg", "два слова", "plain", "github")

	line := buf.String()
	if !strings.Contains(line, `msg="два слова"`) {
		t.Errorf("значение с пробелом должно браться в кавычки: %q", line)
	}
	if !strings.Contains(line, "plain=github") {
		t.Errorf("простое значение не должно кавычиваться: %q", line)
	}
	// сообщение с квадратными скобками печатается как есть — скобки атрибутов только у атрибутов
	if !strings.Contains(line, "двойное [скобки] в сообщении") {
		t.Errorf("сообщение искажено: %q", line)
	}
}

func TestWithAttrs(t *testing.T) {
	var buf bytes.Buffer
	h := newHandler(slog.LevelDebug, &buf)
	h.clock = func() time.Time { return time.Unix(0, 0) }
	log := slog.New(h).With(slog.String("remote", "gitlab"))
	log.Info("push", slog.String("branch", "main"))

	line := buf.String()
	if !strings.Contains(line, "[remote=gitlab branch=main]") {
		t.Errorf("атрибуты WithAttrs должны печататься перед атрибутами записи: %q", line)
	}
}

func TestNewInvalidLevelDefaultsInfo(t *testing.T) {
	var buf bytes.Buffer
	log := New("мусор", &buf)
	log.Debug("не печатается")
	log.Info("печатается")
	if !strings.Contains(buf.String(), "INFO") {
		t.Errorf("мусорный уровень должен откатываться к info: %q", buf.String())
	}
}

// TestNewOutputFormatAndMSK — формат вывода через публичный New
// и реальную конвертацию текущего времени в MSK.
func TestNewOutputFormatAndMSK(t *testing.T) {
	var buf bytes.Buffer
	before := time.Now().In(MSK)
	log := New("debug", &buf)
	log.Info("проверка", "phase", "run")
	after := time.Now().In(MSK)

	line := buf.String()
	re := regexp.MustCompile(`^(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}\.\d{3}) MSK INFO \[phase=run\] проверка\n$`)
	m := re.FindStringSubmatch(line)
	if m == nil {
		t.Fatalf("строка не соответствует формату: %q", line)
	}
	got, err := time.ParseInLocation("2006-01-02 15:04:05.000", m[1], MSK)
	if err != nil {
		t.Fatalf("не удалось разобрать время из %q: %v", m[1], err)
	}
	if got.Before(before.Add(-time.Minute)) || got.After(after.Add(time.Minute)) {
		t.Errorf("время %v вне разумного диапазона [%v; %v] — конвертация в MSK не выполнена", got, before, after)
	}
}
