package syncengine

import (
	"context"
	"strings"
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
)

// TestTagsSpreadLocal — §13.3: локальный тег отправляется в remote, где его
// нет (распространение и восстановление удалённого тега §25.7).
func TestTagsSpreadLocal(t *testing.T) {
	c, f := newTestCycle("alpha", "beta")
	f.tags["v1"] = "T1"
	f.lsTags["alpha"] = map[string]gitapi.Hash{"v1": "T1"} // уже есть
	f.lsTags["beta"] = map[string]gitapi.Hash{}            // нет → восстановление

	c.syncTags(context.Background())

	if len(f.pushTags) != 1 || f.pushTags[0] != (pair{"beta", "v1"}) {
		t.Fatalf("pushTags = %v, ожидался v1→beta", f.pushTags)
	}
	if c.rep.Counts.TagsPushed != 1 {
		t.Fatalf("TagsPushed = %d", c.rep.Counts.TagsPushed)
	}
}

// TestTagsConflictOID — §13.4: другой OID у remote — конфликт ПАРЫ (remote,
// тег), остальные remote продолжают получать тег.
func TestTagsConflictOID(t *testing.T) {
	c, f := newTestCycle("alpha", "beta", "gamma")
	f.tags["v1"] = "T1"
	f.lsTags["alpha"] = map[string]gitapi.Hash{"v1": "T1"}   // совпадает
	f.lsTags["beta"] = map[string]gitapi.Hash{"v1": "OTHER"} // конфликт
	f.lsTags["gamma"] = map[string]gitapi.Hash{}             // нет → отправка

	c.syncTags(context.Background())

	if len(f.pushTags) != 1 || f.pushTags[0] != (pair{"gamma", "v1"}) {
		t.Fatalf("pushTags = %v, ожидалась только отправка в gamma", f.pushTags)
	}
	if len(c.rep.Issues) != 1 {
		t.Fatalf("issues = %v", c.rep.Issues)
	}
	iss := c.rep.Issues[0]
	if iss.Tag != "v1" || iss.Remote != "beta" || iss.Stage != stageTags {
		t.Fatalf("issue = %+v", iss)
	}
	if !strings.Contains(iss.Message, "OTHER") || !strings.Contains(iss.Message, "T1") {
		t.Fatalf("issue без OID: %s", iss.Message)
	}
	if c.rep.Counts.TagsPushed != 1 {
		t.Fatalf("TagsPushed = %d", c.rep.Counts.TagsPushed)
	}
}

// TestTagsFetchFromRemote — §13.2: тега нет локально, remote согласны по OID →
// FetchTag из первого по имени + PushTag в остальные, где тега нет.
func TestTagsFetchFromRemote(t *testing.T) {
	c, f := newTestCycle("alpha", "beta", "gamma")
	f.lsTags["alpha"] = map[string]gitapi.Hash{"v1": "T1"}
	f.lsTags["beta"] = map[string]gitapi.Hash{"v1": "T1"} // согласен
	f.lsTags["gamma"] = map[string]gitapi.Hash{}          // нет тега

	c.syncTags(context.Background())

	if len(f.fetchTags) != 1 || f.fetchTags[0] != (pair{"alpha", "v1"}) {
		t.Fatalf("fetchTags = %v, ожидался v1 из alpha (первый по имени)", f.fetchTags)
	}
	if len(f.pushTags) != 1 || f.pushTags[0] != (pair{"gamma", "v1"}) {
		t.Fatalf("pushTags = %v, ожидался v1→gamma", f.pushTags)
	}
	if f.tags["v1"] != "T1" {
		t.Fatalf("локальный тег не создан: %v", f.tags)
	}
}

