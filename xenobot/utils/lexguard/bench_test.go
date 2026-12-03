package lexguard

import (
	"sync/atomic"
	"testing"
)

// ~120-byte typical clean bilingual group reply.
const benchCleanMsg = "Запит розглянуто. Status check passed: команда оновила конфігурацію без зауважень."

// ~1,200-byte clean /unrolllong-scale summary paragraph.
const benchLongBriefMsg = "Учасники групи сьогодні обговорювали оновлення архітектури та результати тестування " +
	"нового сервісу. Команда інженерів перевірила конфігурацію, уточнила очікуваний час відповіді та " +
	"підтвердила, що система стабільно обробляє запити під навантаженням без затримок і втрати даних. " +
	"Окремо розглянули питання документації, локалізації інтерфейсу та моніторингу метрик у реальному часі. " +
	"За підсумками дискусії вирішили зафіксувати план релізу на наступний тиждень, провести додаткову " +
	"перевірку сумісності для старих клієнтів і оновити інструкцію для нових учасників проєкту. " +
	"The release checklist covers database migrations, cache warmup, rollback scripts, and alert thresholds " +
	"across all staging environments before production rollout. Every subsystem passed verification with " +
	"no suspicious behavior, and the team agreed to keep daily status summaries brief and factual."

const benchObfuscatedMsg = "<b>х</b>\u200bу\u202eй п1зда x0й"

func BenchmarkCheckClean(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if res := Check(benchCleanMsg); res.Blocked {
			b.Fatalf("unexpected block on clean text: %+v", res)
		}
	}
}

func BenchmarkCheckLongBrief(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if res := Check(benchLongBriefMsg); res.Blocked {
			b.Fatalf("unexpected block on long brief: %+v", res)
		}
	}
}

func BenchmarkCheckObfuscated(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if res := Check(benchObfuscatedMsg); !res.Blocked {
			b.Fatal("expected obfuscated payload to block")
		}
	}
}

// BenchmarkCheckCleanParallel guards concurrent read-only scaling of masterAC.Contains
// and matcherEngine lookups with zero lock contention.
func BenchmarkCheckCleanParallel(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	var blocked atomic.Bool
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if res := Check(benchCleanMsg); res.Blocked {
				blocked.Store(true)
			}
		}
	})
	if blocked.Load() {
		b.Fatal("unexpected block on clean text")
	}
}
