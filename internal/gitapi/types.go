// Package gitapi — тонкая обёртка над git CLI (plumbing) для движка
// синхронизации gitbulk.
//
// Все операции выполняются вызовом утилиты git из PATH; отдельные
// Git-библиотеки не используются (§25.8). Авторизация — штатные механизмы
// git (ssh-agent / credential helpers пользователя), пакет ничего своего
// не добавляет.
//
// На каждую цель конфигурации — свой постоянный локальный BARE-репозиторий
// (интеграционный); состояние удалённых репозиториев хранится в
// refs/remotes/<r>/heads/*, базовое состояние синхронизации — в
// refs/sync/baseline/<r>/heads/* (§4).
package gitapi

import "strings"

// Hash — hex SHA объекта git (SHA-1 — 40 символов, SHA-256 — 64).
type Hash string

// RefUpdate — одно изменение ref в атомарной транзакции UpdateRefs.
type RefUpdate struct {
	Ref    string
	New    Hash
	Old    Hash // непустая → CAS-проверка старого значения
	Delete bool
}

// MergeResult — результат MergeTree.
type MergeResult struct {
	Tree         Hash   // OID результирующего дерева (осмыслен только при Clean)
	Clean        bool   // false — merge-конфликт (§9.3)
	ConflictInfo string // диагностика конфликтов из вывода merge-tree
}

// isHash проверяет hex SHA (40 символов SHA-1 или 64 — SHA-256).
func isHash(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// validRef — защитная проверка полного имени ref (refs/heads/…, refs/tags/…).
// Отсекает значения, которые git мог бы принять за опции или сломать транзакцию:
// проверяется каждый компонент пути.
func validRef(ref string) bool {
	if !strings.HasPrefix(ref, "refs/") || len(ref) <= len("refs/") {
		return false
	}
	return validRefPath(ref[len("refs/"):])
}

// validBranchName — короткое имя ветки (может содержать «/»: feature/x).
func validBranchName(name string) bool { return validRefPath(name) }

// validTagName — короткое имя тега (без «refs/tags/», «/» допустим).
func validTagName(name string) bool { return validRefPath(name) }

// validRefPath проверяет путь из компонентов ref (достаточный поднабор правил
// git-check-ref-format): пустые компоненты, «..», «@{», управляющие символы,
// компоненты, начинающиеся с «.»/«-» или заканчивающиеся на «.»/«.lock».
func validRefPath(p string) bool {
	for _, part := range strings.Split(p, "/") {
		if part == "" ||
			strings.HasPrefix(part, ".") || strings.HasPrefix(part, "-") ||
			strings.HasSuffix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
		if strings.ContainsAny(part, " \t\n\r\x00~^:?*[\\") ||
			strings.Contains(part, "..") || strings.Contains(part, "@{") {
			return false
		}
	}
	return true
}
