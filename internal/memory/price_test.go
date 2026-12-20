package memory

import "testing"

func TestAStatusCodeCannotSupportAPrice(t *testing.T) {
	const question = "Did the gallery approve $200 to book the venue?"
	for _, body := range []string{"HTTP 200 for the gallery.", "The venue holds 200.", "The deposit was $200.15.", "The gallery planned a $2000.00 fundraiser."} {
		if !missingPrice(question, []MemoryHit{{Memory: body}}) {
			t.Errorf("unrelated number in %q", body)
		}
	}
	for _, body := range []string{"The fee was $200.", "200 dollars", "USD 200.00", "$ 200.00", "200 USD"} {
		if missingPrice(question, nil, []MemoryHit{{Outcome: body}}) {
			t.Errorf("missed matching amount in %q", body)
		}
	}
	if missingPrice("Did it return 200?") || missingPrice("Were the quotes $2,500 or $300?", []MemoryHit{{Summary: "Bid was $2500."}}) {
		t.Fatal("ordinary number or alternative treated as a missing price")
	}
}
