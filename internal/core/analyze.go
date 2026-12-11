// SPDX-License-Identifier: MIT
// Пакет core: разбор, агрегация и параллельный анализ технологического журнала 1С.
// v0.2.0: параллелизм по файлам + детерминированный вывод.
package core // <- ОБЯЗАТЕЛЬНО первая строка кода, выше только комментарии

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---------- Настройки ----------

type Options struct {
	CallSlowUs uint32 // порог «долгого» CALL, мкс
	DbSlowUs   uint32 // порог «долгого» запроса, мкс
	TopN       int    // размер топ-списков
	Workers    int    // число воркеров; 0 = runtime.NumCPU()
}

func DefaultOptions() Options {
	return Options{CallSlowUs: 5_000_000, DbSlowUs: 1_000_000, TopN: 20, Workers: 0}
}

// ---------- Накопители ----------

type UserStat struct{ Call, SumUs, Lock, Excp uint64 }

type Stats struct {
	Total        uint64
	ParseErrors  uint64
	Events       map[Event]*Counter
	Contexts     map[string]*Counter
	Users        map[string]*UserStat
	Regions      map[string]*Counter
	LockContexts map[string]*Counter
	Excp         map[string]*Counter
	Hours        [24]Counter
	CallHist     Hist
	TopCalls     *TopK
	TopDb        *TopK
	TopLocks     *TopK
	PeriodStart  int64
	PeriodEnd    int64

	// служебное состояние корреляции «поток -> контекст»; живёт внутри шарда
	lastCtx map[string]string
	pending map[string]uint64
	opt     Options
}

func newStats(o Options) *Stats {
	return &Stats{
		Events:       map[Event]*Counter{},
		Contexts:     map[string]*Counter{},
		Users:        map[string]*UserStat{},
		Regions:      map[string]*Counter{},
		LockContexts: map[string]*Counter{},
		Excp:         map[string]*Counter{},
		TopCalls:     NewTopK(o.TopN),
		TopDb:        NewTopK(o.TopN),
		TopLocks:     NewTopK(o.TopN),
		lastCtx:      map[string]string{},
		pending:      map[string]uint64{},
		opt:          o,
	}
}

func counter(m map[string]*Counter, k string) *Counter {
	c := m[k]
	if c == nil {
		c = &Counter{}
		m[k] = c
	}
	return c
}

// merge сливает один счётчик в другой (используется при слиянии шардов).
func (c *Counter) merge(o Counter) {
	c.N += o.N
	c.Sum += o.Sum
	if o.Max > c.Max {
		c.Max = o.Max
	}
}

// add учитывает одну запись в агрегатах шарда.
func (s *Stats) add(r Record) {
	s.Total++
	ec := s.Events[r.Ev]
	if ec == nil {
		ec = &Counter{}
		s.Events[r.Ev] = ec
	}
	ec.Add(r.Dur)

	if r.Ts > 0 {
		if s.PeriodStart == 0 || r.Ts < s.PeriodStart {
			s.PeriodStart = r.Ts
		}
		if r.Ts > s.PeriodEnd {
			s.PeriodEnd = r.Ts
		}
		s.Hours[time.UnixMicro(r.Ts).UTC().Hour()].Add(r.Dur)
	}

	// Корреляция «поток -> контекст»:
	// 1. CONTEXT запоминает контекст для потока.
	// 2. Если событие без Context — подтягиваем последний известный для потока.
	//    Это работает и для TLOCK: в реальных логах 1С CONTEXT часто предшествует блокировке.
	if r.Ev == EvCONTEXT && r.Thread != "" && r.Ctx != "" {
		s.lastCtx[r.Thread] = r.Ctx
		if p := s.pending[r.Thread]; p > 0 {
			counter(s.LockContexts, r.Ctx).N += p
			delete(s.pending, r.Thread)
		}
	}
	if r.Ctx == "" && r.Thread != "" {
		r.Ctx = s.lastCtx[r.Thread]
	}

	switch r.Ev {
	case EvCALL:
		s.CallHist.Add(r.Dur)
		if r.Ctx != "" {
			counter(s.Contexts, r.Ctx).Add(r.Dur)
		}
		if r.Usr != "" {
			u := s.user(r.Usr)
			u.Call++
			u.SumUs += uint64(r.Dur)
		}
		if r.Dur >= s.opt.CallSlowUs {
			s.TopCalls.Add(r.Dur, r)
		}
	case EvSDBL, EvDBMSSQL:
		if r.Dur >= s.opt.DbSlowUs {
			s.TopDb.Add(r.Dur, r)
		}
	case EvTLOCK, EvTTIMEOUT, EvTDEADLOCK:
		s.TopLocks.Add(r.Dur, r)
		for _, rg := range strings.Split(r.Regions, ",") {
			rg = strings.TrimSpace(rg)
			if rg != "" {
				counter(s.Regions, rg).Add(r.Dur)
			}
		}
		if r.Ctx != "" {
			counter(s.LockContexts, r.Ctx).N++
		} else if r.Thread != "" {
			s.pending[r.Thread]++
		}
		if r.Usr != "" {
			s.user(r.Usr).Lock++
		}
	case EvEXCP:
		key := r.Descr
		if key == "" {
			key = "(без текста)"
		}
		counter(s.Excp, key).N++
		if r.Usr != "" {
			s.user(r.Usr).Excp++
		}
	}
}

