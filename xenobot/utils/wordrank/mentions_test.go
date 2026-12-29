package wordrank

import "testing"

func TestMentions(t *testing.T) {
	// Each form is one the name takes in a sentence, capitalised inside it.
	forms := map[string][]string{
		"Ольга": {"Ользі", "Ольгу", "Ольги"}, "Наталка": {"Наталці"}, "Оленка": {"Оленці"},
		"Вероніка": {"Вероніці"}, "Павел": {"Павла", "Павлу"}, "Павло": {"Павла", "Павлові"},
		"Лев": {"Льва", "Льву"}, "Федір": {"Федора", "Федору"}, "Пётр": {"Петра"}, "Петро": {"Петра", "Петрові"},
		"Артём": {"Артему", "Артема"}, "Артем": {"Артёма"}, "Ігор": {"Ігоря", "Ігорю"}, "Микола": {"Миколу", "Миколі"},
		"Олег": {"Олега", "Олегові"}, "Любов": {"Любові", "Любов’ю"}, "Наталя": {"Наталю", "Наталі"},
		"Марія": {"Марію", "Марією", "Марии"}, "Андрій": {"Андрієві", "Андрія"}, "Оля": {"Олю", "Олею"},
		"Юля": {"Юлю"}, "Олена": {"Олену", "Олени", "Олениного"}, "Тарас": {"Тарасові", "Тарасів"},
		"Тома": {"Тому", "Томі"}, "Віра": {"Віру"}, "Дана": {"Дані"}, "Olena": {"Olenas", "Olena’s"},
		"James": {"James"}, "Василь": {"Василя"}, "Сергей": {"Сергея"}, "Сашко": {"Сашка"}, "Max 2": {"Max"},
		"Мар'яна": {"Мар’яну"},
	}
	for name, words := range forms {
		for _, word := range words {
			if text := "Вчора бачили " + word + " там"; !Mentions(text, name) {
				t.Errorf("Mentions(%q, %q) = false", text, name)
			}
		}
	}
	for _, c := range []struct {
		text, name string
		want       bool
	}{
		{"Оленівка далеко", "Олена", false},
		{"Поїхали в Оленівку", "Олена", false},
		{"Alexandra came", "Alexander", false},
		{"nobody", "", false},
		{"nobody", "🙂", false},
		// Ordinary words name nobody.
		{"we saw the cat", "The One", false},
		{"він на роботі", "На", false},
		{"коли це буде", "Коля", false},
		{"Коли це буде", "Коля", false},
		{"тому й пішли", "Тома", false},
		{"Тому й пішли", "Тома", false},
		{"Тарас бачив Тому", "Тома", true},
		{"я вірю в це", "Віра", false},
		{"ці дані старі", "Дана", false},
		{"we bought jam", "James", false},
		{"We bought Jam", "James", false},
		{"it is 2 o'clock", "Max 2", false},
		{"без проблем для всіх", "Без реклами для всіх", false},
		// A name with no word of its own counts only whole.
		{"he will go", "Will", false},
		{"Will he go", "Will", true},
		{"Will he go", "Will Smith", false},
		{"We saw Will", "Will Smith", true},
		{"Dan moved house", "Dan", true},
		{"we saw the cat", "The Dude", false},
		{"The cat came", "The Dude", false},
		{"Я обіцяв", "Я", false},
		{"We asked Will", "Will", true},
		{"Ян прийшов пізно", "Ян", true},
		{"Яна прийшла пізно", "Ян", false},
		{"Бот Не для тебе щось сказав", "Не для тебе", true},
		{"це не для тебе", "Не для тебе", false},
		// Capitals: a first word counts, a lower-case one only as the name writes it.
		{"Тарас подарував Ользі кота", "Ольга", true},
		{"Ольга прийшла", "Ольга", true},
		{"бачили коля", "коля", true},
		{"бачили коля", "Коля", false},
		{"Done. Віра stayed", "Віра", true},
		{"हमने राम को देखा", "राम", true},
		// Forms that belong to another name.
		{"Бачили Ольга там", "Олег", false},
		{"Бачили Ольгу там", "Олег", false},
		{"Бачили Лена там", "Леон", false},
		{"Бачили Лену там", "Леон", false},
		{"Бачили Діна там", "Діон", false},
		{"Бачили Богданою там", "Богдан", false},
		{"Бачили Богдани там", "Богдан", false},
		{"Бачили Яніна там", "Яна", false},
		{"Бачили Аліна там", "Ала", false},
		{"Бачили Поліна там", "Пола", false},
		{"Це Олін кіт", "Оля", true},
		// One true case form of two names: matched for both.
		{"Бачили Валентина там", "Валентин", true},
		{"Бачили Валентина там", "Валентина", true},
	} {
		if got := Mentions(c.text, c.name); got != c.want {
			t.Errorf("Mentions(%q, %q) = %v", c.text, c.name, got)
		}
	}
}
