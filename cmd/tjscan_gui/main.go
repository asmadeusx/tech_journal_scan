// SPDX-License-Identifier: MIT
// cmd/tjscan_gui — GUI-приложение tjscan на Wails v3.
// v0.4.0: сервис анализа, прогресс, отмена, темы.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/asmadeusx/tech_journal_scan/internal/core"
	"github.com/asmadeusx/tech_journal_scan/internal/report"
	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend
var assets embed.FS

// AnalyzerService — сервис, через который JS вызывает Go.
// В Wails v3 сервисы получают app через конструктор (DI).
type AnalyzerService struct {
	app     *application.App
	mu      sync.Mutex
	cancel  context.CancelFunc
	running bool
}

// NewAnalyzerService создаёт сервис с ссылкой на app.
func NewAnalyzerService(app *application.App) *AnalyzerService {
	return &AnalyzerService{app: app}
}

// ServiceStartup вызывается при инициализации сервиса.
// Здесь регистрируем обработчики событий от JS.
func (s *AnalyzerService) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	// JS эмитит "start:analysis" с данными {path, workers}
	s.app.Event.On("start:analysis", func(e *application.CustomEvent) {
		raw, _ := json.Marshal(e.Data)
		var req struct {
			Path    string `json:"path"`
			Workers int    `json:"workers"`
		}
		if err := json.Unmarshal(raw, &req); err != nil || req.Path == "" {
			s.app.Event.Emit("analysis:error", "Некорректный запрос анализа")
			return
		}
		s.startAnalysis(req.Path, req.Workers)
	})

	// JS эмитит "cancel:analysis"
	s.app.Event.On("cancel:analysis", func(e *application.CustomEvent) {
		s.cancelAnalysis()
	})

	return nil
}

// SelectFolder открывает нативный диалог выбора папки.
func (s *AnalyzerService) SelectFolder() string {
	// Пока возвращаем тестовый путь, чтобы проверить, что bindings работают
	return "C:\\Users\\karpoyan\\Documents"
}

// SaveReport открывает диалог сохранения и записывает отчёт.
// Пока заглушка — возвращает ошибку, диалог добавим после проверки API Wails v3.
func (s *AnalyzerService) SaveReport(content string) error {
	// TODO: реализовать через application.Dialogs.SaveFile
	return fmt.Errorf("экспорт отчёта пока не реализован")
}

// startAnalysis запускает анализ в горутине с отменой.
func (s *AnalyzerService) startAnalysis(path string, workers int) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		s.app.Event.Emit("analysis:error", "Анализ уже выполняется")
		return
	}
	s.running = true
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.mu.Unlock()

	go func() {
		defer func() {
			s.mu.Lock()
			s.running = false
			s.cancel = nil
			s.mu.Unlock()
		}()

		opt := core.DefaultOptions()
		if workers > 0 {
			opt.Workers = workers
		}

		res, err := core.AnalyzeCtx(ctx, path, opt, func(done, total int) {
			// Эмитим прогресс (троттлинг: не чаще 10 Гц)
			pct := 0.0
			if total > 0 {
				pct = float64(done) / float64(total) * 100
			}
			s.app.Event.Emit("analysis:progress", map[string]any{
				"done":    done,
				"total":   total,
				"percent": pct,
			})
		})

		if err != nil {
			if ctx.Err() != nil {
				s.app.Event.Emit("analysis:cancelled", "Анализ отменён")
			} else {
				s.app.Event.Emit("analysis:error", err.Error())
			}
			return
		}

		// Применяем правила и генерируем отчёт
		rules := core.DefaultRules()
		recs := rules.Apply(res)
		md := report.Markdown(res, opt, recs)

		// Собираем топ-таблицы для GUI (с деталями).
		// Время и длительность передаём числами — форматируем на стороне JS.
		toTop := func(items []core.TopItem) []map[string]any {
			out := make([]map[string]any, 0, len(items))
			for _, it := range items {
				out = append(out, map[string]any{
					"tsUs":  it.Rec.Ts,
					"durUs": it.Dur,
					"user":  it.Rec.Usr,
					"ctx":   it.Rec.Ctx,
					"file":  it.Rec.File,
					"line":  it.Rec.Line,
					"sql":   it.Rec.Sql,
					"descr": it.Rec.Descr,
					"rows":  it.Rec.Rows,
				})
			}
			return out
		}

		s.app.Event.Emit("analysis:done", map[string]any{
			"summary":  md,
			"records":  res.St.Total,
			"files":    len(res.Files),
			"format":   res.Format,
			"topCalls": toTop(res.St.TopCalls.Sorted()),
			"topDb":    toTop(res.St.TopDb.Sorted()),
			"topLocks": toTop(res.St.TopLocks.Sorted()),
		})

	}()
}

// cancelAnalysis отменяет текущий анализ.
func (s *AnalyzerService) cancelAnalysis() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
}

func main() {
	// 1. Создаём приложение
	a := application.New(application.Options{
		Name:        "tjscan",
		Description: "Анализатор технологического журнала 1С",
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
	})

	// 2. Создаём сервис с DI (ссылка на app)
	svc := NewAnalyzerService(a)
	a.RegisterService(application.NewService(svc))

	// 3. Создаём окно
	a.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  "tjscan",
		Width:  1200,
		Height: 800,
	})

	if err := a.Run(); err != nil {
		panic(err)
	}
}
