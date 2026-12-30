package wordrank

import "testing"

// Asking what was talked about or decided names no topic: such a question brings in nothing, and a topic
// word beside those verbs is still found.
func TestRankVerbsOfAsking(t *testing.T) {
	docs := []string{
		"Ми обговорювали, вирішили й домовились про відпустку. Казали, писали, розмовляли.",
		"Мы обсуждали, решили и договорились об отпуске.",
		"We discussed it, decided and agreed on the holiday.",
		"Hablamos, hablábamos, decidimos y dijimos algo de las vacaciones.",
		"Nous avons discuté, décidé et parlé des congés.",
		"Falamos, conversamos e decidimos sobre as férias.",
		"Kami membahas, bicarakan dan putuskan liburan.",
		"हमने छुट्टी पर चर्चा की और फैसला किया।",
	}
	for _, q := range []string{
		"Що ми вчора обговорювали?", "що ми обговорили і вирішили", "про що домовилися, що казали, розмовляли, писали?",
		"Что мы вчера обсуждали, что решили и договорились?", "What did we discuss and what was decided, agreed?",
		"¿De qué hablamos ayer, qué decidimos y dijimos?", "De quoi avons-nous discuté, parlé, qu'a-t-on décidé ?",
		"O que falamos, conversamos e decidimos ontem?", "Apa yang kita bicarakan, membahas dan putuskan kemarin?",
		"कल हमने क्या चर्चा की और क्या फैसला हुआ?",
	} {
		if hits := Rank(q, docs); len(hits) != 0 {
			t.Errorf("%q matched %d texts: %v", q, len(hits), hits)
		}
	}
	for q, want := range map[string]int{
		"що ми вирішили про відпустку": 0, "что решили про отпуске": 1, "what did we decide about the holiday": 2,
		"qu'avons-nous décidé pour les congés": 4, "हमने छुट्टी पर क्या फैसला किया": 7,
	} {
		if hits := Rank(q, docs); len(hits) != 1 || hits[0].Index != want {
			t.Errorf("%q: hits = %v, want text %d", q, hits, want)
		}
	}
}
