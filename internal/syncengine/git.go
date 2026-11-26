package syncengine

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
)

// gitRepo — узкое окно движка в git-слой: ровно те методы gitapi.Repo, которые
// использует синхронизация. Интерфейс выделен для юнит-тестов: движок работает
// с состоянием (снапшоты refs) и исполняет план через gitRepo, что позволяет
// тестировать логику на мок-реализации без реального git.
//
// Компиляционное утверждение гарантирует, что gitapi.Repo всегда удовлетворяет
// интерфейсу (сигнатуры не разъедутся при правках gitapi).
var _ gitRepo = (*gitapi.Repo)(nil)

type gitRepo interface {
	Health() error
	SetLogger(l *slog.Logger)
	SetNetworkTimeout(d time.Duration)

	EnsureRemote(name, url string) error
	Fetch(ctx context.Context, remote string) error
	FetchTag(ctx context.Context, remote, tag string) error
	UpdateRefs(ctx context.Context, updates []gitapi.RefUpdate) error

	Heads() (map[string]gitapi.Hash, error)
	TrackingHeads(remote string) (map[string]gitapi.Hash, error)
	Baselines(remote string) (map[string]gitapi.Hash, error)
	Tags() (map[string]gitapi.Hash, error)

	LsRemoteHeads(ctx context.Context, remote string) (map[string]gitapi.Hash, error)
	LsRemoteBranch(ctx context.Context, remote, branch string) (gitapi.Hash, bool, error)
	LsRemoteTags(ctx context.Context, remote string) (map[string]gitapi.Hash, error)

	MergeBase(a, b gitapi.Hash) (gitapi.Hash, bool, error)
	IsAncestor(a, b gitapi.Hash) (bool, error)
	MergeTree(ours, theirs gitapi.Hash) (gitapi.MergeResult, error)
	CommitTree(tree gitapi.Hash, parents []gitapi.Hash, msg string) (gitapi.Hash, error)

	Push(ctx context.Context, remote string, sha gitapi.Hash, branch string) error
	PushDelete(ctx context.Context, remote, branch string) error
	PushTag(ctx context.Context, remote, tag string) error
}

// headRef — локальная интегрированная ветка (§4.2): refs/heads/<branch>.
func headRef(branch string) string { return "refs/heads/" + branch }

// baselineRef — базовое состояние синхронизации remote (§4.3):
// refs/sync/baseline/<remote>/heads/<branch>.
func baselineRef(remote, branch string) string {
	return "refs/sync/baseline/" + remote + "/heads/" + branch
}

// parseBaselineRef — обратное разложение baseline ref: (remote, branch, ok).
// Ветка может содержать «/», поэтому ищем компонент «/heads/» целиком.
func parseBaselineRef(ref string) (remote, branch string, ok bool) {
	const prefix = "refs/sync/baseline/"
	if !strings.HasPrefix(ref, prefix) {
		return "", "", false
	}
	rest := ref[len(prefix):]
	i := strings.Index(rest, "/heads/")
	if i <= 0 || i+len("/heads/") >= len(rest) {
		return "", "", false
	}
	return rest[:i], rest[i+len("/heads/"):], true
}

// branchOfHeadRef — короткое имя ветки для refs/heads/… (ok=false для прочих refs).
func branchOfHeadRef(ref string) (string, bool) {
	const prefix = "refs/heads/"
	if !strings.HasPrefix(ref, prefix) || len(ref) == len(prefix) {
		return "", false
	}
	return ref[len(prefix):], true
}
