// Package logging — логирование gitbulk на стандартном log/slog.
//
// Формат строки:
//
//	2026-11-27 15:04:05.123 MSK INFO [phase=fetch remote=github] сообщение
//
// Правила пакета:
//   - время ВСЕГДА выводится в MSK (правило проекта: конвертация в MSK обязательна);
//   - атрибуты печатаются компактно: [ключ=значение другой_ключ=значение];
//     поля remote/branch/tag/phase добавляются на местах вызова через slog.Attr;
//   - уровень задаётся строкой (debug/info/warn/error), пустая строка = info;
//   - цвет включается только для TTY (отключается NO_COLOR): атрибуты —
//     тёмно-серые, ошибки — красные, MarkTarget/MarkReport — коричневый
//     и ярко-зелёный.
package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

// colorKey — зарезервированный ключ атрибута-маркера цвета: значение
// управляет цветом строки и не попадает в вывод.
const colorKey = "_цвет"

// Имена маркеров цвета (значения атрибута colorKey).
const (
	colorTarget = "target"
	colorReport = "report"
	colorError  = "error"
)

// ANSI-коды.
const (
	ansiReset = "\x1b[0m"
	ansiRed   = "\x1b[31m" // красный
	ansiGreen = "\x1b[92m" // ярко-зелёный
	ansiBrown = "\x1b[33m" // коричневый (тёмно-жёлтый)
	ansiGray  = "\x1b[90m" // тёмно-серый
)

// MarkTarget — маркер строки начала обработки цели: сообщение коричневое.
func MarkTarget() slog.Attr { return slog.String(colorKey, colorTarget) }

// MarkReport — маркер итоговой строки (окончание обработки): сообщение
// ярко-зелёное.
func MarkReport() slog.Attr { return slog.String(colorKey, colorReport) }

// MarkError — маркер строки ошибки: строка красная. Для записей уровня
// ERROR применяется автоматически; маркер нужен на остальных уровнях.
func MarkError() slog.Attr { return slog.String(colorKey, colorError) }

// colorANSI — ANSI-код по имени маркера; пустая строка — без цвета.
func colorANSI(name string) string {
	switch name {
	case colorTarget:
		return ansiBrown
	case colorReport:
		return ansiGreen
	case colorError:
		return ansiRed
	default:
		return ""
	}
}

// MSK — фиксированная зона UTC+3.
//
// Используется time.FixedZone, а не загрузка IANA-зоны Europe/Moscow:
// бинарник не должен зависеть от наличия tzdata на целевой системе
// (например, контейнеры scratch/distroless) — FixedZone всегда доступен.
var MSK = time.FixedZone("MSK", 3*60*60)

// timeLayout — формат времени. Суффикс «MSK» дописывается отдельно,
// чтобы литерал не был спутан с layout-токенами пакета time (например «MST»).
const timeLayout = "2006-01-02 15:04:05.000"

// ParseLevel разбирает имя уровня логирования (debug/info/warn/error),
// регистронезависимо. Пустая строка и "info" означают INFO.
func ParseLevel(s string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, fmt.Errorf("неизвестный уровень логирования %q (допустимы: debug, info, warn, error)", s)
	}
}

// New создаёт логгер с уровнем level и выводом в w.
// Некорректное имя уровня трактуется как info: сам логгер не должен
// рушить запуск из-за мусорного значения (значение ENV).
func New(level string, w io.Writer) *slog.Logger {
	lvl, err := ParseLevel(level)
	if err != nil {
		lvl = slog.LevelInfo
	}
	return slog.New(newHandler(lvl, w))
}

// handler — минимальный кастомный обработчик slog: время в MSK,
// компактные атрибуты [k=v], ANSI-цвета для TTY.
type handler struct {
	level  slog.Leveler
	out    io.Writer
	prefix []string         // атрибуты, добавленные через WithAttrs
	groups []string         // префиксы групп: g1.g2.ключ
	clock  func() time.Time // источник времени; подменяется в тестах
	colors bool             // ANSI-цвета; включаются только для TTY
}

func newHandler(level slog.Leveler, w io.Writer) *handler {
	return &handler{level: level, out: w, clock: time.Now, colors: colorsEnabled(w)}
}

// colorsEnabled — ANSI-цвета только для интерактивного вывода: writer —
// TTY и NO_COLOR не задан (https://no-color.org). Перенаправление в файл
// или пайп оставляет лог монохромным.
func colorsEnabled(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	if err != nil {
		return false
	}
	return st.Mode()&os.ModeCharDevice != 0
}

