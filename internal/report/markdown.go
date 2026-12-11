// SPDX-License-Identifier: MIT
// Пакет report: генерация Markdown-отчёта по результатам анализа ТЖ.
// v0.3.0: добавлена секция «Находки» (рекомендации правил).
package report

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/asmadeusx/tech_journal_scan/internal/core"
)

// esc экранирует символы Markdown-таблиц.
func esc(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return s
}

// fmtMs форматирует микросекунды в миллисекунды с разделителями разрядов.
func fmtMs(us uint64) string {
	m := (us + 500) / 1000
	if m == 0 {
		return "0"
	}
	s := fmt.Sprintf("%d", m)
	var out []byte
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ' ')
		}
		out = append(out, byte(c))
	}
	return string(out)
}

// ts форматирует unix-микросекунды в строку времени.
func ts(us int64) string {
	if us == 0 {
		return ""
	}
	return time.UnixMicro(us).UTC().Format("02.01 15:04:05")
}

// Markdown собирает отчёт.
// r    — результат анализа,
// opt  — настройки порогов,
// recs — рекомендации правил (секция «Находки»).
func Markdown(r *core.Result, opt core.Options, recs []core.Recommendation) string {
	st := r.St
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f, a...) }

	w("# Агрегаты технологического журнала 1С\n\n")
	w("**Источник:** `%s`  \n", r.Source)
	w("**Файлов:** %d  \n", len(r.Files))
	w("**Записей:** %d  \n", st.Total)
	w("**Формат:** %s  \n", r.Format)
	if st.PeriodStart > 0 {
		w("**Период:** %s — %s  \n",
			time.UnixMicro(st.PeriodStart).UTC().Format("02.01.2006 15:04:05"),
			time.UnixMicro(st.PeriodEnd).UTC().Format("02.01.2006 15:04:05"))
	}
	w("**Пороги:** CALL > %s, DB > %s, топ-%d  \n",
		fmtMs(uint64(opt.CallSlowUs)), fmtMs(uint64(opt.DbSlowUs)), opt.TopN)
	w("**Ошибок разбора:** %d\n\n", st.ParseErrors)

	// --- События ---
	w("## События\n\n")
	w("| Событие | Записей | Сумма, мс | Максимум, мс |\n|---|---:|---:|---:|\n")
	evs := make([]core.Event, 0, len(st.Events))
	for e := range st.Events {
		evs = append(evs, e)
	}
	// детерминированная сортировка: по убыванию N, при равенстве — по имени
	sort.Slice(evs, func(i, j int) bool {
		ni, nj := st.Events[evs[i]].N, st.Events[evs[j]].N
		if ni != nj {
			return ni > nj
		}
		return evs[i].String() < evs[j].String()
	})
	for _, e := range evs {
		c := st.Events[e]
		w("| %s | %d | %s | %s |\n", e, c.N, fmtMs(c.Sum), fmtMs(c.Max))
	}
	w("\n")

	// --- CALL ---
	w("## CALL\n\n| Показатель | Значение |\n|---|---:|\n")
	call := st.Events[core.EvCALL]
	if call != nil && call.N > 0 {
		w("| Вызовов | %d |\n", call.N)
		w("| Сумма, мс | %s |\n", fmtMs(call.Sum))
		w("| Средняя, мс | %s |\n", fmtMs(call.Sum/call.N))
		w("| p50, мс | %s |\n", fmtMs(st.CallHist.Quantile(.5)))
		w("| p95, мс | %s |\n", fmtMs(st.CallHist.Quantile(.95)))
		w("| p99, мс | %s |\n", fmtMs(st.CallHist.Quantile(.99)))
		w("| Максимум, мс | %s |\n", fmtMs(call.Max))
	} else {
		w("| _Нет данных_ | |\n")
	}
	w("\n")

	// --- Топ-таблицы ---
	topTable := func(title string, items []core.TopItem) {
		w("## %s\n\n| Время | мс | Пользователь | Контекст | Файл:строка | Детали |\n|---|---:|---|---|---|---|\n", title)
		if len(items) == 0 {
			w("| _Нет записей выше порога_ | | | | | |\n")
		} else {
			for _, it := range items {
				// Формируем краткое описание для отчёта
				detail := ""
				if it.Rec.Sql != "" {
					// Берём первые 100 символов SQL
					sql := it.Rec.Sql
					if len(sql) > 100 {
						sql = sql[:100] + "..."
					}
					detail = sql
				} else if it.Rec.Descr != "" {
					detail = it.Rec.Descr
				}
				w("| %s | %s | %s | %s | `%s:%d` | %s |\n",
					ts(it.Rec.Ts), fmtMs(uint64(it.Dur)),
					esc(it.Rec.Usr), esc(it.Rec.Ctx),
					esc(it.Rec.File), it.Rec.Line, esc(detail))
			}
		}
		w("\n")
	}

	topTable("Топ долгих CALL", st.TopCalls.Sorted())
	topTable("Топ долгих запросов", st.TopDb.Sorted())
	topTable("Топ блокировок", st.TopLocks.Sorted())

	// --- Топ контекстов CALL ---
	w("## Топ контекстов CALL\n\n")
	w("| Контекст | Вызовов | Сумма, мс | Максимум, мс |\n|---|---:|---:|---:|\n")
	ctxs := sortedCounters(st.Contexts)
	if len(ctxs) == 0 {
		w("| _Нет данных_ | | | |\n")
	} else {
		for _, kv := range ctxs {
			w("| %s | %d | %s | %s |\n",
				esc(kv.k), kv.c.N, fmtMs(kv.c.Sum), fmtMs(kv.c.Max))
		}
	}
	w("\n")

	// --- Топ контекстов блокировок (v0.5.0) ---
	w("## Топ контекстов блокировок\n\n")
	w("| Контекст | Блокировок |\n|---|---:|\n")
	lockCtxs := sortedCounters(st.LockContexts)
	if len(lockCtxs) == 0 {
		w("| _Нет данных_ | |\n")
	} else {
		for _, kv := range lockCtxs {
			w("| %s | %d |\n", esc(kv.k), kv.c.N)
		}
	}
	w("\n")

	// --- Топ пользователей ---
	w("## Топ пользователей\n\n")
	w("| Пользователь | CALL | Сумма CALL, мс | Блокировок | Исключений |\n|---|---:|---:|---:|---:|\n")
	us := make([]string, 0, len(st.Users))
	for k := range st.Users {
		us = append(us, k)
	}
	sort.Slice(us, func(i, j int) bool { return st.Users[us[i]].SumUs > st.Users[us[j]].SumUs })
	if len(us) == 0 {
		w("| _Нет данных_ | | | | |\n")
	} else {
		for _, u := range us {
			s := st.Users[u]
			w("| %s | %d | %s | %d | %d |\n",
				esc(u), s.Call, fmtMs(s.SumUs), s.Lock, s.Excp)
		}
	}
	w("\n")

	// --- Исключения EXCP ---
	w("## Исключения EXCP\n\n| Текст | Количество |\n|---|---:|\n")
	excp := sortedCounters(st.Excp)
	if len(excp) == 0 {
		w("| _Нет данных_ | |\n")
	} else {
		for _, kv := range excp {
			w("| %s | %d |\n", esc(kv.k), kv.c.N)
		}
	}
	w("\n")

	// --- Нагрузка по часам ---
	w("## Нагрузка по часам (UTC)\n\n| Час | Записей |\n|---:|---:|\n")
	hours := false
	for h, c := range st.Hours {
		if c.N > 0 {
			w("| %02d | %d |\n", h, c.N)
			hours = true
		}
	}
	if !hours {
		w("| _Нет данных_ | |\n")
	}
	w("\n")

	// --- Находки (v0.3.0) ---
	w("## Находки\n\n")
	if len(recs) == 0 {
		w("_Рекомендаций нет._\n\n")
	} else {
		w("| Приоритет | Что делать | Почему | Как проверить | Источник |\n")
		w("|---|---|---|---|---|\n")
		for _, rec := range recs {
			w("| **%s** | %s | %s | %s | `%s` |\n",
				rec.Priority, esc(rec.What), esc(rec.Why), esc(rec.HowCheck), esc(rec.Source))
		}
		w("\n")
	}

	// --- Подпись ---
	w("---\n_Идея, правила и форматы: [ashishenkov/1c-techlog-analyzer](https://github.com/ashishenkov/1c-techlog-analyzer). Отчёт сформирован tjscan._\n")
	return b.String()
}

// ---------- Вспомогательные ----------

type kv struct {
	k string
	c *core.Counter
}

// sortedCounters: по убыванию суммы, при равенстве — по ключу (детерминизм).
func sortedCounters(m map[string]*core.Counter) []kv {
	out := make([]kv, 0, len(m))
	for k, c := range m {
		out = append(out, kv{k, c})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].c.Sum != out[j].c.Sum {
			return out[i].c.Sum > out[j].c.Sum
		}
		return out[i].k < out[j].k
	})
	return out
}
