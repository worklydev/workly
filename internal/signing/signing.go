// Package signing signs and verifies deliveries. The scheme matches the
// SDKs' verify() helpers, so changes here are breaking changes:
//
//	Workly-Timestamp: <unix seconds>
//	Workly-Signature: v1=<hex HMAC-SHA256 of "<timestamp>.<body>">
//
// The version prefix allows adding schemes (or several signatures during key
// rotation, comma-separated) without breaking verifiers.
package signing

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

const (
	HeaderSignature = "Workly-Signature"
	HeaderTimestamp = "Workly-Timestamp"
)

var (
	ErrInvalidSignature = errors.New("signature does not match")
	ErrExpired          = errors.New("timestamp outside tolerance")
	ErrMalformed        = errors.New("missing or malformed signature headers")
)

// Sign returns the Workly-Signature header value.
func Sign(secret []byte, timestamp int64, body []byte) string {
	var (
		sum [sha256.Size]byte
		out [3 + sha256.Size*2]byte
	)
	macInto(&sum, secret, timestamp, body)
	out[0], out[1], out[2] = 'v', '1', '='
	hex.Encode(out[3:], sum[:])
	return string(out[:])
}

// SignAll returns a Workly-Signature header value with one signature per
// secret, for rotating the signing secret: endpoints verifying with any of
// them accept the delivery.
func SignAll(secrets [][]byte, timestamp int64, body []byte) string {
	switch len(secrets) {
	case 0:
		return ""
	case 1:
		return Sign(secrets[0], timestamp, body)
	}
	const sigLen = 3 + sha256.Size*2
	buf := make([]byte, 0, len(secrets)*(sigLen+1)-1)
	var sum [sha256.Size]byte
	for i, s := range secrets {
		if i > 0 {
			buf = append(buf, ',')
		}
		macInto(&sum, s, timestamp, body)
		off := len(buf)
		buf = append(buf, "v1="...)
		buf = buf[:off+sigLen]
		hex.Encode(buf[off+3:], sum[:])
	}
	return string(buf)
}

func mac(secret []byte, timestamp int64, body []byte) []byte {
	var sum [sha256.Size]byte
	macInto(&sum, secret, timestamp, body)
	return sum[:]
}

func macInto(dst *[sha256.Size]byte, secret []byte, timestamp int64, body []byte) {
	h := hmac.New(sha256.New, secret)
	var tsBuf [24]byte
	ts := strconv.AppendInt(tsBuf[:0], timestamp, 10)
	ts = append(ts, '.')
	h.Write(ts)
	h.Write(body)
	h.Sum(dst[:0])
}

// Verify checks the signature and timestamp headers against body. A
// tolerance of zero skips the timestamp age check.
func Verify(secret []byte, signature, timestamp string, body []byte, tolerance time.Duration, now time.Time) error {
	if len(secret) == 0 {
		return ErrInvalidSignature
	}
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || signature == "" {
		return ErrMalformed
	}
	if tolerance < 0 || (tolerance > 0 && now.Sub(time.Unix(ts, 0)).Abs() > tolerance) {
		return ErrExpired
	}
	want := mac(secret, ts, body)
	for _, part := range strings.Split(signature, ",") {
		hexSig, ok := strings.CutPrefix(strings.TrimSpace(part), "v1=")
		if !ok || len(hexSig) != sha256.Size*2 {
			continue
		}
		if got, err := hex.DecodeString(hexSig); err == nil && hmac.Equal(got, want) {
			return nil
		}
	}
	return ErrInvalidSignature
}
