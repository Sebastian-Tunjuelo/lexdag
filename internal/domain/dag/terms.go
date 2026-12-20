package dag

import (
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
)

// TermDimension identifica la dimensión física/financiera de un término de portada.
type TermDimension string

const (
	DimDurationExact    TermDimension = "duration_exact"
	DimDurationCalendar TermDimension = "duration_calendar"
	DimMoney            TermDimension = "money"
	DimPercent          TermDimension = "percent"
)

const maxTermValueLen = 128

var strictDecimalRe = regexp.MustCompile(`^[+-]?[0-9]+(?:\.[0-9]+)?$`)

// iso4217Decimals define el catálogo v1 de monedas ISO-4217 soportadas y sus decimales menores.
var iso4217Decimals = map[string]int64{
	"USD": 2,
	"EUR": 2,
	"GBP": 2,
	"CAD": 2,
	"MXN": 2,
	"COP": 2,
	"BRL": 2,
	"CLP": 2,
	"PEN": 2,
	"ARS": 2,
	"CHF": 2,
	"AUD": 2,
	"JPY": 0,
	"KRW": 0,
}

// CanonicalTerm representa un término de portada normalizado con aritmética exacta (sin float64).
type CanonicalTerm struct {
	Dimension      TermDimension
	Currency       string // ISO-4217 solo si Dimension == DimMoney
	CanonicalUnit  string // "seconds" | "months" | "<ISO-4217>:minor" | "percent"
	CanonicalValue string // decimal exacto normalizado o entero de unidades menores
	exact          *big.Rat
}

// ParseTerm valida y convierte un término crudo en su representación canónica exacta sin float64.
func ParseTerm(raw clause.RawTerm) (CanonicalTerm, error) {
	valStr := strings.TrimSpace(string(raw.Value))
	unitStr := strings.TrimSpace(raw.Unit)

	if valStr == "" {
		return CanonicalTerm{}, newDomainError(ErrCodeUnsupportedTermUnit, "valor de término vacío", nil)
	}
	if len(valStr) > maxTermValueLen {
		return CanonicalTerm{}, newDomainError(ErrCodeUnsupportedTermUnit, "valor de término excede la longitud máxima permitida", nil)
	}
	if !strictDecimalRe.MatchString(valStr) {
		return CanonicalTerm{}, newDomainError(ErrCodeUnsupportedTermUnit, fmt.Sprintf("valor decimal inválido %q", valStr), nil)
	}
	if unitStr == "" {
		return CanonicalTerm{}, newDomainError(ErrCodeUnsupportedTermUnit, "unidad de término vacía", nil)
	}

	rat, ok := new(big.Rat).SetString(valStr)
	if !ok {
		return CanonicalTerm{}, newDomainError(ErrCodeUnsupportedTermUnit, fmt.Sprintf("no se pudo parsear el decimal exacto %q", valStr), nil)
	}

	lowerUnit := strings.ToLower(unitStr)
	switch lowerUnit {
	case "second", "seconds":
		return buildDurationExact(rat, 1)
	case "minute", "minutes":
		return buildDurationExact(rat, 60)
	case "hour", "hours":
		return buildDurationExact(rat, 3600)
	case "day", "days":
		return buildDurationExact(rat, 86400)
	case "month", "months":
		return buildDurationCalendar(rat, 1)
	case "year", "years":
		return buildDurationCalendar(rat, 12)
	case "percent":
		return CanonicalTerm{
			Dimension:      DimPercent,
			CanonicalUnit:  "percent",
			CanonicalValue: formatExactDecimal(rat),
			exact:          rat,
		}, nil
	}

	upperUnit := strings.ToUpper(unitStr)
	if decimals, exists := iso4217Decimals[upperUnit]; exists {
		scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(decimals), nil)
		scaled := new(big.Rat).Mul(rat, new(big.Rat).SetInt(scale))
		if !scaled.IsInt() {
			return CanonicalTerm{}, newDomainError(
				ErrCodeUnsupportedTermUnit,
				fmt.Sprintf("precisión excede los %d decimales permitidos para %s", decimals, upperUnit),
				nil,
			)
		}
		minor := scaled.Num()
		canonicalVal := "0"
		if minor.Sign() != 0 {
			canonicalVal = minor.String()
		}
		return CanonicalTerm{
			Dimension:      DimMoney,
			Currency:       upperUnit,
			CanonicalUnit:  upperUnit + ":minor",
			CanonicalValue: canonicalVal,
			exact:          new(big.Rat).SetInt(minor),
		}, nil
	}

	return CanonicalTerm{}, newDomainError(
		ErrCodeUnsupportedTermUnit,
		fmt.Sprintf("unidad de término no soportada %q", unitStr),
		nil,
	)
}

