// SPDX-License-Identifier: MIT
package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGenerator(t *testing.T) {
	dir := t.TempDir()
	cfg := DefaultGeneratorConfig()
	cfg.Dir = dir
	cfg.Records = 1000
	cfg.Files = 2
	if err := Generate(cfg); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.log"))
	if len(files) != 2 {
		t.Fatalf("want 2 files, got %d", len(files))
	}
}

func BenchmarkAnalyze(b *testing.B) {
	dir := b.TempDir()
	cfg := DefaultGeneratorConfig()
	cfg.Dir = dir
	cfg.Records = 50_000
	cfg.Files = 4
	if err := Generate(cfg); err != nil {
		b.Fatal(err)
	}

	opt := DefaultOptions()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := Analyze(dir, opt)
		if err != nil {
			b.Fatal(err)
		}
		if res.St.Total == 0 {
			b.Fatal("no records parsed")
		}
	}
	b.ReportMetric(float64(50_000)/b.Elapsed().Seconds(), "rec/s")
}

func BenchmarkAnalyzeParallel(b *testing.B) {
	dir := b.TempDir()
	cfg := DefaultGeneratorConfig()
	cfg.Dir = dir
	cfg.Records = 50_000
	cfg.Files = 4
	if err := Generate(cfg); err != nil {
		b.Fatal(err)
	}

	opt := DefaultOptions()
	opt.Workers = 4 // явно 4 воркера
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := Analyze(dir, opt)
		if err != nil {
			b.Fatal(err)
		}
		if res.St.Total == 0 {
			b.Fatal("no records parsed")
		}
	}
	b.ReportMetric(float64(50_000)/b.Elapsed().Seconds(), "rec/s")
}

func BenchmarkParseHeadCSV(b *testing.B) {
	line := []byte("10:00.000001-1234567,DBMSSQL,2,Usr='Иванов',Sql='SELECT *',Rows=100,Context='Модуль'")
	base := BaseFromName("26121110.log")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ts, dur, ev, lvl, desc, ok := ParseHead(line, base, true)
		if !ok {
			b.Fatal("parse failed")
		}
		_ = ts
		_ = dur
		_ = ev
		_ = lvl
		_ = desc
	}
	b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "heads/s")
}

func BenchmarkScanFields(b *testing.B) {
	desc := []byte("Usr='Иванов',Context='ОбщийМодуль.Проведение(456)',Sql='SELECT *',Rows=100,OSThread=2001")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var usr, ctx, sql, rows, thread string
		ScanFields(desc, func(k, v []byte) {
			switch string(k) {
			case "Usr":
				usr = string(v)
			case "Context":
				ctx = string(v)
			case "Sql":
				sql = string(v)
			case "Rows":
				rows = string(v)
			case "OSThread":
				thread = string(v)
			}
		})
		_ = usr
		_ = ctx
		_ = sql
		_ = rows
		_ = thread
	}
	b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "fields/s")
}

func BenchmarkLargeAnalyze(b *testing.B) {
	dir := b.TempDir()
	cfg := DefaultGeneratorConfig()
	cfg.Dir = dir
	cfg.Records = 500_000 // большой корпус
	cfg.Files = 8
	if err := Generate(cfg); err != nil {
		b.Fatal(err)
	}

	opt := DefaultOptions()
	opt.Workers = 0 // все ядра
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := Analyze(dir, opt)
		if err != nil {
			b.Fatal(err)
		}
		if res.St.Total == 0 {
			b.Fatal("no records parsed")
		}
	}
	b.ReportMetric(float64(500_000)/b.Elapsed().Seconds(), "rec/s")
}

func BenchmarkFileSizes(b *testing.B) {
	dir := b.TempDir()
	cfg := DefaultGeneratorConfig()
	cfg.Dir = dir
	cfg.Records = 100_000
	cfg.Files = 4
	if err := Generate(cfg); err != nil {
		b.Fatal(err)
	}
	var totalSize int64
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if !info.IsDir() {
			totalSize += info.Size()
		}
		return nil
	})
	b.ReportMetric(float64(totalSize)/1e6, "MB")
}
