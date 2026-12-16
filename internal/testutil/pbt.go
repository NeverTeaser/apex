package testutil

import (
	"fmt"
	"math/rand"
	"testing"
)

// Gen generates a pseudo-random value of type T from rng.
type Gen[T any] func(rng *rand.Rand) T

// Check runs trials randomized checks of prop(val). On failure, if shrink != nil,
// it shrinks the failing counterexample greedily before calling t.Fatalf.
func Check[T any](t *testing.T, name string, seed int64, trials int, gen Gen[T], shrink func(T) []T, prop func(T) error) {
	t.Helper()
	rng := rand.New(rand.NewSource(seed)) //nolint:gosec // deterministic PRNG for reproducible property-based tests
	for i := 0; i < trials; i++ {
		v := gen(rng)
		if err := prop(v); err != nil {
			best, bestErr := v, err
			if shrink != nil {
				for step := 0; step < 64; step++ {
					improved := false
					for _, cand := range shrink(best) {
						if cerr := prop(cand); cerr != nil {
							best, bestErr = cand, cerr
							improved = true
							break
						}
					}
					if !improved {
						break
					}
				}
			}
			t.Fatalf("property %q falsified on trial %d/%d (seed=%d): %v\n  counterexample: %#v", name, i+1, trials, seed, bestErr, best)
		}
	}
}

// ShrinkString produces progressively smaller prefixes/suffixes/substrings of s.
func ShrinkString(s string) []string {
	r := []rune(s)
	n := len(r)
	if n == 0 {
		return nil
	}
	out := []string{"", string(r[:n/2]), string(r[n/2:])}
	if n > 1 {
		out = append(out, string(r[:n-1]), string(r[1:]))
	}
	return out
}

const (
	AlphaLower       = "abcdefghijklmnopqrstuvwxyz"
	AlphaNum         = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	AdversarialChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./:\\@!#$%^&*()+={}[]|;,'\"<>? \t\n\r\x00"
)

var cjkRunes = []rune("中文测试智能体助手研发部署安全密钥权限沙箱用户任务对话")

func RandString(rng *rand.Rand, alphabet string, minLen, maxLen int) string {
	n := minLen + rng.Intn(maxLen-minLen+1)
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[rng.Intn(len(alphabet))]
	}
	return string(b)
}

func RandUnicodeString(rng *rand.Rand, minLen, maxLen int) string {
	n := minLen + rng.Intn(maxLen-minLen+1)
	out := make([]rune, n)
	for i := range out {
		switch rng.Intn(4) {
		case 0:
			out[i] = cjkRunes[rng.Intn(len(cjkRunes))]
		case 1:
			out[i] = rune(AdversarialChars[rng.Intn(len(AdversarialChars))])
		default:
			out[i] = rune(AlphaNum[rng.Intn(len(AlphaNum))])
		}
	}
	return string(out)
}

func RandIPv4(rng *rand.Rand) string {
	return fmt.Sprintf("%d.%d.%d.%d", 1+rng.Intn(223), rng.Intn(256), rng.Intn(256), 1+rng.Intn(254))
}

func RandSubset(rng *rand.Rand, universe []string) []string {
	var out []string
	for _, x := range universe {
		if rng.Intn(2) == 0 {
			out = append(out, x)
		}
	}
	return out
}

func RandIdent(rng *rand.Rand, minLen, maxLen int) string {
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789-_"
	n := minLen + rng.Intn(maxLen-minLen+1)
	b := make([]byte, n)
	b[0] = AlphaLower[rng.Intn(len(AlphaLower))]
	for i := 1; i < n; i++ {
		b[i] = chars[rng.Intn(len(chars))]
	}
	return string(b)
}
