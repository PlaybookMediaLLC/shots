// Package totp implements RFC 6238 Time-Based One-Time Password generation
// for zero-LLM-exposure staging test account MFA inside browser workers.
package totp

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Spec describes a parsed RFC 6238 TOTP configuration.
type Spec struct {
	Secret    []byte
	Digits    int
	Period    int64
	Algorithm string
}

// String redacts the TOTP secret from logs and formatting.
func (s Spec) String() string { return "[redacted-totp-spec]" }

// Parse parses either an otpauth://totp/... URI or a raw Base32 secret string.
func Parse(raw string) (Spec, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return Spec{}, errors.New("TOTP secret is empty")
	}
	spec := Spec{Digits: 6, Period: 30, Algorithm: "SHA1"}
	secretStr := trimmed
	if strings.HasPrefix(strings.ToLower(trimmed), "otpauth://") {
		parsed, err := url.Parse(trimmed)
		if err != nil || strings.ToLower(parsed.Host) != "totp" {
			return Spec{}, errors.New("invalid otpauth TOTP URI")
		}
		q := parsed.Query()
		secretStr = q.Get("secret")
		if d := strings.TrimSpace(q.Get("digits")); d != "" {
			digits, err := strconv.Atoi(d)
			if err != nil || (digits != 6 && digits != 8) {
				return Spec{}, errors.New("TOTP digits must be 6 or 8")
			}
			spec.Digits = digits
		}
		if p := strings.TrimSpace(q.Get("period")); p != "" {
			period, err := strconv.ParseInt(p, 10, 64)
			if err != nil || period < 15 || period > 120 {
				return Spec{}, errors.New("TOTP period must be between 15 and 120 seconds")
			}
			spec.Period = period
		}
		if alg := strings.ToUpper(strings.TrimSpace(q.Get("algorithm"))); alg != "" {
			switch alg {
			case "SHA1", "SHA256", "SHA512":
				spec.Algorithm = alg
			default:
				return Spec{}, errors.New("unsupported TOTP algorithm")
			}
		}
	}
	normalized := strings.ToUpper(strings.NewReplacer(" ", "", "-", "", "\t", "", "\n", "").Replace(secretStr))
	decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.TrimRight(normalized, "="))
	if err != nil || len(decoded) < 10 {
		return Spec{}, errors.New("TOTP secret must be valid Base32 with at least 80 bits")
	}
	spec.Secret = decoded
	return spec, nil
}

// Generate produces the RFC 6238 numeric code for the given timestamp.
func Generate(spec Spec, at time.Time) (string, error) {
	if len(spec.Secret) == 0 || spec.Period <= 0 || (spec.Digits != 6 && spec.Digits != 8) {
		return "", errors.New("invalid TOTP spec")
	}
	counter := uint64(at.UTC().Unix() / spec.Period)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)
	var h func() hash.Hash
	switch strings.ToUpper(spec.Algorithm) {
	case "", "SHA1":
		h = sha1.New
	case "SHA256":
		h = sha256.New
	case "SHA512":
		h = sha512.New
	default:
		return "", errors.New("unsupported TOTP algorithm")
	}
	mac := hmac.New(h, spec.Secret)
	mac.Write(buf[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	code := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) |
		uint32(sum[offset+3])
	mod := uint32(math.Pow10(spec.Digits))
	return fmt.Sprintf("%0*d", spec.Digits, code%mod), nil
}

// GenerateFresh returns the current TOTP code and remaining validity duration.
func GenerateFresh(spec Spec, now time.Time) (string, time.Duration, error) {
	if spec.Period <= 0 {
		return "", 0, errors.New("invalid TOTP period")
	}
	rem := time.Duration(spec.Period-(now.UTC().Unix()%spec.Period)) * time.Second
	code, err := Generate(spec, now)
	return code, rem, err
}

// WaitFresh sleeps until the next TOTP window if fewer than minRemaining seconds
// remain in the current window, then returns a fresh code.
func WaitFresh(ctx interface {
	Done() <-chan struct{}
	Err() error
}, spec Spec, minRemaining time.Duration) (string, error) {
	if spec.Period <= 0 {
		return "", errors.New("invalid TOTP period")
	}
	now := time.Now().UTC()
	rem := time.Duration(spec.Period-(now.Unix()%spec.Period)) * time.Second
	if minRemaining > 0 && rem < minRemaining {
		timer := time.NewTimer(rem + 250*time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-timer.C:
			now = time.Now().UTC()
		}
	}
	return Generate(spec, now)
}
