// SPDX-License-Identifier: MIT
package core

import (
	"bytes"
	"strconv"
	"strings"
	"time"
)

type RawRecord struct {
	Head, Body []byte
	Line       int
}

func isDigits(b []byte) bool {
	for _, c := range b {
		if c < '0' || c > '9' {
			return false
		}
	}
	return len(b) > 0
}

func isStart(line []byte) bool {
	if len(line) >= 13 && line[2] == ':' && line[5] == '.' {
		return true // CSV: mm:ss.frac-...
	}
	if len(line) >= 9 && isDigits(line[:8]) && line[8] == ' ' {
		return true // plain: YYYYMMDD ...
	}
	return false
}

// SplitRecords режет байты файла на записи, склеивая многострочные продолжения.
func SplitRecords(data []byte) []RawRecord {
	var out []RawRecord
	var head, body []byte
	startLine, lineNo := 0, 0
	flush := func() {
		if head != nil {
			out = append(out, RawRecord{Head: head, Body: body, Line: startLine})
		}
		head, body = nil, nil
	}
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		var line []byte
		if i < 0 {
			line, data = data, nil
		} else {
			line, data = data[:i], data[i+1:]
		}
		lineNo++
		line = bytes.TrimRight(line, "\r")
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if isStart(line) {
			flush()
			head, startLine = line, lineNo
		} else if head != nil {
			t := bytes.TrimSpace(line)
			if len(body) > 0 {
				body = append(body, ' ')
			}
			body = append(body, t...)
		}
	}
	flush()
	return out
}

func DetectFormat(data []byte) string {
	for _, ln := range bytes.Split(data, []byte("\n")) {
		ln = bytes.TrimSpace(ln)
		if len(ln) == 0 {
			continue
		}
		if len(ln) >= 13 && ln[2] == ':' && ln[5] == '.' {
			return "csv"
		}
		return "plain"
	}
	return "plain"
}

// BaseFromName: для CSV дата/час берутся из имени файла YYMMDDHH.log.
func BaseFromName(name string) time.Time {
	base := strings.TrimSuffix(name, ".log")
	if len(base) == 8 && isDigits([]byte(base)) {
		y, _ := strconv.Atoi(base[0:2])
		mo, _ := strconv.Atoi(base[2:4])
		d, _ := strconv.Atoi(base[4:6])
		h, _ := strconv.Atoi(base[6:8])
		return time.Date(2000+y, time.Month(mo), d, h, 0, 0, 0, time.UTC)
	}
	return time.Time{}
}

func pad6(s string) string {
	if len(s) >= 6 {
		return s[:6]
	}
	return s + strings.Repeat("0", 6-len(s))
}

func parseClock(tok []byte, base time.Time) (int64, bool) {
	if base.IsZero() {
		return 0, false
	}
	colon := bytes.IndexByte(tok, ':')
	dot := bytes.IndexByte(tok, '.')
	if colon < 0 || dot < 0 || dot < colon {
		return 0, false
	}
	mm, e1 := strconv.Atoi(string(tok[:colon]))
	ss, e2 := strconv.Atoi(string(tok[colon+1 : dot]))
	us, e3 := strconv.Atoi(pad6(string(tok[dot+1:])))
	if e1 != nil || e2 != nil || e3 != nil {
		return 0, false
	}
	t := base.Add(time.Duration(mm)*time.Minute + time.Duration(ss)*time.Second + time.Duration(us)*time.Microsecond)
	return t.UnixMicro(), true
}

