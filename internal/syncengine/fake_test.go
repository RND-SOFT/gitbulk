package syncengine

// fake_test.go — мок-репозиторий для юнит-тестов движка без реального git.
//
// Фикстуры состояния:
//   - heads/baselines/tags — локальные refs движка;
//   - tracking — remote-tracking refs (данные «на момент fetch»);
//   - lsHeads/lsTags — СВЕЖИЕ данные ls-remote (могут отличаться от tracking —
//     сценарии «конкурентное изменение после fetch»);
//   - ancestors/mergeBase/mergeTree — явно задаваемые отношения историй
//     (мок не вычисляет их сам — тесты контролируют каждую ветку решений).
//
// Побочные эффекты реального git эмулируются: успешный Push/PushDelete/
// PushTag/FetchTag обновляет ls-состояние, UpdateRefs применяет транзакции
// с CAS-семантикой git update-ref --stdin.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RnD-Soft/gitbulk/internal/config"
	"github.com/RnD-Soft/gitbulk/internal/gitapi"
	"github.com/RnD-Soft/gitbulk/internal/logging"
)

// pair — ключ ошибок/журнала вида (remote, ветка/тег).
type pair [2]string

func newFake() *fakeRepo {
	return &fakeRepo{
		heads:     map[string]gitapi.Hash{},
		tracking:  map[string]map[string]gitapi.Hash{},
		baselines: map[string]map[string]gitapi.Hash{},
		tags:      map[string]gitapi.Hash{},
		lsHeads:   map[string]map[string]gitapi.Hash{},
		lsTags:    map[string]map[string]gitapi.Hash{},
		ancestors: map[[2]gitapi.Hash]bool{},
		mergeBase: map[[2]gitapi.Hash]gitapi.Hash{},
		mergeTree: map[[2]gitapi.Hash]gitapi.MergeResult{},

		ensureErr:     map[string]error{},
		fetchErr:      map[string]error{},
		lsHeadsErr:    map[string]error{},
		lsTagsErr:     map[string]error{},
		lsBranchErr:   map[pair]error{},
		pushErr:       map[pair]error{},
		pushDeleteErr: map[pair]error{},
		pushTagErr:    map[pair]error{},
		fetchTagErr:   map[pair]error{},
	}
}

type fakeRepo struct {
	heads     map[string]gitapi.Hash
	tracking  map[string]map[string]gitapi.Hash
	baselines map[string]map[string]gitapi.Hash
	tags      map[string]gitapi.Hash
	lsHeads   map[string]map[string]gitapi.Hash
	lsTags    map[string]map[string]gitapi.Hash

	ancestors map[[2]gitapi.Hash]bool
	mergeBase map[[2]gitapi.Hash]gitapi.Hash
	mergeTree map[[2]gitapi.Hash]gitapi.MergeResult

	healthErr error
	updateErr error

	ensureErr     map[string]error
	fetchErr      map[string]error
	lsHeadsErr    map[string]error
	lsTagsErr     map[string]error
	lsBranchErr   map[pair]error
	pushErr       map[pair]error
	pushDeleteErr map[pair]error
	pushTagErr    map[pair]error
	fetchTagErr   map[pair]error

	// Журнал вызовов (для утверждений).
	fetches       []string
	pushes        []pair
	pushDeletes   []pair
	pushTags      []pair
	fetchTags     []pair
	commits       []string
	refTxs        [][]gitapi.RefUpdate
	trackingReads []string
}

func (f *fakeRepo) Health(ctx context.Context) error { return f.healthErr }
func (f *fakeRepo) SetLogger(*slog.Logger)           {}
func (f *fakeRepo) SetNetworkTimeout(time.Duration)  {}

func (f *fakeRepo) EnsureRemote(name, url string) error {
	if err, ok := f.ensureErr[name]; ok {
		return err
	}
	return nil
}

func (f *fakeRepo) Fetch(ctx context.Context, remote string) error {
	if err, ok := f.fetchErr[remote]; ok {
		return err
	}
	f.fetches = append(f.fetches, remote)
	return nil
}

func (f *fakeRepo) Heads(ctx context.Context) (map[string]gitapi.Hash, error) {
	return maps.Clone(f.heads), nil
}

func (f *fakeRepo) TrackingHeads(ctx context.Context, remote string) (map[string]gitapi.Hash, error) {
	f.trackingReads = append(f.trackingReads, remote)
	return maps.Clone(f.tracking[remote]), nil
}

func (f *fakeRepo) Baselines(ctx context.Context, remote string) (map[string]gitapi.Hash, error) {
	return maps.Clone(f.baselines[remote]), nil
}

func (f *fakeRepo) Tags(ctx context.Context) (map[string]gitapi.Hash, error) {
	return maps.Clone(f.tags), nil
}

func (f *fakeRepo) LsRemoteHeads(ctx context.Context, remote string) (map[string]gitapi.Hash, error) {
	if err, ok := f.lsHeadsErr[remote]; ok {
		return nil, err
	}
	return maps.Clone(f.lsHeads[remote]), nil
}

