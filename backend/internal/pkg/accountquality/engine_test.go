package accountquality

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

func spec(test string) Request {
	r := Request{Test: test, Model: "fixture-model"}
	r.Defaults()
	return r
}

func TestCandyVerdictAndBoundaries(t *testing.T) {
	for _, tc := range []struct {
		answer string
		pass   bool
	}{{"答案：21 个", true}, {"121", false}, {"210", false}, {"20", false}, {"(21)", true}} {
		r := Evaluate(context.Background(), spec("candy"), func(context.Context, Turn) (Reply, error) { return Reply{Text: tc.answer}, nil })
		if r.Passed == nil || *r.Passed != tc.pass {
			t.Fatalf("answer %q: %+v", tc.answer, r)
		}
	}
}

func TestDiagnosticsNeverBecomeFailedVerdicts(t *testing.T) {
	for _, tc := range []struct {
		test, code string
		status     int
	}{{"candy", "", 429}, {"candy", "", 401}, {"candy", "unsupported_test", 0}, {"siwc", "subscription_sharing_usage_limit_exceeded", 403}, {"siwc", "subscription_sharing_invalid_user", 403}, {"siwc", "subscription_sharing_user_not_eligible", 401}} {
		t.Run(tc.test+tc.code, func(t *testing.T) {
			var calls int
			r := Evaluate(context.Background(), spec(tc.test), func(context.Context, Turn) (Reply, error) {
				calls++
				return Reply{}, &UpstreamError{Code: tc.code, Status: tc.status, Message: "diagnostic"}
			})
			if r.Passed != nil || calls != 1 {
				t.Fatalf("diagnostic became verdict or retried: %+v calls=%d", r, calls)
			}
		})
	}
	r := Evaluate(context.Background(), spec("siwc"), func(context.Context, Turn) (Reply, error) {
		return Reply{}, &UpstreamError{Status: 403, Code: "subscription_sharing_user_not_eligible", Message: "restricted"}
	})
	if r.Passed == nil || *r.Passed {
		t.Fatal("structured eligibility failure was lost")
	}
}

func TestDrawingRequiresHumanReview(t *testing.T) {
	r := Evaluate(context.Background(), spec("pelican"), func(_ context.Context, turn Turn) (Reply, error) {
		if turn.Prompt == CandyPrompt {
			t.Fatal("wrong prompt")
		}
		return Reply{Text: "```html\n<html><svg></svg></html>\n```"}, nil
	})
	if r.Status != "review" || r.Passed != nil || r.HTML == "" {
		t.Fatalf("drawing auto-judged: %+v", r)
	}
}

func TestFingerprintTransportPanicIsContained(t *testing.T) {
	r := spec("fingerprint")
	r.SampleConcurrency = 3
	result := Evaluate(context.Background(), r, func(context.Context, Turn) (Reply, error) { panic("faulty provider") })
	if result.Passed != nil || result.Status == "passed" || result.Status == "wrong" {
		t.Fatalf("unsafe fingerprint verdict: %+v", result)
	}
}

func TestCancellationAndLimits(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var calls atomic.Int32
	r := Evaluate(ctx, spec("candy"), func(context.Context, Turn) (Reply, error) { calls.Add(1); return Reply{}, errors.New("unexpected") })
	if calls.Load() != 0 || r.Passed != nil {
		t.Fatal("cancelled test executed or judged")
	}
	invalid := spec("candy")
	invalid.Runs = 100
	if invalid.Validate() == nil {
		t.Fatal("unbounded test count accepted")
	}
}