// Enabled реализует slog.Handler.
func (h *handler) Enabled(_ context.Context, l slog.Level) bool {
	return h.level != nil && l >= h.level.Level()
}

// Handle печатает запись вида:
// 2026-11-27 15:04:05.123 MSK INFO [phase=fetch remote=github] сообщение
//
// Цвета (colors): атрибуты — тёмно-серые, сообщение — цветом маркера
// (MarkTarget/MarkReport); ошибки (уровень ERROR или MarkError) — красная
// вся строка после времени.
func (h *handler) Handle(_ context.Context, r slog.Record) error {
	msgColor := ""
	if r.Level >= slog.LevelError {
		msgColor = ansiRed
	}
	attrs := make([]string, 0, r.NumAttrs()+len(h.prefix))
	attrs = append(attrs, h.prefix...)
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == colorKey {
			if c := colorANSI(a.Value.Resolve().String()); c != "" && r.Level < slog.LevelError {
				msgColor = c
			}
			return true
		}
		if s := h.formatAttr(a); s != "" {
			attrs = append(attrs, s)
		}
		return true
	})

	attrPart := ""
	if len(attrs) > 0 {
		attrPart = "[" + strings.Join(attrs, " ") + "]"
	}

	var b strings.Builder
	b.WriteString(h.clock().In(MSK).Format(timeLayout))
	b.WriteString(" MSK ")

	switch {
	case !h.colors:
		b.WriteString(r.Level.String())
		b.WriteByte(' ')
		if attrPart != "" {
			b.WriteString(attrPart)
			b.WriteByte(' ')
		}
		b.WriteString(r.Message)
	case msgColor == ansiRed:
		b.WriteString(ansiRed)
		b.WriteString(r.Level.String())
		b.WriteByte(' ')
		if attrPart != "" {
			b.WriteString(attrPart)
			b.WriteByte(' ')
		}
		b.WriteString(r.Message)
		b.WriteString(ansiReset)
	default:
		b.WriteString(r.Level.String())
		b.WriteByte(' ')
		if attrPart != "" {
			b.WriteString(ansiGray)
			b.WriteString(attrPart)
			b.WriteString(ansiReset)
			b.WriteByte(' ')
		}
		if msgColor != "" {
			b.WriteString(msgColor)
			b.WriteString(r.Message)
			b.WriteString(ansiReset)
		} else {
			b.WriteString(r.Message)
		}
	}
	b.WriteByte('\n')

	_, err := io.WriteString(h.out, b.String())
	return err
}

// WithAttrs реализует slog.Handler: атрибуты запоминаются и печатаются
// перед атрибутами самой записи. Маркер цвета в With не поддерживается
// и отбрасывается.
func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	prefixed := make([]string, 0, len(h.prefix)+len(attrs))
	prefixed = append(prefixed, h.prefix...)
	for _, a := range attrs {
		if a.Key == colorKey {
			continue
		}
		if s := h.formatAttr(a); s != "" {
			prefixed = append(prefixed, s)
		}
	}
	return &handler{level: h.level, out: h.out, prefix: prefixed, groups: h.groups, clock: h.clock, colors: h.colors}
}

// WithGroup реализует slog.Handler: имя группы становится префиксом ключей.
func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	groups := make([]string, 0, len(h.groups)+1)
	groups = append(groups, h.groups...)
	groups = append(groups, name)
	return &handler{level: h.level, out: h.out, prefix: h.prefix, groups: groups, clock: h.clock, colors: h.colors}
}

// formatAttr — «ключ=значение» с учётом групп; пустые атрибуты пропускаются.
func (h *handler) formatAttr(a slog.Attr) string {
	if a.Equal(slog.Attr{}) {
		return ""
	}
	a.Value = a.Value.Resolve()
	key := a.Key
	if len(h.groups) > 0 {
		key = strings.Join(h.groups, ".") + "." + a.Key
	}
	return key + "=" + quoteValue(a.Value.String())
}

// quoteValue — компактность важнее строгой машинности: кавычки добавляются
// только при пробелах и спецсимволах, чтобы [remote=github] оставался читаемым.
func quoteValue(s string) string {
	if strings.ContainsAny(s, " \t\n\r\"=[]") {
		return strconv.Quote(s)
	}
	return s
}
