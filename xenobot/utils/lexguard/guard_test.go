package lexguard

import (
	"reflect"
	"sync"
	"testing"
)

func TestTracerCheckAndCheckAny(t *testing.T) {
	t.Parallel()

	t.Run("Result contract is strictly zero-PII and enums match spec", func(t *testing.T) {
		t.Parallel()

		rt := reflect.TypeOf(Result{})
		if rt.NumField() != 3 {
			t.Fatalf("Result field count = %d, want 3", rt.NumField())
		}
		wantFields := []string{"Blocked", "Category", "Tier"}
		for i, want := range wantFields {
			if got := rt.Field(i).Name; got != want {
				t.Errorf("Result field %d = %q, want %q", i, got, want)
			}
		}
		if CategoryPolicy != 12 {
			t.Errorf("CategoryPolicy = %d, want 12", CategoryPolicy)
		}
		if TierC != 3 {
			t.Errorf("TierC = %d, want 3", TierC)
		}
		if CategoryProfanity.String() == "" || TierA.String() == "" {
			t.Error("Category/Tier String() must return non-empty labels")
		}
	})

	tests := []struct {
		name  string
		input string
		want  Result
	}{
		{
			name:  "empty string",
			input: "",
			want:  Result{},
		},
		{
			name:  "whitespace only",
			input: "  \t\n  ",
			want:  Result{},
		},
		{
			name:  "clean prose",
			input: "Привіт, як справи сьогодні?",
			want:  Result{},
		},
		{
			name:  "tier A profanity root",
			input: "ти хуйня",
			want:  Result{Blocked: true, Category: CategoryProfanity, Tier: TierA},
		},
		{
			name:  "tier A p-root",
			input: "повна пизда",
			want:  Result{Blocked: true, Category: CategoryProfanity, Tier: TierA},
		},
		{
			name:  "tier B whole-word EN",
			input: "oh shit here",
			want:  Result{Blocked: true, Category: CategoryEnglishProfanity, Tier: TierB},
		},
		{
			name:  "tier B whole-word boundary misses substring",
			input: "shitty weather",
			want:  Result{},
		},
		{
			name:  "tier B translit hui",
			input: "say hui now",
			want:  Result{Blocked: true, Category: CategoryEvasionEuphemism, Tier: TierB},
		},
		{
			name:  "tier C collocation matches",
			input: "ну suka blyat тут",
			want:  Result{Blocked: true, Category: CategoryEvasionEuphemism, Tier: TierC},
		},
		{
			name:  "tier C bare suka allowed",
			input: "saya suka kopi",
			want:  Result{},
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Check(tc.input)
			if got != tc.want {
				t.Errorf("Check(%q) = %+v, want %+v", tc.input, got, tc.want)
			}
		})
	}

	t.Run("CheckAny stops on first blocked input", func(t *testing.T) {
		t.Parallel()
		got := CheckAny("", "чистий текст", "oh shit", "хуйня")
		want := Result{Blocked: true, Category: CategoryEnglishProfanity, Tier: TierB}
		if got != want {
			t.Errorf("CheckAny = %+v, want %+v", got, want)
		}
		if clean := CheckAny("один", "два"); clean.Blocked {
			t.Errorf("CheckAny clean = %+v, want unblocked", clean)
		}
	})

	t.Run("inspectAll reports multiple hits", func(t *testing.T) {
		t.Parallel()
		hits := inspectAll("shit хуйня")
		if len(hits) < 2 {
			t.Fatalf("inspectAll len = %d, want >= 2", len(hits))
		}
	})
}

func TestConcurrentCheckRace(t *testing.T) {
	t.Parallel()

	inputs := []string{
		"",
		"чистий український текст без порушень",
		"хуйня якась",
		"oh shit",
		"suka blyat",
		"saya tidak suka spam",
	}

	var wg sync.WaitGroup
	const goroutines = 10
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		i := i
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				in := inputs[(i+j)%len(inputs)]
				_ = Check(in)
				_ = CheckAny(in, "clean")
			}
		}()
	}
	wg.Wait()
}
