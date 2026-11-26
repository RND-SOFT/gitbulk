package syncengine

// acceptance_helpers_test.go — общие фикстуры приёмочных e2e-тестов §23/§25
// (PROJECT.md) на РЕАЛЬНОМ git: bare-«удалённики» из gittest, локальный
// репозиторий движка и проверки фактического состояния refs через git.
// Моки не используются; всё — настоящий git в t.TempDir().

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RnD-Soft/gitbulk/internal/config"
	"github.com/RnD-Soft/gitbulk/internal/gitapi"
	"github.com/RnD-Soft/gitbulk/internal/gittest"
)

// accDate — счётчик дат коммитов фикстур приёмочных тестов. Значения
// заведомо больше счётчика gittest.Seed — даты коммитов фикстур строго
// возрастают и детерминированы (зона MSK, gittest.FixedDate).
var accDate atomic.Int64

// accDateEnv — изолированные идентичность и дата коммита фикстуры
// accCommit/accOrphan (поверх gittest.Env в exec).
func accDateEnv() []string {
	when := gittest.FixedDate(2_000_000 + int(accDate.Add(1)))
	return []string{
		"GIT_AUTHOR_NAME=gittest-acc",
		"GIT_AUTHOR_EMAIL=gittest-acc@localhost",
		"GIT_COMMITTER_NAME=gittest-acc",
		"GIT_COMMITTER_EMAIL=gittest-acc@localhost",
		"GIT_AUTHOR_DATE=" + when.Format(time.RFC3339),
		"GIT_COMMITTER_DATE=" + when.Format(time.RFC3339),
	}
}

// buildCfg — конфигурация RunCycle на реальных репозиториях: путь
// постоянного локального репозитория и произвольное число remote
// (имя, URL).
func buildCfg(t *testing.T, local string, remotes ...[2]string) *config.SyncConfig {
	t.Helper()
	cfg := &config.SyncConfig{
		Local:   config.LocalConfig{Path: local},
		Timeout: "2m",
	}
	for _, r := range remotes {
		cfg.Remotes = append(cfg.Remotes, config.Remote{Name: r[0], URL: r[1]})
	}
	return cfg
}

// accCluster — изолированный «кластер» синхронизации: bare-«удалённики»
// по именам и путь локального репозитория движка.
func accCluster(t *testing.T, names ...string) (remotes map[string]string, local string) {
	t.Helper()
	remotes = make(map[string]string, len(names))
	for _, n := range names {
		remotes[n] = gittest.NewRemote(t, n)
	}
	return remotes, filepath.Join(t.TempDir(), "local.git")
}

// accCfgRemotes — пары (имя, URL) для buildCfg из кластера.
func accCfgRemotes(remotes map[string]string, names ...string) [][2]string {
	out := make([][2]string, 0, len(names))
	for _, n := range names {
		out = append(out, [2]string{n, remotes[n]})
	}
	return out
}

// accSetURL — подмена URL remote в конфигурации (эмуляция недоступности
// §23.10 и её восстановления).
func accSetURL(t *testing.T, cfg *config.SyncConfig, name, url string) {
	t.Helper()
	for i, r := range cfg.Remotes {
		if r.Name == name {
			cfg.Remotes[i].URL = url
			return
		}
	}
	t.Fatalf("remote %q не найден в конфигурации", name)
}

// accRun — один полный цикл синхронизации на реальном git; критическая
// ошибка цикла (§15.4) — фейл теста.
func accRun(t *testing.T, cfg *config.SyncConfig) *Report {
	t.Helper()
	rep, err := RunCycle(context.Background(), cfg, testLogger())
	if err != nil {
		t.Fatalf("RunCycle: критическая ошибка: %v (issues: %+v)", err, rep.Issues)
	}
	return rep
}

