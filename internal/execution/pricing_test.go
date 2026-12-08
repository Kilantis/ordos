package execution

import "testing"

func TestTokenCost_DecimalPrecision(t *testing.T) {
	for _, test := range []struct{ quantity, price, want string }{{"1", "0.000001", "0.000000000001"}, {"1000000", "2.5", "2.5"}, {"9007199254740993", "0.1", "900719925.4740993"}, {"0", "20", "0"}} {
		got, err := TokenCost(test.quantity, test.price)
		if err != nil || got != test.want {
			t.Errorf("cost(%s,%s)=%s,%v want %s", test.quantity, test.price, got, err, test.want)
		}
	}
}
func TestModelPrice_RejectsInvalidTariffs(t *testing.T) {
	for _, price := range []string{"-1", "NaN", "1e3", "0.0000001", "1000000000", ""} {
		if err := (ModelPrice{Model: "provider/model", Currency: "USD", Prices: map[string]string{"input": price}}).Check(); err == nil {
			t.Errorf("accepted %q", price)
		}
	}
	if err := (ModelPrice{Model: "provider/model", Currency: "EUR", Prices: map[string]string{"input": "0"}}).Check(); err != nil {
		t.Fatal(err)
	}
}
