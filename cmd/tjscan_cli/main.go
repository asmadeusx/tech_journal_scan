// SPDX-License-Identifier: MIT
package main

import (
	"flag"
	"fmt"
	"os"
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
	flag.Parse()
	if flag.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "usage: tjscan_cli [flags] <path-to-log-or-dir>")
		os.Exit(2)
	}
	opt := core.Options{CallSlowUs: uint32(*callMs) * 1000, DbSlowUs: uint32(*dbMs) * 1000, TopN: *topN}
	res, err := core.Analyze(flag.Arg(0), opt)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	md := report.Markdown(res, opt)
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
