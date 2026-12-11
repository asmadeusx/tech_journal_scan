// SPDX-License-Identifier: MIT
package core

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
)

// GeneratorConfig — настройки генератора синтетических логов.
type GeneratorConfig struct {
	Records int    // число записей
	Files   int    // число файлов
	Dir     string // каталог вывода
	Seed    int64  // seed для воспроизводимости
}

// DefaultGeneratorConfig возвращает настройки по умолчанию.
func DefaultGeneratorConfig() GeneratorConfig {
	return GeneratorConfig{Records: 100_000, Files: 4, Dir: "samples-gen", Seed: 42}
}

// Generate создаёт синтетические логи для бенчмарков.
// Формат: CSV, имена файлов YYMMDDHH.log.
func Generate(cfg GeneratorConfig) error {
	if cfg.Records <= 0 || cfg.Files <= 0 {
		return fmt.Errorf("invalid config")
	}
	rng := rand.New(rand.NewSource(cfg.Seed))
	if err := os.MkdirAll(cfg.Dir, 0o755); err != nil {
		return err
	}

	// Распределяем записи по файлам равномерно
	perFile := cfg.Records / cfg.Files
	remainder := cfg.Records % cfg.Files

	for i := 0; i < cfg.Files; i++ {
		count := perFile
		if i < remainder {
			count++
		}
		hh := i % 24
		fname := fmt.Sprintf("261211%02d.log", hh)
		path := filepath.Join(cfg.Dir, fname)
		if err := generateFile(path, count, rng); err != nil {
			return err
		}
	}
	return nil
}

func generateFile(path string, count int, rng *rand.Rand) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()

	contexts := []string{
		"ОбщийМодуль.Проведение(456)",
		"Документ.ЗаказПокупателя.МодульОбъекта(123)",
		"ОбщийМодуль.Запросы(789)",
		"Документ.РеализацияТоваров.МодульОбъекта(321)",
	}
	users := []string{"Иванов", "Петров", "Сидоров", "ОбменРИБ", "Кассир1"}
	threads := []int{2001, 2002, 2003, 2004, 2005, 2006}
	sql := "SELECT T1._IDRRef, T1._Number, T2._Fld1234 FROM dbo._Document123 T1 LEFT JOIN dbo._Document123_VT456 T2 ON T1._IDRRef = T2._Document123_IDRRef WHERE T1._Posted = 0x01"

	for i := 0; i < count; i++ {
		mm := i / 60
		ss := i % 60
		frac := rng.Intn(1000000)
		ts := fmt.Sprintf("%02d:%02d.%06d", mm%60, ss, frac)
		thread := threads[rng.Intn(len(threads))]
		user := users[rng.Intn(len(users))]
		ctx := contexts[rng.Intn(len(contexts))]

		r := rng.Float64()
		switch {
		case r < 0.30: // CALL
			dur := int(rng.NormFloat64()*100000 + 500000) // ~500мс ± 100мс
			if dur < 1000 {
				dur = 1000
			}
			fmt.Fprintf(f, "%s-%d,CALL,1,p:processName=rphost,t:clientID=%d,Usr='%s',Context='%s',Memory=%d\n",
				ts, dur, rng.Intn(100), user, ctx, rng.Intn(50000))

		case r < 0.55: // DBMSSQL
			dur := int(rng.NormFloat64()*500000 + 1000000) // ~1с ± 500мс
			if dur < 1000 {
				dur = 1000
			}
			fmt.Fprintf(f, "%s-%d,DBMSSQL,2,Usr='%s',Sql='%s\n%s',Rows=%d,Context='%s'\n",
				ts, dur, user, sql[:100], sql[100:], rng.Intn(1000), ctx)

		case r < 0.65: // TLOCK
			dur := int(rng.NormFloat64()*2000000 + 3000000) // ~3с ± 2с
			if dur < 1000 {
				dur = 1000
			}
			fmt.Fprintf(f, "%s-%d,TLOCK,2,Usr='%s',Regions='Документ.Заказ.Reference, РегистрНакопления.Товары',Locks='Exclusive',OSThread=%d\n",
				ts, dur, user, thread)
			// Следующая запись — CONTEXT для корреляции
			fmt.Fprintf(f, "%s-0,CONTEXT,1,OSThread=%d,Context='%s'\n",
				fmt.Sprintf("%02d:%02d.%06d", (mm+1)%60, 0, 0), thread, ctx)

		case r < 0.75: // EXCP
			fmt.Fprintf(f, "%s-0,EXCP,2,Usr='%s',Descr='Ошибка при выполнении операции: %s',Context='%s'\n",
				ts, user, "Поле объекта не обнаружено", ctx)

		case r < 0.85: // CONTEXT (для заполнения lastCtx)
			fmt.Fprintf(f, "%s-0,CONTEXT,1,OSThread=%d,Context='%s'\n",
				ts, thread, ctx)

		default: // SCALL
			fmt.Fprintf(f, "%s-%d,SCALL,1,Usr='%s',Context='%s'\n",
				ts, rng.Intn(10000), user, ctx)
		}
	}
	return nil
}
