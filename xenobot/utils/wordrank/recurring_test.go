package wordrank

import "testing"

func TestRankRecurring(t *testing.T) {
	docs := []string{"chess night", "chess again", "more chess", "a pie", "a walk"}
	for range 95 {
		docs = append(docs, "nothing here")
	}
	for _, hit := range Rank("chess", docs) {
		if !hit.Recurring || hit.Rare {
			t.Errorf("3 of 100: %+v, want recurring and not rare", hit)
		}
	}
	// 5% of 100 is 5.
	docs[5], docs[6] = "chess", "chess"
	for _, hit := range Rank("chess", docs) {
		if !hit.Recurring {
			t.Errorf("5 of 100: %+v, want recurring", hit)
		}
	}
	docs[7] = "chess"
	for _, hit := range Rank("chess", docs) {
		if hit.Recurring {
			t.Errorf("6 of 100: %+v, want not recurring", hit)
		}
	}
}
