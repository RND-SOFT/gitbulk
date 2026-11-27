package gitapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// DefaultNetworkTimeout — таймаут по умолчанию для сетевых операций
// (fetch / ls-remote / push), если у контекста нет собственного дедлайна.
const DefaultNetworkTimeout = 15 * time.Minute

// serviceHead — служебная цель HEAD bare-репозитория, живёт ВНЕ refs/heads,
// поэтому НЕ может конфликтовать ни с одной синхронизируемой веткой.
// Никогда не синхронизируется: движок HEAD не читает. Нужна как «якорь»,
// чтобы после удаления всех синхронизируемых веток HEAD не остался висящим
// на несуществующей рабочей ветке.
const serviceHead = "refs/gitbulk/service-head"

// Repo — постоянный локальный BARE-репозиторий gitbulk (интеграционный).
// По спецификации (§3.1) одновременно работает один экземпляр синхронизации,
// поэтому методы не рассчитаны на конкурентный доступ из нескольких потоков.
type Repo struct {
	dir            string
	logger         *slog.Logger
	networkTimeout time.Duration
}

// Open открывает (или создаёт) постоянный bare-репозиторий в dir.
//
// Каталога нет → `git init --bare`. Каталог есть → проверка валидности
// (`git rev-parse --git-dir`) и bare-статуса. Открытие существующего
// репозитория не должно ломать его: все служебные настройки идемпотентны.
func Open(dir string) (*Repo, error) {
	if dir == "" {
		return nil, fmt.Errorf("gitapi: не задан путь к репозиторию")
	}
	r := &Repo{dir: dir, logger: slog.Default(), networkTimeout: DefaultNetworkTimeout}
	ctx := context.Background()

	info, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Каталога нет — создаём и инициализируем bare-репозиторий.
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("gitapi: не удалось создать каталог %s: %w", dir, err)
		}
		if _, err := r.git(ctx, "init", "--bare", "."); err != nil {
			return nil, fmt.Errorf("git init --bare %s: %w", dir, err)
		}
	case err != nil:
		return nil, fmt.Errorf("gitapi: не удалось прочитать %s: %w", dir, err)
	case !info.IsDir():
		return nil, fmt.Errorf("gitapi: %s не является каталогом", dir)
	default:
		if _, err := r.git(ctx, "rev-parse", "--git-dir"); err != nil {
			return nil, fmt.Errorf("gitapi: %s не является git-репозиторием: %w", dir, err)
		}
		out, err := r.git(ctx, "rev-parse", "--is-bare-repository")
		if err != nil {
			return nil, fmt.Errorf("gitapi: %s: %w", dir, err)
		}
		if strings.TrimSpace(out) != "true" {
			return nil, fmt.Errorf("gitapi: %s не является bare-репозиторием, ожидается bare", dir)
		}
	}

	// Служебные настройки применяются и при создании, и при каждом открытии —
	// идемпотентно, открытие существующего репозитория его не ломает.

	// Авто-gc отключаем: служебный репозиторий, объёмом управляет администратор;
	// внезапный gc посреди серии обновлений refs — лишний источник сбоев.
	if _, err := r.git(ctx, "config", "gc.auto", "0"); err != nil {
		return nil, fmt.Errorf("git config gc.auto 0: %w", err)
	}
	// Служебный HEAD (см. serviceHead).
	if _, err := r.git(ctx, "symbolic-ref", "HEAD", serviceHead); err != nil {
		return nil, fmt.Errorf("git symbolic-ref HEAD %s: %w", serviceHead, err)
	}
	return r, nil
}

// Dir возвращает каталог репозитория.
func (r *Repo) Dir() string { return r.dir }

// SetLogger задаёт логгер команд (nil → slog.Default()).
func (r *Repo) SetLogger(l *slog.Logger) {
	if l == nil {
		l = slog.Default()
	}
	r.logger = l
}

// SetNetworkTimeout задаёт таймаут сетевых операций для контекстов без
// собственного дедлайна (d <= 0 → DefaultNetworkTimeout).
func (r *Repo) SetNetworkTimeout(d time.Duration) {
	if d <= 0 {
		d = DefaultNetworkTimeout
	}
	r.networkTimeout = d
}

// log возвращает логгер репозитория.
func (r *Repo) log() *slog.Logger {
	if r.logger == nil {
		return slog.Default()
	}
	return r.logger
}

// netCtx гарантирует дедлайн сетевой операции: если у ctx нет дедлайна,
// добавляется сетевой таймаут репозитория.
func (r *Repo) netCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	if r.networkTimeout <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, r.networkTimeout)
}

// git выполняет git-команду в каталоге репозитория.
func (r *Repo) git(ctx context.Context, args ...string) (string, error) {
	return runGitIO(ctx, r.dir, r.log(), "", nil, args...)
}

// gitEnv — то же, но с дополнительными переменными окружения поверх
// унаследованного os.Environ() (например, идентичность для commit-tree).
func (r *Repo) gitEnv(ctx context.Context, extraEnv []string, args ...string) (string, error) {
	return runGitIO(ctx, r.dir, r.log(), "", extraEnv, args...)
}

