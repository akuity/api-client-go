package webhook

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

const (
	testSecret           = "dummy-secret"
	testPayloadSignature = "sha256=b9b977ae4446dd7e1291ce3bc789cb2cf58e86a83ac0b1ce99feb04c37d0d480"
)

var testPayload = []byte(`{"event_time": "2024-06-26T15:04:05Z"}`)

func TestComputeSignature(t *testing.T) {
	actual, err := ComputeSignature(testSecret, testPayload)
	require.NoError(t, err)
	require.Equal(t, testPayloadSignature, actual)
}

func TestVerifySignature(t *testing.T) {
	testCases := map[string]struct {
		secret   string
		expected bool
	}{
		"secret match": {
			secret:   testSecret,
			expected: true,
		},
		"secret mismatch": {
			secret:   "wrong-secret",
			expected: false,
		},
	}
	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			actual, err := VerifySignature(testPayloadSignature, tc.secret, testPayload)
			require.NoError(t, err)
			require.Equal(t, tc.expected, actual)
		})
	}
}

const (
	// testTimestamp is 2024-06-26T15:04:05Z, the event_time in testPayload.
	testTimestamp = "1719414245"
	// testPayloadSignatureV2 is HMAC-SHA256("dummy-secret", testTimestamp+"."+testPayload),
	// computed independently with Python's hmac module.
	testPayloadSignatureV2 = "sha256=83c27b8d5422077daae545aeebde68efdf497156edee7ee6b334c35ebcc87ba1"
)

var testTime = time.Date(2024, 6, 26, 15, 4, 5, 0, time.UTC)

type TimestampSignatureSuite struct {
	suite.Suite
	clock time.Time
}

func TestTimestampSignatureSuite(t *testing.T) {
	suite.Run(t, new(TimestampSignatureSuite))
}

func (s *TimestampSignatureSuite) SetupTest() {
	s.clock = testTime
	now = func() time.Time { return s.clock }
}

func (s *TimestampSignatureSuite) TearDownTest() {
	now = time.Now
}

func (s *TimestampSignatureSuite) TestComputeKnownAnswer() {
	sig, err := ComputeSignatureWithTimestamp(testSecret, testTime, testPayload)
	s.Require().NoError(err)
	s.Require().Equal(testPayloadSignatureV2, sig)

	// Sub-second precision is dropped: the header carries whole seconds.
	sig, err = ComputeSignatureWithTimestamp(testSecret, testTime.Add(999*time.Millisecond), testPayload)
	s.Require().NoError(err)
	s.Require().Equal(testPayloadSignatureV2, sig)
}

func (s *TimestampSignatureSuite) TestComputeDiffersFromV1AndByTimestamp() {
	sig, err := ComputeSignatureWithTimestamp(testSecret, testTime, testPayload)
	s.Require().NoError(err)
	s.Require().NotEqual(testPayloadSignature, sig)

	later, err := ComputeSignatureWithTimestamp(testSecret, testTime.Add(time.Second), testPayload)
	s.Require().NoError(err)
	s.Require().NotEqual(sig, later)
}

func (s *TimestampSignatureSuite) TestComputeEmptySecret() {
	_, err := ComputeSignatureWithTimestamp("", testTime, testPayload)
	s.Require().ErrorIs(err, ErrEmptySecret)
}