// TestTagsRemoteDisagree — §13.4: remote дают разные OID — конфликт, тег
// НЕ создаётся локально, никто не перезаписывается.
func TestTagsRemoteDisagree(t *testing.T) {
	c, f := newTestCycle("alpha", "beta")
	f.lsTags["alpha"] = map[string]gitapi.Hash{"v1": "T1"}
	f.lsTags["beta"] = map[string]gitapi.Hash{"v1": "T2"}

	c.syncTags(context.Background())

	if len(f.fetchTags) != 0 || len(f.pushTags) != 0 {
		t.Fatalf("действий быть не должно: fetchTags=%v pushTags=%v", f.fetchTags, f.pushTags)
	}
	if _, ok := f.tags["v1"]; ok {
		t.Fatalf("тег не должен создаваться при конфликте OID")
	}
	if len(c.rep.Issues) != 1 || c.rep.Issues[0].Tag != "v1" {
		t.Fatalf("issues = %v", c.rep.Issues)
	}
	if !strings.Contains(c.rep.Issues[0].Message, "alpha, beta") {
		t.Fatalf("issue без списка участников: %s", c.rep.Issues[0].Message)
	}
}

// TestTagsPushError — §13.5: ошибка отправки тега — issue пары (remote, тег),
// остальные отправки сохраняются.
func TestTagsPushError(t *testing.T) {
	c, f := newTestCycle("alpha", "beta")
	f.tags["v1"] = "T1"
	f.lsTags["alpha"] = map[string]gitapi.Hash{}
	f.lsTags["beta"] = map[string]gitapi.Hash{}
	f.pushTagErr[pair{"alpha", "v1"}] = errPush

	c.syncTags(context.Background())

	if len(f.pushTags) != 1 || f.pushTags[0] != (pair{"beta", "v1"}) {
		t.Fatalf("pushTags = %v, ожидался v1→beta", f.pushTags)
	}
	if n := issueCount(c.rep, stageTags); n != 1 {
		t.Fatalf("tags-issues = %d", n)
	}
}

// TestTagsLsRemoteError — транспортная ошибка тегов: remote исключается из
// обработки тегов, остальные работают (§25.1).
func TestTagsLsRemoteError(t *testing.T) {
	c, f := newTestCycle("alpha", "beta")
	f.tags["v1"] = "T1"
	f.lsTagsErr["alpha"] = errFetch
	f.lsTags["beta"] = map[string]gitapi.Hash{}

	c.syncTags(context.Background())

	if hasRemote(f.pushTags, "alpha") {
		t.Fatalf("тег отправлен в remote с ошибкой LsRemoteTags")
	}
	if len(f.pushTags) != 1 || f.pushTags[0] != (pair{"beta", "v1"}) {
		t.Fatalf("pushTags = %v", f.pushTags)
	}
	if n := issueCount(c.rep, stageTags); n != 1 {
		t.Fatalf("tags-issues = %d", n)
	}
}

// TestTagsNeverDeleted — §13.6: теги никогда не удаляются (ни локально,
// ни в remote) — в транзакциях UpdateRefs нет delete по refs/tags.
func TestTagsNeverDeleted(t *testing.T) {
	c, f := newTestCycle("alpha", "beta")
	f.tags["v1"] = "T1"
	f.lsTags["alpha"] = map[string]gitapi.Hash{"v1": "T1"}
	f.lsTags["beta"] = map[string]gitapi.Hash{}
	// Локально есть тег v2, которого нет нигде — он не должен «пропасть».
	f.tags["v2"] = "T2"

	c.syncTags(context.Background())

	for _, tx := range f.refTxs {
		for _, u := range tx {
			if strings.HasPrefix(u.Ref, "refs/tags/") && u.Delete {
				t.Fatalf("удаление тега запрещено (§13.6): %v", u)
			}
		}
	}
	if f.tags["v2"] != "T2" {
		t.Fatalf("локальный тег v2 потерян")
	}
}

// TestTagsIdempotent — повторный цикл: все теги на месте с теми же OID —
// нулевые действия.
func TestTagsIdempotent(t *testing.T) {
	c, f := newTestCycle("alpha", "beta")
	f.tags["v1"] = "T1"
	f.lsTags["alpha"] = map[string]gitapi.Hash{"v1": "T1"}
	f.lsTags["beta"] = map[string]gitapi.Hash{"v1": "T1"}

	c.syncTags(context.Background())

	if len(f.pushTags) != 0 || len(f.fetchTags) != 0 {
		t.Fatalf("повторный цикл должен быть без действий: push=%v fetch=%v", f.pushTags, f.fetchTags)
	}
	if len(c.rep.Issues) != 0 {
		t.Fatalf("issues = %v", c.rep.Issues)
	}
}
