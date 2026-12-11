// SPDX-License-Identifier: MIT
package core

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Options struct {
	CallSlowUs uint32
	DbSlowUs   uint32
	TopN       int
}

func DefaultOptions() Options {
	return Options{CallSlowUs: 5_000_000, DbSlowUs: 1_000_000, TopN: 20}
}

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

	// поток → контекст (как в оригинале)
	if r.Ev == EvCONTEXT && r.Thread != "" && r.Ctx != "" {
		s.lastCtx[r.Thread] = r.Ctx
		if p := s.pending[r.Thread]; p > 0 {
			counter(s.LockContexts, r.Ctx).N += p
			delete(s.pending, r.Thread)
		}
	}
	if r.Ev != EvTLOCK && r.Ev != EvTTIMEOUT && r.Ev != EvTDEADLOCK && r.Ctx == "" && r.Thread != "" {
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
			return nil
		}
		if !d.IsDir() && strings.EqualFold(filepath.Ext(p), ".log") {
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

func Analyze(path string, o Options) (*Result, error) {
	files, err := findLogs(path)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, os.ErrNotExist
	}
	st := newStats(o)
	format := ""
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
		csv := DetectFormat(data) == "csv"
		if format == "" {
			format = DetectFormat(data)
		}
		base := BaseFromName(filepath.Base(f))
		for _, rr := range SplitRecords(data) {
			ts, dur, ev, lvl, desc, ok := ParseHead(rr.Head, base, csv)
			if !ok {
				st.ParseErrors++
				continue
			}
			full := desc
			if len(rr.Body) > 0 {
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
	}
	return &Result{Source: path, Files: files, Format: format, St: st}, nil
}