func parsePlainTS(date, tok []byte) (int64, bool) {
	if len(date) != 8 || !isDigits(date) {
		return 0, false
	}
	y, _ := strconv.Atoi(string(date[0:4]))
	mo, _ := strconv.Atoi(string(date[4:6]))
	d, _ := strconv.Atoi(string(date[6:8]))
	s := strings.ReplaceAll(string(tok), ":", "")
	hms, frac := s, ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		hms, frac = s[:i], s[i+1:]
	}
	if len(hms) != 6 || !isDigits([]byte(hms)) {
		return 0, false
	}
	hh, _ := strconv.Atoi(hms[0:2])
	mi, _ := strconv.Atoi(hms[2:4])
	ss, _ := strconv.Atoi(hms[4:6])
	us, _ := strconv.Atoi(pad6(frac))
	return time.Date(y, time.Month(mo), d, hh, mi, ss, us*1000, time.UTC).UnixMicro(), true
}

// ParseHead разбирает первую строку записи. Возвращает поля и тело описания.
func ParseHead(head []byte, base time.Time, csv bool) (ts int64, dur uint32, ev Event, level uint8, desc []byte, ok bool) {
	if csv {
		c1 := bytes.IndexByte(head, ',')
		if c1 < 0 {
			return
		}
		prefix := head[:c1]
		dash := bytes.LastIndexByte(prefix, '-')
		if dash < 0 {
			return
		}
		d, e := strconv.ParseUint(string(prefix[dash+1:]), 10, 32)
		if e != nil {
			return
		}
		dur = uint32(d)
		ts, ok = parseClock(prefix[:dash], base)
		if !ok {
			return
		}
		rest := head[c1+1:]
		c2 := bytes.IndexByte(rest, ',')
		if c2 < 0 {
			return
		}
		ev = Classify(string(rest[:c2]))
		rest = rest[c2+1:]
		var lvl []byte
		if c3 := bytes.IndexByte(rest, ','); c3 < 0 {
			lvl, desc = rest, nil
		} else {
			lvl, desc = rest[:c3], rest[c3+1:]
		}
		l, e := strconv.Atoi(string(bytes.TrimSpace(lvl)))
		if e != nil {
			ok = false
			return
		}
		level = uint8(l)
		return
	}
	// plain: YYYYMMDD time [dur] EVENT level desc
	pos := 0
	readTok := func() []byte {
		for pos < len(head) && head[pos] == ' ' {
			pos++
		}
		st := pos
		for pos < len(head) && head[pos] != ' ' {
			pos++
		}
		return head[st:pos]
	}
	date := readTok()
	tok := readTok()
	ts, ok = parsePlainTS(date, tok)
	if !ok {
		return
	}
	t := readTok()
	var evTok []byte
	if isDigits(t) {
		d, e := strconv.ParseUint(string(t), 10, 32)
		if e != nil {
			ok = false
			return
		}
		dur = uint32(d)
		evTok = readTok()
	} else {
		evTok = t
	}
	ev = Classify(string(evTok))
	l, e := strconv.Atoi(string(readTok()))
	if e != nil {
		ok = false
		return
	}
	level = uint8(l)
	desc = bytes.TrimLeft(head[pos:], " ")
	return
}

// ScanFields — один проход по описанию; поддерживает ' и " кавычки.
func ScanFields(desc []byte, fn func(key, val []byte)) {
	i := 0
	for i < len(desc) {
		eq := bytes.IndexByte(desc[i:], '=')
		if eq < 0 {
			return
		}
		key := bytes.TrimSpace(desc[i : i+eq])
		j := i + eq + 1
		var val []byte
		if j < len(desc) && (desc[j] == '\'' || desc[j] == '"') {
			q := desc[j]
			j++
			var b []byte
			for j < len(desc) {
				if desc[j] == q {
					if j+1 < len(desc) && desc[j+1] == q {
						b = append(b, q)
						j += 2
						continue
					}
					break
				}
				b = append(b, desc[j])
				j++
			}
			val = b
			i = j + 1
			for i < len(desc) && desc[i] != ',' {
				i++
			}
			i++
		} else {
			k := bytes.IndexByte(desc[j:], ',')
			if k < 0 {
				val, i = desc[j:], len(desc)
			} else {
				val, i = desc[j:j+k], j+k+1
			}
		}
		fn(key, val)
	}
}
