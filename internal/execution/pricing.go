package execution

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ModelPrice is the current tariff. Prices are decimal currency units per million tokens.
// A report retains its own tariff snapshot; later edits never reprice past consumption.
type ModelPrice struct {
	Model    string            `json:"model" minLength:"1" maxLength:"120"`
	Currency string            `json:"currency" pattern:"^[A-Z]{3}$"`
	Prices   map[string]string `json:"prices" doc:"Category to decimal price per million tokens, at most six fractional digits. Missing categories are unpriced, not free."`
}

var decimalPrice = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})(\.[0-9]{1,6})?$`)

func (p ModelPrice) Check() error {
	if len(p.Model) == 0 || len(p.Model) > 120 || !utf8.ValidString(p.Model) || strings.TrimSpace(p.Model) != p.Model {
		return fmt.Errorf("model must contain 1 to 120 UTF-8 bytes without surrounding whitespace")
	}
	if len(p.Currency) != 3 {
		return fmt.Errorf("currency must contain three uppercase ASCII letters")
	}
	for _, c := range p.Currency {
		if c < 'A' || c > 'Z' {
			return fmt.Errorf("currency must contain three uppercase ASCII letters")
		}
	}
	if len(p.Prices) == 0 || len(p.Prices) > 32 {
		return fmt.Errorf("prices must contain 1 to 32 categories")
	}
	for category, price := range p.Prices {
		if len(category) == 0 || len(category) > 64 || !utf8.ValidString(category) || strings.TrimSpace(category) != category {
			return fmt.Errorf("price category must contain 1 to 64 UTF-8 bytes without surrounding whitespace")
		}
		if !decimalPrice.MatchString(price) {
			return fmt.Errorf("prices must be nonnegative decimals with at most nine integer and six fractional digits")
		}
	}
	return nil
}

// TokenCost uses decimal arithmetic; twelve fractional digits suffice for a
// six-decimal tariff divided by one million. Quantities may exceed int64 in totals.
func TokenCost(quantity, price string) (string, error) {
	q, ok := new(big.Int).SetString(quantity, 10)
	if !ok || q.Sign() < 0 || !decimalPrice.MatchString(price) {
		return "", fmt.Errorf("invalid token quantity or tariff")
	}
	p, _ := new(big.Rat).SetString(price)
	cost := new(big.Rat).Mul(new(big.Rat).SetInt(q), p)
	cost.Quo(cost, big.NewRat(1_000_000, 1))
	return strings.TrimRight(strings.TrimRight(cost.FloatString(12), "0"), "."), nil
}
