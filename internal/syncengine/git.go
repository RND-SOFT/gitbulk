package syncengine

import (
	"context"
	"log/slog"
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
	Health(ctx context.Context) error
	SetLogger(l *slog.Logger)
	SetNetworkTimeout(d time.Duration)

	EnsureRemote(name, url string) error
	Fetch(ctx context.Context, remote string) error
	FetchTag(ctx context.Context, remote, tag string) error
	UpdateRefs(ctx context.Context, updates []gitapi.RefUpdate) error

	Heads(ctx context.Context) (map[string]gitapi.Hash, error)
	TrackingHeads(ctx context.Context, remote string) (map[string]gitapi.Hash, error)
	Baselines(ctx context.Context, remote string) (map[string]gitapi.Hash, error)
	Tags(ctx context.Context) (map[string]gitapi.Hash, error)

	LsRemoteHeads(ctx context.Context, remote string) (map[string]gitapi.Hash, error)
	LsRemoteBranch(ctx context.Context, remote, branch string) (gitapi.Hash, bool, error)
	LsRemoteTags(ctx context.Context, remote string) (map[string]gitapi.Hash, error)

	MergeBase(ctx context.Context, a, b gitapi.Hash) (gitapi.Hash, bool, error)
	IsAncestor(ctx context.Context, a, b gitapi.Hash) (bool, error)
	MergeTree(ctx context.Context, ours, theirs gitapi.Hash) (gitapi.MergeResult, error)
	CommitTree(ctx context.Context, tree gitapi.Hash, parents []gitapi.Hash, msg string) (gitapi.Hash, error)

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
