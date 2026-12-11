// SPDX-License-Identifier: MIT
package core

import (
	"math"
	"sort"
	"testing"
	"time"
)

func TestSplitRecordsMultiline(t *testing.T) {
	data := []byte("10:00.000001-100,CALL,1,Usr='a'\n10:00.000002-200,DBMSSQL,2,Sql='SELECT\n 1'\n10:00.000003-0,CONTEXT,1,Usr='b'\n")
	recs := SplitRecords(data)
	if len(recs) != 3 {
		t.Fatalf("want 3 records, got %d", len(recs))
	}
	if string(recs[1].Body) != "1'" {
		t.Fatalf("multiline body not joined: %q", recs[1].Body)
	}
}

func TestParseHeadCSV(t *testing.T) {
	base := BaseFromName("26121110.log")
	ts, dur, ev, lvl, desc, ok := ParseHead([]byte("10:00.000001-12345,CALL,1,Usr='a'"), base, true)
	if !ok || dur != 12345 || ev != EvCALL || lvl != 1 || string(desc) != "Usr='a'" || ts == 0 {
		t.Fatalf("csv head bad: %v %v %v %v %q %v", ts, dur, ev, lvl, desc, ok)
	}
}

func TestParseHeadPlain(t *testing.T) {
	ts, dur, ev, lvl, desc, ok := ParseHead([]byte("20261211 100000.000001 12345 CALL 1 Usr='a'"), time.Time{}, false)
	if !ok || dur != 12345 || ev != EvCALL || lvl != 1 || string(desc) != "Usr='a'" || ts == 0 {
		t.Fatalf("plain head bad: %v %v %v %v %q %v", ts, dur, ev, lvl, desc, ok)
	}
}

func TestScanFieldsQuotes(t *testing.T) {
	got := map[string]string{}
	ScanFields([]byte("Usr='Иванов',Context='a,b',Rows=5,Sql=\"x\"\"y\""), func(k, v []byte) { got[string(k)] = string(v) })
	if got["Usr"] != "Иванов" || got["Context"] != "a,b" || got["Rows"] != "5" || got["Sql"] != `x"y` {
		t.Fatalf("fields bad: %#v", got)
	}
}

func TestHistQuantile(t *testing.T) {
	var vals []uint32
	h := &Hist{}
	for i := 1; i <= 10000; i++ {
		v := uint32(i * 97 % 1000000)
		vals = append(vals, v)
		h.Add(v)
	}
	sort.Slice(vals, func(i, j int) bool { return vals[i] < vals[j] })
	for _, p := range []float64{0.5, 0.95, 0.99} {
		exact := vals[int(math.Ceil(float64(len(vals))*p))-1]
		ap := h.Quantile(p)
		if math.Abs(float64(ap)-float64(exact))/float64(exact+1) > 0.02 {
			t.Fatalf("p%v exact=%d hist=%d", p, exact, ap)
		}
	}
}

func TestTopK(t *testing.T) {
	tk := NewTopK(3)
	for _, d := range []uint32{5, 1, 9, 3, 7} {
		tk.Add(d, Record{Dur: d})
	}
	got := tk.Sorted()
	if len(got) != 3 || got[0].Dur != 9 || got[1].Dur != 7 || got[2].Dur != 5 {
		t.Fatalf("topk bad: %#v", got)
	}
}
