// SPDX-License-Identifier: MIT
// Package core: правила рекомендаций для анализа технологического журнала 1С.
// 13 правил заимствованы из оригинала ashishenkov/1c-techlog-analyzer.
package core

import "fmt"

// Recommendation — одна рекомендация по результатам анализа.
type Recommendation struct {
	Priority string // "Критично", "Важно", "Инфо"
	What     string // что делать
	Why      string // почему (цифра из журнала)
	HowCheck string // как проверить
	Source   string // источник (конкретная цифра)
}

// Rules — пороги для правил рекомендаций.
type Rules struct {
	CallSlowMs     int     // порог «долгого» CALL, мс (5000)
	DbSlowMs       int     // порог «долгого» запроса, мс (1000)
	DbPerCall      float64 // порог запросов на один CALL (10.0)
	TLockCountWarn int     // порог частоты TLOCK (1000)
}

// DefaultRules возвращает пороги по умолчанию (как в оригинале).
func DefaultRules() Rules {
	return Rules{
		CallSlowMs:     5000,
		DbSlowMs:       1000,
		DbPerCall:      10.0,
		TLockCountWarn: 1000,
	}
}

// Apply применяет 13 правил к результату анализа и возвращает список рекомендаций.
func (r Rules) Apply(res *Result) []Recommendation {
	st := res.St
	var recs []Recommendation

	add := func(priority, what, why, howCheck, source string) {
		recs = append(recs, Recommendation{priority, what, why, howCheck, source})
	}

	// Вспомогательные функции
	getEventCount := func(ev Event) uint64 {
		if c := st.Events[ev]; c != nil {
			return c.N
		}
		return 0
	}
	getEventMaxMs := func(ev Event) uint64 {
		if c := st.Events[ev]; c != nil {
			return (c.Max + 500) / 1000
		}
		return 0
	}

	callCount := getEventCount(EvCALL)
	dbCount := getEventCount(EvDBMSSQL)
	sdblCount := getEventCount(EvSDBL)
	tlockCount := getEventCount(EvTLOCK)
	ttimeoutCount := getEventCount(EvTTIMEOUT)
	tdeadlockCount := getEventCount(EvTDEADLOCK)
	excpCount := getEventCount(EvEXCP)
	qerrCount := getEventCount(EvQERR)
	leaksCount := getEventCount(EvLEAKS)

	maxCallMs := getEventMaxMs(EvCALL)
	maxDbMs := getEventMaxMs(EvDBMSSQL)
	maxSdblMs := getEventMaxMs(EvSDBL)
	maxLockMs := getEventMaxMs(EvTLOCK)

	// --- Критично --------------------------------------------------------

	if tdeadlockCount > 0 {
		add("Критично",
			"Разобрать участников взаимоблокировок, упорядочить захват ресурсов, сократить транзакции",
			fmt.Sprintf("TDEADLOCK %d раз", tdeadlockCount),
			"Повторный ТЖ за тот же период; TDEADLOCK; цель 0",
			fmt.Sprintf("TDEADLOCK=%d > 0", tdeadlockCount))
	}

	if ttimeoutCount > 0 {
		add("Критично",
			"Найти держателя блокировки (топ TLOCK), сократить транзакцию, проверить последовательность записи",
			fmt.Sprintf("TTIMEOUT %d раз, максимальное ожидание %d мс", ttimeoutCount, maxLockMs),
			"Повторный ТЖ; TTIMEOUT; цель 0",
			fmt.Sprintf("TTIMEOUT=%d > 0; макс. ожидание %d мс", ttimeoutCount, maxLockMs))
	}

	if leaksCount > 0 {
		add("Критично",
			"Найти контексты накопления объектов, устранить накопление коллекций/структур в памяти",
			fmt.Sprintf("LEAKS %d", leaksCount),
			"Мониторинг памяти rphost за период и повторный ТЖ; LEAKS; цель 0",
			fmt.Sprintf("LEAKS=%d > 0", leaksCount))
	}

	// --- Важно -----------------------------------------------------------

	if tlockCount > uint64(r.TLockCountWarn) {
		// Найти регион-лидер (если есть)
		leaderRegion := "нет данных"
		if len(st.Regions) > 0 {
			for rg := range st.Regions {
				leaderRegion = rg
				break
			}
		}
		add("Важно",
			fmt.Sprintf("Проверить конкуренцию за регион-лидер «%s», сократить транзакции", leaderRegion),
			fmt.Sprintf("TLOCK %d за период", tlockCount),
			"Повторный ТЖ; TLOCK; цель — снижение не менее чем на 50 %",
			fmt.Sprintf("TLOCK=%d > %d", tlockCount, r.TLockCountWarn))
	}

	if excpCount > 0 {
		topDescr := "текст не определён"
		if len(st.Excp) > 0 {
			for descr := range st.Excp {
				topDescr = descr
				break
			}
		}
		add("Важно",
			fmt.Sprintf("Исправить источник топ-группы исключений «%s», не подавлять исключение", topDescr),
			fmt.Sprintf("EXCP %d, уникальных групп %d", excpCount, len(st.Excp)),
			"Повторный ТЖ; EXCP для данной группы; цель 0",
			fmt.Sprintf("EXCP=%d > 0", excpCount))
	}

	if qerrCount > 0 {
		add("Важно",
			"Проверить текст запроса из QERR в консоли запросов",
			fmt.Sprintf("QERR %d", qerrCount),
			"Консоль запросов в песочнице; воспроизвести запрос; цель — запрос выполняется без ошибки",
			fmt.Sprintf("QERR=%d > 0", qerrCount))
	}

	if callCount > 0 && maxCallMs >= uint64(r.CallSlowMs) {
		p95 := (st.CallHist.Quantile(0.95) + 500) / 1000
		add("Важно",
			"Разобрать вложенные DBMSSQL/SDBL топ-CALL, вынести запросы из циклов",
			fmt.Sprintf("Максимум CALL %d мс при пороге %d мс, p95 %d мс", maxCallMs, r.CallSlowMs, p95),
			fmt.Sprintf("Повторный ТЖ с теми же порогами; p95 CALL; цель p95 < %d мс", r.CallSlowMs),
			fmt.Sprintf("CALL максимум %d >= %d мс", maxCallMs, r.CallSlowMs))
	}

	maxDb := maxDbMs
	if maxSdblMs > maxDb {
		maxDb = maxSdblMs
	}
	if (dbCount+sdblCount) > 0 && maxDb >= uint64(r.DbSlowMs) {
		add("Важно",
			"Проверить текст/план самого долгого запроса, добавить индекс или переписать запрос",
			fmt.Sprintf("Максимум запроса %d мс при пороге %d мс", maxDb, r.DbSlowMs),
			fmt.Sprintf("Повторный ТЖ или разбор в СУБД; максимум DBMSSQL; цель < %d мс", r.DbSlowMs),
			fmt.Sprintf("Запросы максимум %d >= %d мс", maxDb, r.DbSlowMs))
	}

	if callCount > 0 && dbCount > 0 {
		ratio := float64(dbCount) / float64(callCount)
		if ratio > r.DbPerCall {
			add("Важно",
				"Получать данные одним запросом с соединением или временной таблицей вместо запросов в цикле",
				fmt.Sprintf("DBMSSQL %d на %d CALL = %.2f на вызов", dbCount, callCount, ratio),
				fmt.Sprintf("Повторный ТЖ; отношение DBMSSQL/CALL; цель <= %.2f", r.DbPerCall),
				fmt.Sprintf("DBMSSQL/CALL=%.2f > %.2f", ratio, r.DbPerCall))
		}
	}

	// --- Инфо -------------------------------------------------------------

	if callCount == 0 {
		add("Инфо",
			"Включить CALL в logcfg.xml и повторить сбор журнала",
			"Событий CALL нет — анализ длительности серверных вызовов невозможен",
			"Повторный сбор с включённым CALL; число CALL; цель > 0",
			"CALL=0")
	}

	if dbCount == 0 && sdblCount == 0 {
		add("Инфо",
			"Включить DBMSSQL и SDBL в logcfg.xml и повторить сбор журнала",
			"Запросы не журнализуются — анализ запросов невозможен",
			"Повторный сбор; число DBMSSQL; цель > 0",
			"DBMSSQL=0 и SDBL=0")
	}

	if st.ParseErrors > 0 {
		add("Инфо",
			"Проверить кодировку и версию формата журнала",
			fmt.Sprintf("Ошибок разбора времени: %d", st.ParseErrors),
			"Повторный разбор с другой кодировкой; parse_errors; цель 0",
			fmt.Sprintf("parse_errors=%d > 0", st.ParseErrors))
	}

	return recs
}