// accRunUntil — циклы до выполнения условия cond (стабилизация состояния,
// например распространение + финализация удаления §23.6), не более max;
// фейл, если условие не достигнуто. Условие проверяется ПЕРЕД каждым
// циклом: достигнутое состояние не прогоняется лишний раз.
func accRunUntil(t *testing.T, cfg *config.SyncConfig, max int, what string, cond func() bool) []*Report {
	t.Helper()
	var reps []*Report
	for i := 0; i < max && !cond(); i++ {
		reps = append(reps, accRun(t, cfg))
	}
	if !cond() {
		t.Fatalf("состояние не достигнуто за %d циклов: %s", max, what)
	}
	return reps
}

// accGit — git-команда в каталоге repo с изолированным окружением;
// ошибка команды недопустима (фейл теста).
func accGit(t *testing.T, repo string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = repo
	cmd.Env = gittest.Env(t)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("git %s (dir=%s): %v\nstderr: %s",
			strings.Join(args, " "), repo, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String()
}

// accRef — OID ref в репозитории; "" — ref отсутствует (exit 1 от
// rev-parse --verify --quiet не считается ошибкой теста).
func accRef(t *testing.T, repo, ref string) string {
	t.Helper()
	cmd := exec.Command("git", "rev-parse", "--verify", "--quiet", ref)
	cmd.Dir = repo
	cmd.Env = gittest.Env(t)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// accTip — tip ветки branch в репозитории ("" — ветки нет).
func accTip(t *testing.T, repo, branch string) string {
	t.Helper()
	return accRef(t, repo, "refs/heads/"+branch)
}

// accBaseline — baseline remote для ветки branch в локальном репозитории
// движка ("" — baseline отсутствует).
func accBaseline(t *testing.T, local, remote, branch string) string {
	t.Helper()
	return accRef(t, local, "refs/sync/baseline/"+remote+"/heads/"+branch)
}

// accTagOID — OID тега в репозитории ("" — тега нет).
func accTagOID(t *testing.T, repo, tag string) string {
	t.Helper()
	return accRef(t, repo, "refs/tags/"+tag)
}

// accTagType — тип объекта тега: "tag" — аннотированный, "commit" — лёгкий.
func accTagType(t *testing.T, repo, tag string) string {
	t.Helper()
	return strings.TrimSpace(accGit(t, repo, "cat-file", "-t", "refs/tags/"+tag))
}

// accAncestor — является ли ancestor предком rev (git merge-base
// --is-ancestor).
func accAncestor(t *testing.T, repo, ancestor, rev string) bool {
	t.Helper()
	cmd := exec.Command("git", "merge-base", "--is-ancestor", ancestor, rev)
	cmd.Dir = repo
	cmd.Env = gittest.Env(t)
	return cmd.Run() == nil
}

// accCount — количество коммитов, достижимых из rev (детектор
// дублирующихся merge-коммитов, §16/§23.15).
func accCount(t *testing.T, repo, rev string) int {
	t.Helper()
	out := strings.TrimSpace(accGit(t, repo, "rev-list", "--count", rev))
	n, err := strconv.Atoi(out)
	if err != nil {
		t.Fatalf("rev-list --count %s: неожиданный вывод %q", rev, out)
	}
	return n
}

// accParents — OID родителей коммита rev (сам rev не включается).
func accParents(t *testing.T, repo, rev string) []string {
	t.Helper()
	fields := strings.Fields(accGit(t, repo, "rev-list", "--parents", "-n", "1", rev))
	if len(fields) < 2 {
		return nil
	}
	return fields[1:]
}

// accHeads — карта веток репозитория (короткое имя → OID).
func accHeads(t *testing.T, repo string) map[string]string {
	t.Helper()
	out := accGit(t, repo, "for-each-ref", "--format=%(refname:short) %(objectname)", "refs/heads")
	heads := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) == 2 {
			heads[parts[0]] = parts[1]
		}
	}
	return heads
}

// accClone — клон bare-репозитория во временный рабочий каталог фикстуры.
func accClone(t *testing.T, remotePath string) string {
	t.Helper()
	work := filepath.Join(t.TempDir(), "wd")
	gittest.Run(t, "", nil, "clone", remotePath, work)
	return work
}