func (s *TimestampSignatureSuite) TestVerify() {
	tolerance := 2 * time.Minute
	cases := map[string]struct {
		signature string
		timestamp string
		secret    string
		payload   []byte
		// passZeroTolerance passes 0 instead of the 2m tolerance.
		passZeroTolerance bool
		clock             time.Time
		wantErr           error
	}{
		"valid at the same second": {
			clock: testTime,
		},
		"valid exactly at tolerance in the past": {
			clock: testTime.Add(tolerance),
		},
		"valid exactly at tolerance in the future": {
			clock: testTime.Add(-tolerance),
		},
		"stale one second past tolerance": {
			clock:   testTime.Add(tolerance + time.Second),
			wantErr: ErrTimestampOutOfTolerance,
		},
		"future one second past tolerance": {
			clock:   testTime.Add(-tolerance - time.Second),
			wantErr: ErrTimestampOutOfTolerance,
		},
		"zero tolerance falls back to default: accepted at default": {
			passZeroTolerance: true,
			clock:             testTime.Add(DefaultTimestampTolerance),
		},
		"zero tolerance falls back to default: rejected past default": {
			passZeroTolerance: true,
			clock:             testTime.Add(DefaultTimestampTolerance + time.Second),
			wantErr:           ErrTimestampOutOfTolerance,
		},
		"tampered body": {
			payload: []byte(`{"event_time": "2024-06-26T15:04:06Z"}`),
			clock:   testTime,
			wantErr: ErrSignatureMismatch,
		},
		"timestamp rewritten to now is a mismatch, not stale": {
			timestamp: "1719414845",
			clock:     testTime.Add(10 * time.Minute),
			wantErr:   ErrSignatureMismatch,
		},
		"wrong secret": {
			secret:  "wrong-secret",
			clock:   testTime,
			wantErr: ErrSignatureMismatch,
		},
		"v1 signature presented as v2": {
			signature: testPayloadSignature,
			clock:     testTime,
			wantErr:   ErrSignatureMismatch,
		},
		"non-numeric timestamp": {
			timestamp: "2024-06-26T15:04:05Z",
			clock:     testTime,
			wantErr:   ErrInvalidTimestamp,
		},
		"signed timestamp": {
			timestamp: "+1719414245",
			clock:     testTime,
			wantErr:   ErrInvalidTimestamp,
		},
		"empty timestamp": {
			timestamp: "-",
			clock:     testTime,
			wantErr:   ErrInvalidTimestamp,
		},
		"overflowing timestamp": {
			timestamp: "99999999999999999999",
			clock:     testTime,
			wantErr:   ErrInvalidTimestamp,
		},
		"non-hex signature": {
			signature: "sha256=zz",
			clock:     testTime,
			wantErr:   ErrInvalidSignature,
		},
		"missing prefix": {
			signature: "83c27b8d5422077daae545aeebde68efdf497156edee7ee6b334c35ebcc87ba1",
			clock:     testTime,
			wantErr:   ErrInvalidSignature,
		},
		"empty signature": {
			signature: "-",
			clock:     testTime,
			wantErr:   ErrInvalidSignature,
		},
		"empty secret": {
			secret:  "-",
			clock:   testTime,
			wantErr: ErrEmptySecret,
		},
	}
	for name, tc := range cases {
		s.Run(name, func() {
			signature := orDefault(tc.signature, testPayloadSignatureV2)
			timestamp := orDefault(tc.timestamp, testTimestamp)
			secret := orDefault(tc.secret, testSecret)
			payload := testPayload
			if tc.payload != nil {
				payload = tc.payload
			}
			toleranceArg := tolerance
			if tc.passZeroTolerance {
				toleranceArg = 0
			}
			s.clock = tc.clock

			err := VerifySignatureWithTimestamp(signature, timestamp, secret, payload, toleranceArg)
			if tc.wantErr == nil {
				s.Require().NoError(err)
				return
			}
			s.Require().ErrorIs(err, tc.wantErr)
		})
	}
}

func (s *TimestampSignatureSuite) TestRoundTripWithRealClock() {
	now = time.Now
	sentAt := time.Now()
	sig, err := ComputeSignatureWithTimestamp(testSecret, sentAt, testPayload)
	s.Require().NoError(err)
	ts := strconv.FormatInt(sentAt.Unix(), 10)
	s.Require().NoError(VerifySignatureWithTimestamp(sig, ts, testSecret, testPayload, DefaultTimestampTolerance))
}

// orDefault maps "" to def and "-" to "", so a case can ask for an empty value.
func orDefault(v, def string) string {
	switch v {
	case "":
		return def
	case "-":
		return ""
	default:
		return v
	}
}
