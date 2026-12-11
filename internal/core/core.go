// SPDX-License-Identifier: MIT
package core

import (
	"container/heap"
	"math"
	"math/bits"
	"sort"
)

type Event uint8

const (
	EvOther Event = iota
	EvCALL
	EvSCALL
	EvSDBL
	EvDBMSSQL
	EvEXCP
	EvQERR
	EvLEAKS
	EvTLOCK
	EvTTIMEOUT
	EvTDEADLOCK
	EvCONTEXT
)

func Classify(name string) Event {
	switch name {
	case "CALL":
		return EvCALL
	case "SCALL":
		return EvSCALL
	case "SDBL":
		return EvSDBL
	case "DBMSSQL":
		return EvDBMSSQL
	case "EXCP":
		return EvEXCP
	case "QERR":
		return EvQERR
	case "LEAKS":
		return EvLEAKS
	case "TLOCK", "TLOCKBL":
		return EvTLOCK
	case "TTIMEOUT":
		return EvTTIMEOUT
	case "TDEADLOCK":
		return EvTDEADLOCK
	case "CONTEXT":
		return EvCONTEXT
	}
	return EvOther
}

func (e Event) String() string {
	names := [...]string{"OTHER", "CALL", "SCALL", "SDBL", "DBMSSQL", "EXCP", "QERR", "LEAKS", "TLOCK", "TTIMEOUT", "TDEADLOCK", "CONTEXT"}
	if int(e) < len(names) {
		return names[e]
	}
	return "OTHER"
}

// Record — одна запись журнала. Строки пока храним как есть (интернирование в v0.2).
type Record struct {
	Ts      int64 // unix µs
	Dur     uint32
	Ev      Event
	Level   uint8
	Ctx     string
	Usr     string
	Thread  string
	Regions string
	Locks   string
	Descr   string
	Rows    string
	Sql     string
	File    string
	Line    int
}

type Counter struct{ N, Sum, Max uint64 }

func (c *Counter) Add(d uint32) {
	c.N++
	c.Sum += uint64(d)
	if uint64(d) > c.Max {
		c.Max = uint64(d)
	}
}

// --- гистограмма перцентилей: 64 подкорзины на октаву, ошибка <0.5% ---
const subBits = 6
const histN = ((34 - subBits + 1) << subBits) + (1 << subBits)

type Hist struct {
	B [histN]uint32
	N uint64
}

func bucket(v uint64) int {
	if v < 1<<subBits {
		return int(v)
	}
	e := bits.Len64(v) - 1
	sh := uint(e - subBits)
	return ((e - subBits + 1) << subBits) + int(v>>sh) - (1 << subBits)
}

func bucketLo(i int) uint64 {
	if i < 1<<subBits {
		return uint64(i)
	}
	sh := uint((i >> subBits) - 1)
	m := (i & ((1 << subBits) - 1)) + (1 << subBits)
	return uint64(m) << sh
}

func (h *Hist) Add(v uint32) { h.B[bucket(uint64(v))]++; h.N++ }

func (h *Hist) Quantile(p float64) uint64 {
	if h.N == 0 {
		return 0
	}
	target := uint64(math.Ceil(float64(h.N) * p))
	var acc uint64
	for i, c := range h.B {
		acc += uint64(c)
		if acc >= target {
			lo := bucketLo(i)
			if i < 1<<subBits {
				return lo
			}
			sh := uint((i >> subBits) - 1)
			return lo + (1<<sh)/2
		}
	}
	return 0
}

// --- Top-K: min-heap, шардирование даст точный глобальный топ ---
type TopItem struct {
	Dur uint32
	Rec Record
}

type topHeap []TopItem

func (h topHeap) Len() int           { return len(h) }
func (h topHeap) Less(i, j int) bool { return h[i].Dur < h[j].Dur }
func (h topHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *topHeap) Push(x any)        { *h = append(*h, x.(TopItem)) }
func (h *topHeap) Pop() any          { o := *h; n := len(o); x := o[n-1]; *h = o[:n-1]; return x }

type TopK struct {
	h topHeap
	k int
}

func NewTopK(k int) *TopK { return &TopK{k: k} }

func (t *TopK) Add(dur uint32, r Record) {
	if t.h.Len() < t.k {
		heap.Push(&t.h, TopItem{dur, r})
		return
	}
	if t.h.Len() > 0 && dur > t.h[0].Dur {
		heap.Pop(&t.h)
		heap.Push(&t.h, TopItem{dur, r})
	}
}

// Sorted возвращает топ по убыванию длительности.
// При равных Dur сортируем по (File, Line), чтобы порядок не зависел
// от внутреннего состояния heap и от числа воркеров (детерминизм).
func (t *TopK) Sorted() []TopItem {
	out := append([]TopItem(nil), t.h...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dur != out[j].Dur {
			return out[i].Dur > out[j].Dur
		}
		if out[i].Rec.File != out[j].Rec.File {
			return out[i].Rec.File < out[j].Rec.File
		}
		return out[i].Rec.Line < out[j].Rec.Line
	})
	return out
}