func (s *Stats) user(name string) *UserStat {
	u := s.Users[name]
	if u == nil {
		u = &UserStat{}
		s.Users[name] = u
	}
	return u
}

// ---------- Слияние шардов ----------

// Merge сливает шард воркера в общий результат. Корреляция уже разрешена
// внутри шарда, поэтому сливаются только выходные агрегаты.
func (dst *Stats) Merge(src *Stats) {
	dst.Total += src.Total
	dst.ParseErrors += src.ParseErrors
	for e, c := range src.Events {
		t := dst.Events[e]
		if t == nil {
			t = &Counter{}
			dst.Events[e] = t
		}
		t.merge(*c)
	}
	mergeCounters(dst.Contexts, src.Contexts)
	mergeCounters(dst.Regions, src.Regions)
	mergeCounters(dst.LockContexts, src.LockContexts)
	mergeCounters(dst.Excp, src.Excp)
	for k, u := range src.Users {
		t := dst.user(k)
		t.Call += u.Call
		t.SumUs += u.SumUs
		t.Lock += u.Lock
		t.Excp += u.Excp
	}
	for i := 0; i < 24; i++ {
		dst.Hours[i].merge(src.Hours[i])
	}
	for i := range dst.CallHist.B {
		dst.CallHist.B[i] += src.CallHist.B[i]
	}
	dst.CallHist.N += src.CallHist.N
	// Топ-листы: добавляем элементы шарда; heap сам оставит глобальный топ.
	for _, it := range src.TopCalls.Sorted() {
		dst.TopCalls.Add(it.Dur, it.Rec)
	}
	for _, it := range src.TopDb.Sorted() {
		dst.TopDb.Add(it.Dur, it.Rec)
	}
	for _, it := range src.TopLocks.Sorted() {
		dst.TopLocks.Add(it.Dur, it.Rec)
	}
	if src.PeriodStart > 0 && (dst.PeriodStart == 0 || src.PeriodStart < dst.PeriodStart) {
		dst.PeriodStart = src.PeriodStart
	}
	if src.PeriodEnd > dst.PeriodEnd {
		dst.PeriodEnd = src.PeriodEnd
	}
}

func mergeCounters(dst, src map[string]*Counter) {
	for k, c := range src {
		t := dst[k]
		if t == nil {
			t = &Counter{}
			dst[k] = t
		}
		t.merge(*c)
	}
}

// ---------- Результат и обход файлов ----------

type Result struct {
	Source string
	Files  []string
	Format string
	St     *Stats
}

func findLogs(path string) ([]string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []string{path}, nil
	}
	var out []string
	err = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // пропускаем недоступные подкаталоги
		}
		if !d.IsDir() && strings.EqualFold(filepath.Ext(p), ".log") {
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out) // детерминированный порядок файлов
	return out, err
}

var bom = []byte("\xef\xbb\xbf")