func (f *fakeRepo) LsRemoteBranch(ctx context.Context, remote, branch string) (gitapi.Hash, bool, error) {
	if err, ok := f.lsBranchErr[pair{remote, branch}]; ok {
		return "", false, err
	}
	h, ok := f.lsHeads[remote][branch]
	return h, ok, nil
}

func (f *fakeRepo) LsRemoteTags(ctx context.Context, remote string) (map[string]gitapi.Hash, error) {
	if err, ok := f.lsTagsErr[remote]; ok {
		return nil, err
	}
	return maps.Clone(f.lsTags[remote]), nil
}

func (f *fakeRepo) MergeBase(ctx context.Context, a, b gitapi.Hash) (gitapi.Hash, bool, error) {
	base, ok := f.mergeBase[[2]gitapi.Hash{a, b}]
	return base, ok, nil
}

func (f *fakeRepo) IsAncestor(ctx context.Context, a, b gitapi.Hash) (bool, error) {
	return f.ancestors[[2]gitapi.Hash{a, b}], nil
}

func (f *fakeRepo) MergeTree(ctx context.Context, ours, theirs gitapi.Hash) (gitapi.MergeResult, error) {
	if mr, ok := f.mergeTree[[2]gitapi.Hash{ours, theirs}]; ok {
		return mr, nil
	}
	return gitapi.MergeResult{Tree: gitapi.Hash("T:" + string(ours) + "+" + string(theirs)), Clean: true}, nil
}

func (f *fakeRepo) CommitTree(ctx context.Context, tree gitapi.Hash, parents []gitapi.Hash, msg string) (gitapi.Hash, error) {
	f.commits = append(f.commits, msg)
	parts := make([]string, len(parents))
	for i, p := range parents {
		parts[i] = string(p)
	}
	return gitapi.Hash("M:" + strings.Join(parts, "+")), nil
}

func (f *fakeRepo) Push(ctx context.Context, remote string, sha gitapi.Hash, branch string) error {
	if err, ok := f.pushErr[pair{remote, branch}]; ok {
		return err
	}
	f.pushes = append(f.pushes, pair{remote, branch})
	if f.lsHeads[remote] == nil {
		f.lsHeads[remote] = map[string]gitapi.Hash{}
	}
	f.lsHeads[remote][branch] = sha
	if f.tracking[remote] == nil {
		f.tracking[remote] = map[string]gitapi.Hash{}
	}
	f.tracking[remote][branch] = sha
	return nil
}

func (f *fakeRepo) PushDelete(ctx context.Context, remote, branch string) error {
	if err, ok := f.pushDeleteErr[pair{remote, branch}]; ok {
		return err
	}
	f.pushDeletes = append(f.pushDeletes, pair{remote, branch})
	delete(f.lsHeads[remote], branch)
	delete(f.tracking[remote], branch)
	return nil
}

func (f *fakeRepo) PushTag(ctx context.Context, remote, tag string) error {
	if err, ok := f.pushTagErr[pair{remote, tag}]; ok {
		return err
	}
	oid, ok := f.tags[tag]
	if !ok {
		return fmt.Errorf("fake: тег %s отсутствует локально", tag)
	}
	f.pushTags = append(f.pushTags, pair{remote, tag})
	if f.lsTags[remote] == nil {
		f.lsTags[remote] = map[string]gitapi.Hash{}
	}
	f.lsTags[remote][tag] = oid
	return nil
}

func (f *fakeRepo) FetchTag(ctx context.Context, remote, tag string) error {
	if err, ok := f.fetchTagErr[pair{remote, tag}]; ok {
		return err
	}
	oid, ok := f.lsTags[remote][tag]
	if !ok {
		return fmt.Errorf("fake: тег %s отсутствует в remote %s", tag, remote)
	}
	f.fetchTags = append(f.fetchTags, pair{remote, tag})
	f.tags[tag] = oid
	return nil
}

// UpdateRefs — атомарная транзакция с CAS (семантика git update-ref --stdin):
// при любом несоответствии Old ни одно изменение не применяется.
func (f *fakeRepo) UpdateRefs(ctx context.Context, updates []gitapi.RefUpdate) error {
	if len(updates) == 0 {
		return nil
	}
	if f.updateErr != nil {
		return f.updateErr
	}
	f.refTxs = append(f.refTxs, slices.Clone(updates))

	for _, u := range updates {
		cur, _ := f.refValue(u.Ref)
		if u.Old != "" && cur != u.Old {
			return fmt.Errorf("fake: CAS-несовпадение для %s: есть %s, ожидался %s", u.Ref, cur, u.Old)
		}
		if u.Delete && cur == "" {
			return fmt.Errorf("fake: удаление несуществующего ref %s", u.Ref)
		}
	}
	for _, u := range updates {
		if u.Delete {
			f.setRef(u.Ref, "")
		} else {
			f.setRef(u.Ref, u.New)
		}
	}
	return nil
}

