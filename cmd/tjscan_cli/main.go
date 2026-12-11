// SPDX-License-Identifier: MIT
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/asmadeusx/tech_journal_scan/internal/core"
	"github.com/asmadeusx/tech_journal_scan/internal/report"
)

var version = "dev"

func main() {
	out := flag.String("out", "tjscan-out", "каталог результата")
	callMs := flag.Int("call-slow-ms", 5000, "порог долгого CALL, мс")
	dbMs := flag.Int("db-slow-ms", 1000, "порог долгого запроса, мс")
	topN := flag.Int("topn", 20, "размер топ-списков")
	workers := flag.Int("workers", 0, "число воркеров (0 = все ядра)")
	verbose := flag.Bool("v", false, "прогресс по файлам")
	gen := flag.Int("gen", 0, "сгенерировать N синтетических записей в <path> и выйти (для тестов)")
	flag.Parse()
	if flag.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "usage: tjscan_cli [flags] <path-to-log-or-dir>")
		os.Exit(2)
	}
	// Режим генератора: создаём большой корпус логов для проверки GUI/бенчей.
	if *gen > 0 {
		cfg := core.DefaultGeneratorConfig()
		cfg.Dir = flag.Arg(0)
		cfg.Records = *gen
		cfg.Files = 8
		if err := core.Generate(cfg); err != nil {
			fmt.Fprintln(os.Stderr, "gen error:", err)
			os.Exit(1)
		}
		fmt.Printf("сгенерировано %d записей (8 файлов) в %s\n", *gen, cfg.Dir)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	opt := core.Options{CallSlowUs: uint32(*callMs) * 1000, DbSlowUs: uint32(*dbMs) * 1000, TopN: *topN, Workers: *workers}
	var prog func(int, int)
	if *verbose {
		prog = func(d, t int) { fmt.Fprintf(os.Stderr, "\rфайлов: %d/%d", d, t) }
	}
	res, err := core.AnalyzeCtx(ctx, flag.Arg(0), opt, prog)
	if *verbose {
		fmt.Fprintln(os.Stderr)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	// v0.3.0: применяем 13 правил к результату анализа
	rules := core.DefaultRules()
	recs := rules.Apply(res)

	// отчёт теперь принимает третий аргумент — рекомендации
	md := report.Markdown(res, opt, recs)
	if err := os.WriteFile(filepath.Join(*out, "summary.md"), []byte(md), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	st := res.St
	fmt.Printf("tjscan %s\nзаписей: %d, файлов: %d, формат: %s, ошибок разбора: %d\n", version, st.Total, len(res.Files), res.Format, st.ParseErrors)
	if c := st.Events[core.EvCALL]; c != nil {
		fmt.Printf("CALL: %d, p95 %s, max %s\n", c.N, fmtMs(st.CallHist.Quantile(.95)), fmtMs(c.Max))
	}
	fmt.Printf("отчёт: %s\n", filepath.Join(*out, "summary.md"))
}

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