// gitStdin — то же, но с подачей данных на stdin (update-ref --stdin).
func (r *Repo) gitStdin(ctx context.Context, stdin string, args ...string) (string, error) {
	return runGitIO(ctx, r.dir, r.log(), stdin, nil, args...)
}

// userInfoRe — userinfo в URL (user, user:pass, token) — маскируется
// перед выводом: git печатает URL как есть, и секрет из адреса вида
// «https://user:token@example.com/org/repo.git» не должен попадать в логи
// и ошибки. Всё до ПОСЛЕДНЕГО «@» в части адреса до первого «/» — userinfo
// по грамматике URL, поэтому пароль, содержащий «@», тоже не утекает.
var userInfoRe = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^\s/]+@`)

// RedactSecrets маскирует userinfo URL в строке — для логов, ошибок и
// сообщений: «https://user:token@example.com/o/r.git» → «https://***@example.com/o/r.git».
//
// scp-подобные адреса «git@host:path» не маскируются: имя пользователя
// («git») секретом не является.
func RedactSecrets(s string) string {
	return userInfoRe.ReplaceAllString(s, "${1}***@")
}

// gitExitError — ошибка завершения git-команды: код выхода и хвосты вывода.
type gitExitError struct {
	args   []string
	code   int
	stderr string
	stdout string
}

func (e *gitExitError) Error() string {
	var b strings.Builder
	b.WriteString("git ")
	b.WriteString(RedactSecrets(strings.Join(e.args, " ")))
	if e.code >= 0 {
		fmt.Fprintf(&b, " (код %d)", e.code)
	}
	if e.stderr != "" {
		b.WriteString(": ")
		b.WriteString(RedactSecrets(e.stderr))
	}
	if e.stdout != "" {
		fmt.Fprintf(&b, " [stdout: %s]", RedactSecrets(e.stdout))
	}
	return b.String()
}

// exitCodeOf извлекает код выхода git из ошибки (например, для отличия
// «нет общей базы» merge-base (exit 1) от настоящих ошибок).
func exitCodeOf(err error) (int, bool) {
	var ge *gitExitError
	if errors.As(err, &ge) {
		return ge.code, true
	}
	return 0, false
}

// errTailLimit — сколько байт хвоста вывода включать в ошибки и debug-логи.
const errTailLimit = 2000

// tail возвращает хвост s не длиннее limit байт, по возможности с начала
// строки; NUL-байты заменяются пробелами (в тексте ошибки они неинформативны).
func tail(s string, limit int) string {
	s = strings.ReplaceAll(s, "\x00", " ")
	if len(s) > limit {
		s = s[len(s)-limit:]
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
	}
	return strings.TrimSpace(s)
}

// runGit — единый ранер всех git-команд. Важно, что код запуска ОДИН:
// консистентные окружение, логи и формат ошибок.
func runGit(ctx context.Context, dir string, logger *slog.Logger, extraEnv []string, args ...string) (string, error) {
	return runGitIO(ctx, dir, logger, "", extraEnv, args...)
}

// runGitIO — базовый ранер: наследует os.Environ(), ДОБАВЛЯЕТ
// GIT_TERMINAL_PROMPT=0 и extraEnv, опционально подаёт stdin.
//
// GIT_TERMINAL_PROMPT=0 обязателен: без него cron-запуск, у которого
// credentials-хелпер решит спросить пароль, повиснет навсегда.
//
// Таймаут берётся из ctx (exec.CommandContext убивает процесс); по истечении
// или отмене контекста возвращается ошибка с пометкой «таймаут»/«отмена
// контекста».
//
// Аргументы команды и хвост stderr логируются на debug-уровне logger.
func runGitIO(ctx context.Context, dir string, logger *slog.Logger, stdin string, extraEnv []string, args ...string) (string, error) {
	if logger == nil {
		logger = slog.Default()
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(append(os.Environ(), "GIT_TERMINAL_PROMPT=0"), extraEnv...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out := stdout.String()

	logCmd := func(note string) {
		logger.Debug(note,
			"cmd", RedactSecrets(strings.Join(args, " ")),
			"stderr", RedactSecrets(tail(stderr.String(), errTailLimit)))
	}

	if err != nil {
		// Контекст истёк или отменён — помечаем особым образом («транспортная
		// или нет» — классифицирует движок, наша задача — пометить).
		if ctxErr := ctx.Err(); ctxErr != nil {
			kind := "таймаут"
			if errors.Is(ctxErr, context.Canceled) {
				kind = "отмена контекста"
			}
			logCmd("git прерван: " + kind)
			return "", fmt.Errorf("%s git %s: %w (stderr: %s)",
				kind, RedactSecrets(strings.Join(args, " ")), ctxErr,
				RedactSecrets(tail(stderr.String(), errTailLimit)))
		}
		if errors.Is(err, exec.ErrNotFound) {
			logCmd("git не найден в PATH")
			return "", fmt.Errorf("git не найден в PATH: %w", err)
		}
		code := -1
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		}
		logCmd("git завершился с ошибкой")
		return out, &gitExitError{
			args:   args,
			code:   code,
			stderr: tail(stderr.String(), errTailLimit),
			stdout: tail(out, errTailLimit),
		}
	}
	logCmd("git выполнен")
	return out, nil
}