func (f *fakeRepo) refValue(ref string) (gitapi.Hash, bool) {
	switch {
	case strings.HasPrefix(ref, "refs/heads/"):
		h, ok := f.heads[mustBranchOfHead(ref)]
		return h, ok
	case strings.HasPrefix(ref, "refs/sync/baseline/"):
		remote, branch, ok := parseBaselineRef(ref)
		if !ok {
			return "", false
		}
		h, ok := f.baselines[remote][branch]
		return h, ok
	case strings.HasPrefix(ref, "refs/tags/"):
		h, ok := f.tags[strings.TrimPrefix(ref, "refs/tags/")]
		return h, ok
	}
	return "", false
}

func (f *fakeRepo) setRef(ref string, v gitapi.Hash) {
	switch {
	case strings.HasPrefix(ref, "refs/heads/"):
		branch := mustBranchOfHead(ref)
		if v == "" {
			delete(f.heads, branch)
			return
		}
		f.heads[branch] = v
	case strings.HasPrefix(ref, "refs/sync/baseline/"):
		remote, branch, ok := parseBaselineRef(ref)
		if !ok {
			return
		}
		if f.baselines[remote] == nil {
			f.baselines[remote] = map[string]gitapi.Hash{}
		}
		if v == "" {
			delete(f.baselines[remote], branch)
			return
		}
		f.baselines[remote][branch] = v
	case strings.HasPrefix(ref, "refs/tags/"):
		tag := strings.TrimPrefix(ref, "refs/tags/")
		if v == "" {
			delete(f.tags, tag)
			return
		}
		f.tags[tag] = v
	}
}

func mustBranchOfHead(ref string) string {
	b, ok := branchOfHeadRef(ref)
	if !ok {
		panic("fake: некорректный ref ветки " + ref)
	}
	return b
}

// ---- вспомогательные конструкторы фикстур ----

// setTracking — tracking-refs remote (данные на момент fetch).
func (f *fakeRepo) setTracking(remote string, heads map[string]gitapi.Hash) {
	f.tracking[remote] = maps.Clone(heads)
	if f.lsHeads[remote] == nil {
		f.lsHeads[remote] = maps.Clone(heads)
	}
}

// setBaseline — baseline-refs remote.
func (f *fakeRepo) setBaseline(remote string, heads map[string]gitapi.Hash) {
	f.baselines[remote] = maps.Clone(heads)
}

// chain — цепочка ancestry a→b (a предок b), рефлексивно для равных хэшей.
func (f *fakeRepo) chain(a, b gitapi.Hash) {
	f.ancestors[[2]gitapi.Hash{a, b}] = true
}

// base — merge-base пары (в обе стороны).
func (f *fakeRepo) base(a, b, base gitapi.Hash) {
	f.mergeBase[[2]gitapi.Hash{a, b}] = base
	f.mergeBase[[2]gitapi.Hash{b, a}] = base
}

// baselineUpdates — все update-команды транзакций, касающиеся baseline-refs
// (для утверждений «baseline обновлён/удалён одной транзакцией»).
func (f *fakeRepo) baselineUpdates() []gitapi.RefUpdate {
	var out []gitapi.RefUpdate
	for _, tx := range f.refTxs {
		for _, u := range tx {
			if strings.HasPrefix(u.Ref, "refs/sync/baseline/") {
				out = append(out, u)
			}
		}
	}
	return out
}

// headUpdates — все update-команды транзакций, касающиеся refs/heads.
func (f *fakeRepo) headUpdates() []gitapi.RefUpdate {
	var out []gitapi.RefUpdate
	for _, tx := range f.refTxs {
		for _, u := range tx {
			if strings.HasPrefix(u.Ref, "refs/heads/") {
				out = append(out, u)
			}
		}
	}
	return out
}

// ---- общие утилиты тестов ----

func testLogger() *slog.Logger { return logging.New("error", discardWriter{}) }

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }

// testRemotes — конфигурация N равноправных remote (§2.1).
func testRemotes(names ...string) []config.Remote {
	out := make([]config.Remote, 0, len(names))
	for _, n := range names {
		out = append(out, config.Remote{Name: n, URL: "fake://" + n})
	}
	return out
}

// runFakeCycle — исполнение полного цикла на моке (обход gitapi.Open).
func runFakeCycle(t *testing.T, repo *fakeRepo, remotes []config.Remote) (*Report, error) {
	t.Helper()
	cfg := &config.SyncConfig{Local: config.LocalConfig{Path: "/tmp/fake-local.git"}, Remotes: remotes}
	c := newCycle(cfg, testLogger())
	c.repo = repo
	defer c.finish()
	return c.run(context.Background())
}

// errFetch, errPush, errBoom — типовые ошибки мока.
var (
	errFetch = errors.New("сеть недоступна")
	errPush  = errors.New("отказ сервера")
	errBoom  = errors.New("катастрофа")
)

func issueCount(rep *Report, stage string) int {
	n := 0
	for _, iss := range rep.Issues {
		if iss.Stage == stage {
			n++
		}
	}
	return n
}

// parseBaselineRef — обратное разложение baseline ref: (remote, branch, ok).
// Ветка может содержать «/», поэтому ищем компонент «/heads/» целиком.
// (Тестовый хелпер: продакшн-код строит refs только в одну сторону.)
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
