package syncengine

import (
	"context"
	"fmt"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
)

// syncTags — шаг 8 (§13, §25.7, ревью K3): синхронизация тегов.
// Только OK-remote (у failed-remote теги не запрашиваются и не отправляются).
//
//   - на каждый OK-remote ОДИН LsRemoteTags (сеть); карта tag→OID тега
//     (gitapi отбрасывает peeled-записи «^{}»);
//   - локальный тег → PushTag в remote, где его нет (это и распространение,
//     и восстановление удалённого тега, §25.7); другой OID → TAG_CONFLICT
//     для пары (remote, тег), остальные remote продолжают (§13.4, §25.1);
//   - тега нет локально → remote должны согласовать OID (иначе TAG_CONFLICT,
//     тег не создаётся); согласны → FetchTag из первого по имени, затем
//     PushTag в остальные remote, где тега нет;
//   - теги НИКОГДА не удаляются ни локально, ни в remote (§13.6);
//   - ошибки тегов НЕ влияют на baseline веток (§25.1, ревью B2).
func (c *cycle) syncTags(ctx context.Context) {
	localTags, err := c.repo.Tags(ctx)
	if err != nil {
		c.critical(stageTags, fmt.Errorf("чтение локальных тегов: %w", err))
		return
	}

	remoteTags := make(map[string]map[string]gitapi.Hash)
	tagsOK := make(map[string]bool)
	for _, r := range c.okRemotes() {
		if c.stop() {
			return
		}
		rt, err := c.repo.LsRemoteTags(ctx, r)
		if err != nil {
			// Транспортная ошибка — remote исключается из обработки тегов
			// (§25.1: область блокировки — весь remote на этом этапе).
			tagsOK[r] = false
			c.addIssue(Issue{
				Remote:  r,
				Stage:   stageTags,
				Message: "не удалось получить теги remote: " + err.Error(),
			})
			continue
		}
		remoteTags[r] = rt
		tagsOK[r] = true
	}

	names := make(map[string]bool, len(localTags))
	for t := range localTags {
		names[t] = true
	}
	for _, rt := range remoteTags {
		for t := range rt {
			names[t] = true
		}
	}

	for _, tag := range sortedNames(names) {
		if c.stop() {
			return
		}
		localOID, hasLocal := localTags[tag]
		if hasLocal {
			// §13.3: локальный тег — распространяем/восстанавливаем в отсутствующих.
			for _, r := range c.okRemotes() {
				if !tagsOK[r] || c.stop() {
					continue
				}
				switch roid, has := remoteTags[r][tag]; {
				case !has:
					if c.dryRunSkip(logAttrs(stageTags, r, "", tag), "git push %s refs/tags/%s", r, tag) {
						continue
					}
					if err := c.repo.PushTag(ctx, r, tag); err != nil {
						c.addIssue(Issue{
							Remote:  r,
							Tag:     tag,
							Stage:   stageTags,
							Message: "не удалось отправить тег: " + err.Error(),
						})
						continue
					}
					c.rep.Counts.TagsPushed++
					c.log.Info("тег отправлен в remote", logAttrs(stageTags, r, "", tag)...)
				case roid != localOID:
					// §13.4: одинаковое имя, разные объекты — конфликт пары
					// (remote, тег), перезапись запрещена, остальные идут дальше.
					c.conflictTags[tag] = true
					c.addIssue(Issue{
						Remote: r,
						Tag:    tag,
						Stage:  stageTags,
						Message: fmt.Sprintf("конфликт тега: в remote OID %s, локальный OID %s (§13.4), "+
							"перезапись запрещена, тег пропускается для этого remote", roid, localOID),
					})
				}
			}
			continue
		}

		// §13.2: тега нет локально — создаём из remote при согласии OID.
		holders := make([]string, 0, len(c.okRemotes()))
		var oid gitapi.Hash
		agree := true
		for _, r := range c.okRemotes() {
			if !tagsOK[r] {
				continue
			}
			roid, has := remoteTags[r][tag]
			if !has {
				continue
			}
			if oid == "" {
				oid = roid
			} else if roid != oid {
				agree = false
			}
			holders = append(holders, r)
		}
		if len(holders) == 0 {
			continue // источники тега недоступны — ждём следующего запуска
		}
		if !agree {
			c.conflictTags[tag] = true
			c.addIssue(Issue{
				Tag:   tag,
				Stage: stageTags,
				Message: fmt.Sprintf("конфликт тега: remote %s дают разные OID (§13.4), "+
					"тег не создаётся, требуется ручное разрешение", stringsJoin(holders)),
			})
			continue
		}

		src := holders[0] // первый по имени OK-remote с тегом
		if err := c.repo.FetchTag(ctx, src, tag); err != nil {
			c.addIssue(Issue{
				Remote:  src,
				Tag:     tag,
				Stage:   stageTags,
				Message: "не удалось получить тег из remote: " + err.Error(),
			})
			continue
		}
		c.log.Info("тег получен из remote", logAttrs(stageTags, src, "", tag)...)

		for _, r := range c.okRemotes() {
			if !tagsOK[r] || r == src || c.stop() {
				continue
			}
			if _, has := remoteTags[r][tag]; has {
				continue // тег уже есть
			}
			if c.dryRunSkip(logAttrs(stageTags, r, "", tag), "git push %s refs/tags/%s", r, tag) {
				continue
			}
			if err := c.repo.PushTag(ctx, r, tag); err != nil {
				c.addIssue(Issue{
					Remote:  r,
					Tag:     tag,
					Stage:   stageTags,
					Message: "не удалось отправить тег: " + err.Error(),
				})
				continue
			}
			c.rep.Counts.TagsPushed++
			c.log.Info("тег отправлен в remote", logAttrs(stageTags, r, "", tag)...)
		}
	}
}