func buildDurationExact(rat *big.Rat, factor int64) (CanonicalTerm, error) {
	if rat.Sign() < 0 {
		return CanonicalTerm{}, newDomainError(ErrCodeUnsupportedTermUnit, "la duración exacta no puede ser negativa", nil)
	}
	scaled := new(big.Rat).Mul(rat, big.NewRat(factor, 1))
	return CanonicalTerm{
		Dimension:      DimDurationExact,
		CanonicalUnit:  "seconds",
		CanonicalValue: formatExactDecimal(scaled),
		exact:          scaled,
	}, nil
}

func buildDurationCalendar(rat *big.Rat, factor int64) (CanonicalTerm, error) {
	if rat.Sign() < 0 {
		return CanonicalTerm{}, newDomainError(ErrCodeUnsupportedTermUnit, "la duración calendario no puede ser negativa", nil)
	}
	scaled := new(big.Rat).Mul(rat, big.NewRat(factor, 1))
	return CanonicalTerm{
		Dimension:      DimDurationCalendar,
		CanonicalUnit:  "months",
		CanonicalValue: formatExactDecimal(scaled),
		exact:          scaled,
	}, nil
}

// formatExactDecimal formatea un *big.Rat cuyo denominador reducido solo tiene factores 2 y 5
// como cadena decimal exacta sin ceros sobrantes ni aritmética de punto flotante.
func formatExactDecimal(r *big.Rat) string {
	if r == nil || r.Sign() == 0 {
		return "0"
	}

	neg := r.Sign() < 0
	num := new(big.Int).Abs(r.Num())
	den := new(big.Int).Set(r.Denom())

	bigTwo := big.NewInt(2)
	bigFive := big.NewInt(5)
	bigZero := big.NewInt(0)
	bigOne := big.NewInt(1)
	rem := new(big.Int)

	twos := int64(0)
	for {
		q, rr := new(big.Int).QuoRem(den, bigTwo, rem)
		if rr.Cmp(bigZero) != 0 {
			break
		}
		den = q
		twos++
	}

	fives := int64(0)
	for {
		q, rr := new(big.Int).QuoRem(den, bigFive, rem)
		if rr.Cmp(bigZero) != 0 {
			break
		}
		den = q
		fives++
	}

	if den.Cmp(bigOne) != 0 {
		return r.RatString()
	}

	scale := twos
	if fives > scale {
		scale = fives
	}
	if scale > twos {
		num.Mul(num, new(big.Int).Exp(bigTwo, big.NewInt(scale-twos), nil))
	}
	if scale > fives {
		num.Mul(num, new(big.Int).Exp(bigFive, big.NewInt(scale-fives), nil))
	}

	digits := num.String()
	var out string
	if scale == 0 {
		out = digits
	} else {
		s := int(scale)
		if len(digits) <= s {
			digits = strings.Repeat("0", s-len(digits)+1) + digits
		}
		split := len(digits) - s
		intPart := digits[:split]
		fracPart := strings.TrimRight(digits[split:], "0")
		if fracPart == "" {
			out = intPart
		} else {
			out = intPart + "." + fracPart
		}
	}

	if neg && out != "0" {
		return "-" + out
	}
	return out
}

// NormalizeTerms normaliza de forma determinística todos los términos crudos de un documento.
func NormalizeTerms(raw map[string]clause.RawTerm) (map[string]CanonicalTerm, error) {
	if len(raw) == 0 {
		return map[string]CanonicalTerm{}, nil
	}

	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make(map[string]CanonicalTerm, len(raw))
	for _, k := range keys {
		if strings.TrimSpace(k) == "" {
			return nil, newDomainError(ErrCodeUnsupportedTermUnit, "clave de término vacía", nil)
		}
		term, err := ParseTerm(raw[k])
		if err != nil {
			return nil, newDomainError(
				ErrCodeUnsupportedTermUnit,
				fmt.Sprintf("término %q inválido", k),
				err,
			)
		}
		out[k] = term
	}
	return out, nil
}

// CompareTerms compara exactamente dos términos canónicos compatibles.
// Devuelve -1 si a < b, 0 si a == b, +1 si a > b, o UNSUPPORTED_TERM_UNIT si son incompatibles.
func CompareTerms(a, b CanonicalTerm) (int, error) {
	if a.exact == nil || b.exact == nil {
		return 0, newDomainError(ErrCodeUnsupportedTermUnit, "término canónico no inicializado", nil)
	}
	if a.Dimension != b.Dimension {
		return 0, newDomainError(
			ErrCodeUnsupportedTermUnit,
			fmt.Sprintf("dimensiones incompatibles %q y %q", a.Dimension, b.Dimension),
			nil,
		)
	}
	if a.Dimension == DimMoney && a.Currency != b.Currency {
		return 0, newDomainError(
			ErrCodeUnsupportedTermUnit,
			fmt.Sprintf("monedas incompatibles %q y %q", a.Currency, b.Currency),
			nil,
		)
	}
	return a.exact.Cmp(b.exact), nil
}
