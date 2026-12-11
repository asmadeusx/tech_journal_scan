// SPDX-License-Identifier: MIT
package core

import "testing"

func TestRulesApply(t *testing.T) {
	// Создаём фиктивный результат с TDEADLOCK
	st := newStats(DefaultOptions())
	st.Events[EvTDEADLOCK] = &Counter{N: 5}
	st.Events[EvCALL] = &Counter{N: 100, Max: 6_000_000}     // 6000 мс
	st.Events[EvDBMSSQL] = &Counter{N: 1500, Max: 2_000_000} // 2000 мс

	res := &Result{St: st}
	rules := DefaultRules()
	recs := rules.Apply(res)

	// Должны быть минимум 3 рекомендации: TDEADLOCK, CALL, DB
	if len(recs) < 3 {
		t.Fatalf("want >=3 recommendations, got %d", len(recs))
	}

	// Первая — TDEADLOCK (критично)
	if recs[0].Priority != "Критично" {
		t.Errorf("first rec priority = %q, want Критично", recs[0].Priority)
	}
	if recs[0].Source != "TDEADLOCK=5 > 0" {
		t.Errorf("first rec source = %q", recs[0].Source)
	}
}

func TestRulesNoIssues(t *testing.T) {
	// Пустой результат — только инфо-рекомендации
	st := newStats(DefaultOptions())
	res := &Result{St: st}
	rules := DefaultRules()
	recs := rules.Apply(res)

	// Должны быть только инфо (CALL=0, DB=0)
	for _, r := range recs {
		if r.Priority != "Инфо" {
			t.Errorf("got priority %q, want only Инфо", r.Priority)
		}
	}
}