// accCommit — коммит НОВОГО файла filename в ветку branch репозитория
// remotePath (ветка создаётся от HEAD клона при отсутствии, как
// gittest.Seed) и push в bare. Возвращает OID tip.
//
// Уникальные имена файлов дают независимые, гарантированно
// неконфликтующие изменения одной ветки из разных remote (сценарии
// слияния §23.2/§23.3); для НАСТОЯЩИХ конфликтов используется
// gittest.Seed (дописывает строки в одно и то же место data.txt).
func accCommit(t *testing.T, remotePath, branch, filename, msg string) gitapi.Hash {
	t.Helper()
	work := accClone(t, remotePath)
	if out := gittest.Run(t, work, nil, "ls-remote", "--heads", "origin", "refs/heads/"+branch); strings.TrimSpace(out) != "" {
		gittest.Run(t, work, nil, "checkout", "-q", "-B", branch, "refs/remotes/origin/"+branch)
	} else {
		gittest.Run(t, work, nil, "checkout", "-q", "-B", branch)
	}
	if err := os.WriteFile(filepath.Join(work, filename), []byte(filename+"\n"), 0o644); err != nil {
		t.Fatalf("accCommit: запись %s: %v", filename, err)
	}
	gittest.Run(t, work, nil, "add", filename)
	gittest.Run(t, work, accDateEnv(), "commit", "-m", msg)
	gittest.Run(t, work, nil, "push", "origin", "HEAD:refs/heads/"+branch)
	return gitapi.Hash(strings.TrimSpace(gittest.Run(t, work, nil, "rev-parse", "HEAD")))
}

// accOrphan — создаёт ветку branch с НЕЗАВИСИМЫМ корневым коммитом
// (git checkout --orphan): общей базы с прочими ветками remotePath нет
// (§25.4). Push в bare; возвращает OID корневого коммита.
func accOrphan(t *testing.T, remotePath, branch, filename, msg string) gitapi.Hash {
	t.Helper()
	work := accClone(t, remotePath)
	gittest.Run(t, work, nil, "checkout", "-q", "--orphan", branch)
	if out := gittest.Run(t, work, nil, "ls-files"); strings.TrimSpace(out) != "" {
		gittest.Run(t, work, nil, "rm", "-r", "-f", "-q", ".")
	}
	if err := os.WriteFile(filepath.Join(work, filename), []byte(filename+"\n"), 0o644); err != nil {
		t.Fatalf("accOrphan: запись %s: %v", filename, err)
	}
	gittest.Run(t, work, nil, "add", filename)
	gittest.Run(t, work, accDateEnv(), "commit", "-m", msg)
	gittest.Run(t, work, nil, "push", "origin", "HEAD:refs/heads/"+branch)
	return gitapi.Hash(strings.TrimSpace(gittest.Run(t, work, nil, "rev-parse", "HEAD")))
}

// accCopyAt — создаёт ветку branch в репозитории dst на коммите oid,
// доступном в клоне src (перенос «частично общей истории» между remote,
// §23.16/§23.17).
func accCopyAt(t *testing.T, src, dst, branch, oid string) {
	t.Helper()
	work := accClone(t, src)
	gittest.Run(t, work, nil, "push", dst, oid+":refs/heads/"+branch)
}

// accDeleteTag — удаляет тег прямо в bare-репозитории («тег удалили на
// удалённике», §23.13/§23.14).
func accDeleteTag(t *testing.T, bare, tag string) {
	t.Helper()
	gittest.Run(t, bare, nil, "update-ref", "-d", "refs/tags/"+tag)
}

// accSetBranch — устанавливает ветку branch bare-репозитория на коммит
// oid (воскрешение ветки поверх старой истории, §25.3-B).
func accSetBranch(t *testing.T, bare, branch, oid string) {
	t.Helper()
	gittest.Run(t, bare, nil, "update-ref", "refs/heads/"+branch, oid)
}

