package progress

import (
	"errors"
	"testing"
	"time"
)

func TestRetryReplace(t *testing.T) {
	transient := errors.New("sharing violation")
	permanent := errors.New("disk full")
	isTransient := func(err error) bool { return errors.Is(err, transient) }

	for _, tc := range []struct {
		name      string
		results   []error
		wantErr   error
		wantCalls int
	}{
		{"success", []error{nil}, nil, 1},
		{"recovers", []error{transient, transient, nil}, nil, 3},
		{"permanent", []error{permanent}, permanent, 1},
		{"becomes_permanent", []error{transient, permanent}, permanent, 2},
		{"exhausted", []error{transient}, transient, len(replaceRetryDelays) + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			var slept []time.Duration
			err := retryReplace(func() error {
				result := tc.results[min(calls, len(tc.results)-1)]
				calls++
				return result
			}, isTransient, func(delay time.Duration) { slept = append(slept, delay) })
			if !errors.Is(err, tc.wantErr) || calls != tc.wantCalls || len(slept) != tc.wantCalls-1 {
				t.Fatalf("err=%v, calls=%d, slept=%v; очікував err=%v, calls=%d", err, calls, slept, tc.wantErr, tc.wantCalls)
			}
		})
	}
}
