package gitapi

import (
	"context"
	"fmt"
	"strings"
)

// refFieldFormat — формат for-each-ref с ТАБОМ как разделителем
// (устойчив к пробелам в именах refs; ведущий столбец — OID).
const refFieldFormat = "--format=%(objectname)%09%(refname)"

// UpdateRefs применяет пачку изменений refs атомарной транзакцией
// `git update-ref --stdin` (команды start / update|delete… / commit).
//
// КЛЮЧЕВОЙ ИНВАРИАНТ краш-безопасности (§25.6): при любом сбое внутри
// транзакции — в том числе при CAS-несовпадении Old — НИ одно обновление
// не применяется. Прерванный процесс не оставляет частично применённых refs;
// возможные lock-файлы вычищает Health.
//
// Пустой список — no-op (git не вызывается).
func (r *Repo) UpdateRefs(ctx context.Context, updates []RefUpdate) error {
	if len(updates) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString("start\n")
	for _, u := range updates {
		if !validRef(u.Ref) {
			return fmt.Errorf("gitbulk: некорректное имя ref %q", u.Ref)
		}
		if u.Old != "" && !isHash(string(u.Old)) {
			return fmt.Errorf("gitbulk: некорректный Old-хэш %q для %s", u.Old, u.Ref)
		}
		if u.Delete {
			if u.New != "" {
				return fmt.Errorf("gitbulk: Delete=true и New одновременно для %s", u.Ref)
			}
			// delete <ref> [<old>]: old задан → удалить только если ref == old (CAS).
			b.WriteString("delete " + u.Ref)
			if u.Old != "" {
				b.WriteString(" " + string(u.Old))
			}
			b.WriteString("\n")
			continue
		}
		if !isHash(string(u.New)) {
			return fmt.Errorf("gitbulk: некорректный New-хэш %q для %s", u.New, u.Ref)
		}
		b.WriteString("update " + u.Ref + " " + string(u.New))
		if u.Old != "" {
			b.WriteString(" " + string(u.Old))
		}
		b.WriteString("\n")
	}
	b.WriteString("commit\n")

	if _, err := r.gitStdin(ctx, b.String(), "update-ref", "--stdin"); err != nil {
		return fmt.Errorf("git update-ref --stdin (транзакция, %d обновлений): %w", len(updates), err)
	}
	return nil
}

// refsByPrefix возвращает map «ref без strip-префикса» → Hash для всех refs
// под prefix (через for-each-ref; пустой вывод = пустой map, не ошибка).
func (r *Repo) refsByPrefix(ctx context.Context, prefix, strip string) (map[string]Hash, error) {
	out, err := r.git(ctx, "for-each-ref", refFieldFormat, prefix)
	if err != nil {
		return nil, fmt.Errorf("git for-each-ref %s: %w", prefix, err)
	}
	m := make(map[string]Hash)
	for _, line := range strings.Split(out, "\n") {
		oid, ref, ok := splitRefLine(line)
		if !ok {
			continue
		}
		if strings.HasSuffix(ref, "^{}") {
			continue // peeled OID тега (появляется только с --peeled — защита)
		}
		name := strings.TrimPrefix(ref, strip)
		if name == "" || name == ref {
			continue // ref вне ожидаемого пространства — пропускаем
		}
		m[name] = Hash(oid)
	}
	return m, nil
}

// splitRefLine разбирает строку «<oid>\t<ref>» — общий формат вывода
// for-each-ref и ls-remote. Малформы пропускаются (ok=false).
func splitRefLine(line string) (oid, ref string, ok bool) {
	line = strings.TrimRight(line, "\r")
	if line == "" {
		return "", "", false
	}
	i := strings.IndexByte(line, '\t')
	if i <= 0 || i == len(line)-1 {
		return "", "", false
	}
	oid, ref = line[:i], line[i+1:]
	if !isHash(oid) || !validRef(ref) {
		return "", "", false
	}
	return oid, ref, true
}

// Heads возвращает локальные интегрированные ветки (§4.2):
// refs/heads/* → короткое имя ветки. Служебная цель HEAD живёт вне
// refs/heads (refs/gitbulk/service-head) и в результат не попадает.
func (r *Repo) Heads(ctx context.Context) (map[string]Hash, error) {
	return r.refsByPrefix(ctx, "refs/heads/", "refs/heads/")
}

// TrackingHeads возвращает текущее состояние веток remote (§4.1):
// refs/remotes/<remote>/heads/* → короткое имя ветки.
func (r *Repo) TrackingHeads(ctx context.Context, remote string) (map[string]Hash, error) {
	if err := r.checkRemoteName(remote); err != nil {
		return nil, err
	}
	return r.refsByPrefix(ctx, "refs/remotes/"+remote+"/heads/", "refs/remotes/"+remote+"/heads/")
}

// Baselines возвращает базовое состояние синхронизации remote (§4.3):
// refs/sync/baseline/<remote>/heads/* → короткое имя ветки.
// Baseline-refs никогда не удаляются fetch --prune (они вне refspec remote).
func (r *Repo) Baselines(ctx context.Context, remote string) (map[string]Hash, error) {
	if err := r.checkRemoteName(remote); err != nil {
		return nil, err
	}
	return r.refsByPrefix(ctx, "refs/sync/baseline/"+remote+"/heads/", "refs/sync/baseline/"+remote+"/heads/")
}

// Tags возвращает локальные теги (§4.4): refs/tags/* → имя тега.
// Hash — OID самого объекта тега (для annotated tag это объект тега, а НЕ
// коммит): for-each-ref %(objectname) не «пилит» тег. Сравнение по OID тега
// требуется §13.1.
func (r *Repo) Tags(ctx context.Context) (map[string]Hash, error) {
	return r.refsByPrefix(ctx, "refs/tags/", "refs/tags/")
}