// accRemovePushHook — снимает pre-receive/post-receive-хуки bare
// (устранение причины отказа, §23.8/§23.9/§23.15).
func accRemovePushHook(t *testing.T, bare string) {
	t.Helper()
	for _, h := range []string{"pre-receive", "post-receive"} {
		if err := os.Remove(filepath.Join(bare, "hooks", h)); err != nil && !os.IsNotExist(err) {
			t.Fatalf("снятие хука %s в %s: %v", h, bare, err)
		}
	}
}

// accDenyDeletes — receive.denyDeletes: «сервер» отклоняет удаление веток
// при push, но принимает обычные обновления (§23.8).
func accDenyDeletes(t *testing.T, bare string, on bool) {
	t.Helper()
	value := "false"
	if on {
		value = "true"
	}
	gittest.Run(t, bare, nil, "config", "receive.denyDeletes", value)
}

// accRaceHook — post-receive-хук, эмулирующий конкурентное изменение
// «после fetch, до push» (§23.11): успешный push ветки trigger
// перемещает ветку victim на tip ветки race. Изменение появляется в
// remote ВНУТРИ цикла движка — между fetch и отправкой victim, — поэтому
// свежий pre-check (§11.1) обязан его обнаружить, а push — отклонить
// без force. Pre-receive не годится: изоляция (quarantine) запрещает
// обновление refs из pre-receive.
func accRaceHook(t *testing.T, bare, trigger, victim, race string) {
	t.Helper()
	script := "#!/bin/sh\n" +
		"while read old new ref; do\n" +
		"  if [ \"$ref\" = \"refs/heads/" + trigger + "\" ]; then\n" +
		"    git update-ref refs/heads/" + victim + " refs/heads/" + race + "\n" +
		"  fi\n" +
		"done\n" +
		"exit 0\n"
	hook := filepath.Join(bare, "hooks", "post-receive")
	if err := os.WriteFile(hook, []byte(script), 0o755); err != nil {
		t.Fatalf("accRaceHook: запись хука в %s: %v", bare, err)
	}
}

// accHasIssue — есть ли в отчёте issue, совпадающая со всеми непустыми
// полями фильтра и содержащая substr в сообщении.
func accHasIssue(rep *Report, stage, remote, branch, tag, substr string) bool {
	for _, iss := range rep.Issues {
		if stage != "" && iss.Stage != stage {
			continue
		}
		if remote != "" && iss.Remote != remote {
			continue
		}
		if branch != "" && iss.Branch != branch {
			continue
		}
		if tag != "" && iss.Tag != tag {
			continue
		}
		if substr != "" && !strings.Contains(iss.Message, substr) {
			continue
		}
		return true
	}
	return false
}

// accRequireIssue — фейл, если подходящей issue нет.
func accRequireIssue(t *testing.T, rep *Report, stage, remote, branch, tag, substr string) {
	t.Helper()
	if !accHasIssue(rep, stage, remote, branch, tag, substr) {
		t.Fatalf("в отчёте нет issue [stage=%s remote=%s ветка=%s тег=%s *%s*]: %+v",
			stage, remote, branch, tag, substr, rep.Issues)
	}
}

// accRemoteStatus — состояние remote из отчёта (nil — нет в конфигурации).
func accRemoteStatus(rep *Report, name string) *RemoteStatus {
	for i := range rep.Remotes {
		if rep.Remotes[i].Name == name {
			return &rep.Remotes[i]
		}
	}
	return nil
}

// accRequireStatus — проверка итогового статуса и кода возврата (§19).
func accRequireStatus(t *testing.T, rep *Report, st Status) {
	t.Helper()
	if rep.Status != st {
		t.Fatalf("статус = %s, ожидался %s (issues: %+v)", rep.Status, st, rep.Issues)
	}
	want := 2
	switch st {
	case StatusSuccess:
		want = exitSuccess
	case StatusPartial:
		want = exitPartial
	}
	if code := rep.ExitCode(); code != want {
		t.Fatalf("код возврата = %d, ожидался %d (статус %s)", code, want, st)
	}
}