// readFileHead читает первые n байт файла (для определения формата без полного чтения).
func readFileHead(path string, n int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, n)
	m, _ := f.Read(buf) // частичное чтение в конце файла — нормально
	return buf[:m], nil
}

// processFile разбирает ОДИН файл в собственный Stats (шард воркера).
func processFile(ctx context.Context, f string, o Options) (*Stats, string, int64, error) {
	data, err := os.ReadFile(f)
	if err != nil {
		return nil, "", 0, err
	}
	data = bytes.TrimPrefix(data, bom)
	format := DetectFormat(data)
	csv := format == "csv"
	base := BaseFromName(filepath.Base(f))
	st := newStats(o)
	for _, rr := range SplitRecords(data) {
		// Проверяем отмену каждые 1000 записей
		if rr.Line%1000 == 0 && ctx.Err() != nil {
			return nil, "", 0, ctx.Err()
		}

		ts, dur, ev, lvl, desc, ok := ParseHead(rr.Head, base, csv)
		if !ok {
			st.ParseErrors++
			continue
		}
		full := desc
		if len(rr.Body) > 0 { // склеиваем многострочные продолжения (SQL, стек)
			full = append(append([]byte{}, desc...), ' ')
			full = append(full, rr.Body...)
		}
		r := Record{Ts: ts, Dur: dur, Ev: ev, Level: lvl, File: f, Line: rr.Line}
		ScanFields(full, func(k, v []byte) {
			val := string(v)
			switch string(k) {
			case "Context":
				r.Ctx = val
			case "Usr":
				r.Usr = val
			case "OSThread":
				r.Thread = val
			case "Regions":
				r.Regions = val
			case "Locks":
				r.Locks = val
			case "Descr", "Exception":
				if r.Descr == "" {
					r.Descr = val
				}
			case "Rows":
				r.Rows = val
			case "Sql":
				r.Sql = val
			}
		})
		st.add(r)
	}
	return st, format, int64(len(data)), nil
}

// ---------- Параллельный разбор ----------

// AnalyzeCtx — параллельный разбор по файлам с прогрессом и отменой.
// Шардим по ФАЙЛАМ (не по байтам внутри файла), чтобы состояние корреляции
// «поток -> контекст» не рвалось на границах диапазонов.
func AnalyzeCtx(ctx context.Context, path string, o Options, progress func(filesDone, filesTotal int)) (*Result, error) {
	files, err := findLogs(path)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, os.ErrNotExist
	}

	// ДЕТЕРМИНИЗМ: формат берём ОДИН РАЗ из первого файла в отсортированном
	// списке, а не из первого ЗАВЕРШИВШЕГОСЯ (иначе race и разный вывод).
	format := ""
	if head, err := readFileHead(files[0], 4096); err == nil {
		format = DetectFormat(bytes.TrimPrefix(head, bom))
	}

	workers := o.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	if workers > len(files) {
		workers = len(files) // больше воркеров, чем файлов, не нужно
	}

	type fileRes struct {
		st    *Stats
		bytes int64
	}
	jobs := make(chan string)
	resCh := make(chan fileRes)
	var wg sync.WaitGroup

	// воркеры: каждый тянет файлы из общего канала в свой Stats
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for f := range jobs {
				if ctx.Err() != nil {
					continue
				}
				st, _, n, err := processFile(ctx, f, o)
				if err != nil {
					continue
				}
				select {
				case resCh <- fileRes{st, n}:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	// раздатчик файлов
	go func() {
		defer close(jobs)
		for _, f := range files {
			select {
			case jobs <- f:
			case <-ctx.Done():
				return
			}
		}
	}()
	// закрываем канал результатов, когда все воркеры закончили
	go func() { wg.Wait(); close(resCh) }()

	// главный поток: сливает шарды по мере готовности
	merged := newStats(o)
	filesDone := 0
	for r := range resCh {
		merged.Merge(r.st)
		filesDone++
		if progress != nil {
			progress(filesDone, len(files))
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return &Result{Source: path, Files: files, Format: format, St: merged}, nil
}

// Analyze — последовательная обёртка (для тестов и совместимости).
func Analyze(path string, o Options) (*Result, error) {
	return AnalyzeCtx(context.Background(), path, o, nil)
}
