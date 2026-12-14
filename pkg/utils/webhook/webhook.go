// Package webhook signs and verifies Akuity notification webhook deliveries.
// It is imported by external receivers, so it must not depend on internal packages.
package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	SignaturePrefix = "sha256="

	// SignatureHeader carries the HMAC of the body only. It does not protect
	// against replay; it is kept for receivers that already verify it.
	SignatureHeader = "X-Akuity-Signature-256"
	// SignatureV2Header carries the HMAC of "<timestamp>.<body>", binding the
	// signature to TimestampHeader so a captured delivery goes stale.
	SignatureV2Header = "X-Akuity-Signature-V2"
	// TimestampHeader is the Unix time in seconds at which the attempt was sent.
	TimestampHeader = "X-Akuity-Timestamp"

	// DefaultTimestampTolerance is the maximum clock distance, in either
	// direction, between a delivery's timestamp and the receiver's clock.
	DefaultTimestampTolerance = 5 * time.Minute
)

var (
	ErrEmptySecret             = errors.New("webhook secret is empty")
	ErrInvalidTimestamp        = errors.New("invalid webhook timestamp")
	ErrInvalidSignature        = errors.New("invalid webhook signature format")
	ErrSignatureMismatch       = errors.New("webhook signature mismatch")
	ErrTimestampOutOfTolerance = errors.New("webhook timestamp outside tolerance")
)

// now is the clock VerifySignatureWithTimestamp checks the window against;
// tests replace it.
var now = time.Now

// ComputeSignature returns the signature of the given payload that can be
// used to validate Akuity webhook requests.
func ComputeSignature(secret string, payload []byte) (string, error) {
	signature, err := computeSignature(secret, payload)
	if err != nil {
		return "", fmt.Errorf("get signature from payload: %w", err)
	}
	return SignaturePrefix + hex.EncodeToString(signature), nil
}

// VerifySignature verifies the given signature matches against the payload
func VerifySignature(signature, secret string, payload []byte) (bool, error) {
	actual, err := hex.DecodeString(strings.TrimPrefix(signature, SignaturePrefix))
	if err != nil {
		return false, fmt.Errorf("decode signature: %w", err)
	}

	expected, err := computeSignature(secret, payload)
	if err != nil {
		return false, fmt.Errorf("get signature from payload: %w", err)
	}
	return hmac.Equal(actual, expected), nil
}

// ComputeSignatureWithTimestamp returns the SignatureV2Header value for a
// delivery sent at timestamp: the HMAC of "<unix seconds>.<payload>".
func ComputeSignatureWithTimestamp(secret string, timestamp time.Time, payload []byte) (string, error) {
	if secret == "" {
		return "", ErrEmptySecret
	}
	signature, err := computeSignature(secret, timestampedPayload(strconv.FormatInt(timestamp.Unix(), 10), payload))
	if err != nil {
		return "", fmt.Errorf("get signature from payload: %w", err)
	}
	return SignaturePrefix + hex.EncodeToString(signature), nil
}

// VerifySignatureWithTimestamp verifies the SignatureV2Header value against
// the TimestampHeader value and the raw body, then rejects timestamps more
// than tolerance away from the current time. A tolerance <= 0 means
// DefaultTimestampTolerance. It returns nil only when both checks pass;
// failures wrap one of the Err* sentinels. A delivery replayed within the
// tolerance still verifies, so receivers should also de-duplicate on the
// body's eventId.
func VerifySignatureWithTimestamp(signature, timestamp, secret string, payload []byte, tolerance time.Duration) error {
	if secret == "" {
		return ErrEmptySecret
	}
	if tolerance <= 0 {
		tolerance = DefaultTimestampTolerance
	}
	unix, err := parseTimestamp(timestamp)
	if err != nil {
		return err
	}
	hexSignature, ok := strings.CutPrefix(signature, SignaturePrefix)
	if !ok {
		return fmt.Errorf("%w: missing %q prefix", ErrInvalidSignature, SignaturePrefix)
	}
	actual, err := hex.DecodeString(hexSignature)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSignature, err)
	}
	// The signed string is the header as received, so receivers in any
	// language can verify without reformatting the timestamp.
	expected, err := computeSignature(secret, timestampedPayload(timestamp, payload))
	if err != nil {
		return fmt.Errorf("get signature from payload: %w", err)
	}
	// Checked before the window so a forged timestamp reports as a mismatch,
	// not as a stale delivery.
	if !hmac.Equal(actual, expected) {
		return ErrSignatureMismatch
	}
	skew := now().Sub(time.Unix(unix, 0)).Abs()
	if skew > tolerance {
		return fmt.Errorf("%w: off by %s, tolerance %s", ErrTimestampOutOfTolerance, skew, tolerance)
	}
	return nil
}

// parseTimestamp accepts only unsigned decimal digits, the form the sender
// produces. Leading zeros still parse, which is safe: the HMAC covers the raw
// header, so a padded value does not verify against the sender's signature.
func parseTimestamp(timestamp string) (int64, error) {
	if timestamp == "" || strings.TrimLeft(timestamp, "0123456789") != "" {
		return 0, fmt.Errorf("%w: %q", ErrInvalidTimestamp, timestamp)
	}
	unix, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrInvalidTimestamp, err)
	}
	return unix, nil
}

func timestampedPayload(timestamp string, payload []byte) []byte {
	out := make([]byte, 0, len(timestamp)+1+len(payload))
	out = append(out, timestamp...)
	out = append(out, '.')
	return append(out, payload...)
}

func computeSignature(secret string, payload []byte) ([]byte, error) {
	sign := hmac.New(sha256.New, []byte(secret))
	if _, err := sign.Write(payload); err != nil {
		return nil, err
	}
	return sign.Sum(nil), nil
}
