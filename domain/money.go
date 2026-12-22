package domain

// All money in the service is an int64 count of minor units (pesewas, cents,
// ...) paired with an ISO 4217 currency code. Floating point is never used.
// Percentages are basis points: 10000 = 100%.

const (
	// MaxAmountMinor bounds a single movement. It keeps amount*basisPoints
	// (10_000) far below the int64 limit, so allocation arithmetic cannot
	// overflow.
	MaxAmountMinor int64 = 1_000_000_000_000

	TotalBasisPoints = 10_000
)

// currencyExponent lists the supported currencies and their minor-unit
// exponent (number of decimal places). It is deliberately an allowlist:
// adding a currency is a conscious product decision.
var currencyExponent = map[string]int{
	"GHS": 2, "NGN": 2, "KES": 2, "ZAR": 2, "UGX": 0, "TZS": 2, "XOF": 0, "XAF": 0,
	"USD": 2, "EUR": 2, "GBP": 2, "CAD": 2, "AUD": 2, "JPY": 0, "KWD": 3,
}

// CurrencyExponent returns the number of decimal places for a supported currency.
func CurrencyExponent(code string) (int, bool) {
	e, ok := currencyExponent[code]
	return e, ok
}

// ValidateCurrency rejects unsupported or malformed currency codes.
func ValidateCurrency(code string) *Error {
	if _, ok := currencyExponent[code]; !ok {
		return ErrUnsupportedCurrency
	}
	return nil
}

// ValidateAmount checks a single movement amount.
func ValidateAmount(minor int64) *Error {
	if minor <= 0 || minor > MaxAmountMinor {
		return ErrInvalidAmount
	}
	return nil
}
