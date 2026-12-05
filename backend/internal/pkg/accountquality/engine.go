// Package accountquality contains the transport-independent evaluation engine.
// Candy, pelican prompts, Codex context and fingerprint data originate from
// zyxzjyzjj/cpa-testgptiq-plugin (MIT); see LICENSE.upstream and fingerprint/data/LICENSE.
package accountquality

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Wei-Shaw/sub2api/internal/pkg/accountquality/fingerprint"
)

const MaxOutputBytes = 8 << 20

const CandyPrompt = `不使用任何外部工具回答以下问题：

在一个黑色的袋子里放有三种口味的糖果，每种糖果有两种不同的形状（圆形和五角星形，不同的形状靠手感可以分辨）。现已知不同口味的糖和不同形状的数量统计如下表。参赛者需要在活动前决定摸出的糖果数目，那么，最少取出多少个糖果才能保证手中同时拥有不同形状的苹果味和桃子味的糖？（同时手中有圆形苹果味匹配五角星桃子味糖果，或者有圆形桃子味匹配五角星苹果味糖果都满足要求）

        苹果味  桃子味  西瓜味
圆形       7      9      8
五角星形   7      6      4
`

type Variant struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Prompt   string `json:"prompt"`
	Language string `json:"language"`
}

const pelicanPreamble = "不使用任何工具，也不要创建或修改文件，直接在回复中完成以下任务：\n\n"

var Variants = []Variant{
	// Simon Willison's pelican-on-a-bicycle test.
	{ID: "original", Label: "原版", Language: "html", Prompt: pelicanPreamble +
		"创建一个 HTML，内容是 SVG 绘制一个鹈鹕骑自行车的 2D 动画，你不需要任何测试，不要使用外部资产。\n\n" +
		"在一个 ```html 代码块中给出完整的 HTML 文件。"},
	// The pelican in a crowded scene, shouting the answer to the candy problem.
	{ID: "all-in-one", Label: "多合一版", Language: "svg", Prompt: pelicanPreamble +
		"做一张精细的SVG图片，内容是鹈鹕骑着自行车在孙悟空开的大型飞机机翼上骑行，\n" +
		"鹈鹕展开翅膀，上面托着秦始皇的北极熊，秦始皇骑在熊上打螺丝。鹈鹕喊出\n" +
		"“在一个黑色的袋子里放有三种口味的糖果，每种糖果有两种不同的形状（圆形和五角星形，不同的形状靠手感可以分辨）。现已知不同口味的糖和不同形状的数量统计如下表。参赛者需要在活动前决定摸出的糖果数目，那么，最少取出多少个糖果才能保证手中同时拥有不同形状的苹果味和桃子味的糖？（同时手中有圆形苹果味匹配五角星桃子味糖果，或者有圆形桃子味匹配五角星苹果味糖果都满足要求）\n" +
		"苹果味 桃子味 西瓜味\n" +
		"圆形 7 9 8\n" +
		"五角星形 7 6 4”\n\n" +
		"的结果数值\n\n" +
		"在一个 ```svg 代码块中给出完整的 SVG 文件。"},
}

// Request is immutable once enqueued. Timeout covers the whole account job,
// including confirmation attempts and retries, rather than restarting per retry.
type Request struct {
	Test                  string  `json:"test"`
	Model                 string  `json:"model"`
	Effort                string  `json:"effort"`
	Variant               string  `json:"variant"`
	ContextMode           string  `json:"context_mode"`
	Runs                  int     `json:"runs"`
	FailureThreshold      int     `json:"failure_threshold"`
	StopOnFailure         bool    `json:"stop_on_failure"`
	TimeoutSeconds        int     `json:"timeout_seconds"`
	SampleConcurrency     int     `json:"sample_concurrency"`
	FingerprintConfidence float64 `json:"fingerprint_confidence"`
	RetestPaused          bool    `json:"retest_paused"`
	// ExpectedModel is resolved once by the native account adapter, never sent as
	// the request model (mapping it twice can select a different upstream).
	ExpectedModel string `json:"-"`
}

func (r *Request) Defaults() {
	if r.Test == "" {
		r.Test = "candy"
	}
	if r.Effort == "" {
		r.Effort = "low"
	}
	if r.Variant == "" {
		r.Variant = "original"
	}
	if r.ContextMode == "" {
		r.ContextMode = "auto"
	}
	if r.Runs == 0 {
		r.Runs = 1
	}
	if r.FailureThreshold == 0 {
		r.FailureThreshold = 2
	}
	if r.TimeoutSeconds == 0 {
		switch r.Test {
		case "pelican", "candy":
			r.TimeoutSeconds = 600
		case "siwc":
			r.TimeoutSeconds = 60
		default:
			r.TimeoutSeconds = 300
		}
	}
	if r.SampleConcurrency == 0 {
		r.SampleConcurrency = 1
	}
	if r.FingerprintConfidence == 0 {
		r.FingerprintConfidence = 0.8
	}
}

func (r Request) Validate() error {
	if !slices.Contains([]string{"candy", "fingerprint", "pelican", "siwc"}, r.Test) {
		return errors.New("unknown evaluation type")
	}
	if strings.TrimSpace(r.Model) == "" || len(r.Model) > 200 || strings.IndexFunc(r.Model, unicode.IsControl) >= 0 {
		return errors.New("invalid model")
	}
	if !slices.Contains([]string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"}, r.Effort) {
		return errors.New("invalid reasoning effort")
	}
	if !slices.Contains([]string{"auto", "codex", "minimal"}, r.ContextMode) {
		return errors.New("invalid context mode")
	}
	if r.Runs < 1 || r.Runs > 10 || r.FailureThreshold < 1 || r.FailureThreshold > 5 || r.TimeoutSeconds < 30 || r.TimeoutSeconds > 1800 || r.SampleConcurrency < 1 || r.SampleConcurrency > 3 || r.FingerprintConfidence < 0.5 || r.FingerprintConfidence > 1 {
		return errors.New("evaluation limits are out of range")
	}
	if !slices.ContainsFunc(Variants, func(v Variant) bool { return v.ID == r.Variant }) {
		return errors.New("unknown pelican variant")
	}
	return nil
}

type Usage struct {
	InputTokens               int64 `json:"input_tokens"`
	OutputTokens              int64 `json:"output_tokens"`
	ReasoningTokens           int64 `json:"reasoning_tokens"`
	Requests                  int   `json:"usage_requests"`
	ReportedRequests          int   `json:"usage_reported_requests"`
	ReasoningReportedRequests int   `json:"reasoning_reported_requests"`
}

func (u *Usage) Add(v Usage) {
	u.InputTokens += v.InputTokens
	u.OutputTokens += v.OutputTokens
	u.ReasoningTokens += v.ReasoningTokens
	u.Requests += v.Requests
	u.ReportedRequests += v.ReportedRequests
	u.ReasoningReportedRequests += v.ReasoningReportedRequests
}

type Turn struct {
	Prompt, Instructions, Model, Effort, ContextMode string
	SIWC                                             bool
}

type Reply struct {
	Text  string
	Usage Usage
}
type Executor func(context.Context, Turn) (Reply, error)

type UpstreamError struct {
	Status    int
	Code      string
	Message   string
	Retryable bool
}

func (e *UpstreamError) Error() string { return e.Message }

type Sample struct {
	fingerprint.Challenge
	Text     string `json:"text,omitempty"`
	Error    string `json:"error,omitempty"`
	Parsed   int    `json:"parsed_numbers"`
	Valid    bool   `json:"accepted"`
	Attempts int    `json:"attempts"`
}

type Result struct {
	Test   string `json:"test"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
	Status string `json:"status"`
	// A nil verdict is diagnostic or requires human review. It never auto-pauses.
	Passed     *bool  `json:"passed"`
	Answer     string `json:"answer,omitempty"`
	HTML       string `json:"html,omitempty"`
	Variant    string `json:"variant,omitempty"`
	Error      string `json:"error,omitempty"`
	ErrorCode  string `json:"error_code,omitempty"`
	HTTPStatus int    `json:"http_status,omitempty"`
	Attempts   int    `json:"attempts"`
	DurationMS int64  `json:"duration_ms"`
	Usage
	Attribution      *fingerprint.Attribution `json:"attribution,omitempty"`
	Samples          []Sample                 `json:"samples,omitempty"`
	DetectorRevision string                   `json:"detector_revision,omitempty"`
	ExpectedModel    string                   `json:"expected_model,omitempty"`
}

func Evaluate(ctx context.Context, request Request, execute Executor) (result Result) {
	started := time.Now()
	result = Result{Test: request.Test, Model: request.Model, Effort: request.Effort}
	defer func() {
		result.DurationMS = time.Since(started).Milliseconds()
		if recover() != nil {
			result.Status, result.Error, result.Passed = "error", "evaluation failed unexpectedly", nil
		}
	}()
	if err := request.Validate(); err != nil {
		result.Status, result.Error = "error", err.Error()
		return
	}
	if request.Test == "fingerprint" {
		return evaluateFingerprint(ctx, request, execute)
	}
	turn := Turn{Model: request.Model, Effort: request.Effort, ContextMode: request.ContextMode, Prompt: CandyPrompt}
	var variant Variant
	switch request.Test {
	case "pelican":
		variant = Variants[slices.IndexFunc(Variants, func(v Variant) bool { return v.ID == request.Variant })]
		turn.Prompt, result.Variant = variant.Prompt, variant.ID
	case "siwc":
		turn.Prompt, turn.SIWC, turn.ContextMode = "Reply with OK.", true, "minimal"
	}
	var accept func(string) error
	if request.Test == "pelican" {
		accept = func(text string) error {
			var err error
			result.HTML, err = extractPage(text, variant.Language)
			return err
		}
	}
	reply, attempts, err := ask(ctx, turn, execute, accept)
	result.Attempts, result.Usage = attempts, reply.Usage
	if err != nil {
		result.Status, result.Error = "error", truncate(err.Error(), 1000)
		var upstream *UpstreamError
		if errors.As(err, &upstream) {
			result.HTTPStatus, result.ErrorCode = upstream.Status, upstream.Code
			if upstream.Code == "unsupported_test" {
				result.Status = "unsupported"
			}
			if request.Test == "siwc" {
				switch upstream.Code {
				case "subscription_sharing_user_not_eligible":
					result.Status = "restricted"
					result.Passed = boolPointer(false)
				case "subscription_sharing_usage_limit_exceeded":
					result.Status = "limited"
				case "subscription_sharing_invalid_user":
					result.Status = "auth_error"
				}
				if upstream.Status == 401 {
					result.Status, result.Passed = "auth_error", nil
				}
				if upstream.Status == 429 {
					result.Status, result.Passed = "limited", nil
				}
			}
		}
		return
	}
	switch request.Test {
	case "candy":
		result.Answer, result.Passed = truncate(reply.Text, 8000), boolPointer(HasStandalone21(reply.Text))
		result.Status = "passed"
		if !*result.Passed {
			result.Status = "wrong"
		}
	case "pelican":
		result.Status = "review"
	case "siwc":
		result.Status, result.Passed = "passed", boolPointer(true)
	}
	return
}

func ask(ctx context.Context, turn Turn, execute Executor, accept func(string) error) (reply Reply, attempts int, err error) {
	for attempts < 3 {
		if err = ctx.Err(); err != nil {
			return
		}
		attempts++
		out, requestErr := safeExecute(ctx, turn, execute)
		if out.Usage.Requests == 0 {
			out.Usage.Requests = 1
		}
		reply.Text = out.Text
		reply.Usage.Add(out.Usage)
		err = requestErr
		if err == nil && (len(out.Text) > MaxOutputBytes || (!turn.SIWC && strings.TrimSpace(out.Text) == "")) {
			err = errors.New("empty or oversized model answer")
		}
		if err == nil && accept != nil {
			err = accept(out.Text)
		}
		if err == nil || turn.SIWC || attempts == 3 {
			return
		}
		var upstream *UpstreamError
		if requestErr != nil && (!errors.As(err, &upstream) || !upstream.Retryable || upstream.Status == 429) {
			return
		}
		timer := time.NewTimer(time.Duration(attempts) * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return reply, attempts, ctx.Err()
		case <-timer.C:
		}
	}
	return
}

// Fingerprinting calls the executor on goroutines: recover inside each call so
// a faulty provider/plugin cannot crash the process or produce a wrong verdict.
func safeExecute(ctx context.Context, turn Turn, execute Executor) (reply Reply, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("evaluation transport failed unexpectedly")
		}
	}()
	return execute(ctx, turn)
}

func evaluateFingerprint(ctx context.Context, request Request, execute Executor) Result {
	result := Result{Test: "fingerprint", Model: request.Model, Effort: "none", DetectorRevision: fingerprint.Revision}
	challenges := fingerprint.Challenges()
	result.Samples = make([]Sample, len(challenges))
	replies := make([]fingerprint.Reply, len(challenges))
	usages := make([]Usage, len(challenges))
	jobs := make(chan int, len(challenges))
	for i := range challenges {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	for range request.SampleConcurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				challenge := challenges[i]
				var prepared fingerprint.Reply
				out, attempts, err := ask(ctx, Turn{Model: request.Model, Effort: "none", ContextMode: request.ContextMode, Prompt: challenge.Prompt, Instructions: challenge.Instructions}, execute, func(text string) error {
					if len(text) > 64000 {
						return errors.New("fingerprint answer exceeds 64 KB")
					}
					prepared = fingerprint.Prepare(text, challenge.ExpectedCount)
					if !prepared.Valid() {
						return errors.New("not enough valid fingerprint numbers")
					}
					return nil
				})
				replies[i], usages[i] = prepared, out.Usage
				sample := Sample{Challenge: challenge, Text: prepared.Text, Parsed: prepared.Count(), Valid: err == nil && prepared.Valid(), Attempts: attempts}
				if err != nil {
					sample.Error = truncate(err.Error(), 1000)
					replies[i] = fingerprint.Prepare("", challenge.ExpectedCount)
				}
				result.Samples[i] = sample
			}
		}()
	}
	wg.Wait()
	for i, sample := range result.Samples {
		result.Attempts += sample.Attempts
		result.Add(usages[i])
	}
	result.Attribution = fingerprint.Analyze(replies)
	result.Status = "inconclusive"
	if result.Attribution == nil {
		result.Status, result.Error = "error", "no valid fingerprint samples"
		return result
	}
	a := result.Attribution
	if a.Used != fingerprint.ChallengeCount || a.Probability == nil || *a.Probability < request.FingerprintConfidence {
		return result
	}
	// An unknown alias is diagnostic, never evidence that an account failed.
	expected := CanonicalModel(request.ExpectedModel)
	if expected == "" {
		expected = CanonicalModel(request.Model)
	}
	result.ExpectedModel = expected
	if !slices.ContainsFunc(a.Results, func(c fingerprint.Candidate) bool { return CanonicalModel(c.Model) == expected }) {
		return result
	}
	result.Passed = boolPointer(CanonicalModel(a.Prediction) == expected)
	result.Status = "passed"
	if !*result.Passed {
		result.Status = "wrong"
	}
	return result
}

func CanonicalModel(model string) string {
	model = strings.ToLower(strings.TrimSpace(model))
	model = model[strings.LastIndex(model, "/")+1:]
	if model == "gpt-6.1-sol" {
		return "gpt-6-astra"
	}
	if model == "deepseek-flash" {
		return "deepseek-v4.1-flash-1017"
	}
	return model
}

func HasStandalone21(text string) bool {
	digit := func(i int) bool { return i >= 0 && i < len(text) && text[i] >= '0' && text[i] <= '9' }
	for i := 0; i+1 < len(text); i++ {
		if text[i:i+2] == "21" && !digit(i-1) && !digit(i+2) {
			return true
		}
	}
	return false
}

var codeBlock = regexp.MustCompile("(?s)```[ \\t]*([\\w-]*)[^\\n]*\\n(.*?)\\n[ \\t]*```")

func extractPage(answer, language string) (string, error) {
	code := ""
	blocks := codeBlock.FindAllStringSubmatch(answer, -1)
	for _, block := range blocks {
		if strings.EqualFold(block[1], language) {
			code = strings.TrimSpace(block[2])
			break
		}
	}
	if code == "" {
		for _, block := range blocks {
			if strings.HasPrefix(strings.TrimSpace(block[2]), "<") {
				code = strings.TrimSpace(block[2])
				break
			}
		}
	}
	if code == "" && len(blocks) == 0 && strings.HasPrefix(strings.TrimSpace(answer), "<") {
		code = strings.TrimSpace(answer)
	}
	if code == "" || len(code) > 256<<10 {
		return "", errors.New("answer contains no markup, or markup exceeds 256 KiB")
	}
	if language == "svg" {
		return "<!doctype html><style>html,body{height:100%;margin:0}body>svg{display:block;width:100%;height:100%}</style>" + code, nil
	}
	return code, nil
}

func BuildCodexTurn(accountID string, turn Turn) (any, http.Header) {
	return codexTurn(accountID, turn.Model, strings.TrimSuffix(turn.Effort, "none"), turn.Instructions, turn.Prompt)
}
func boolPointer(value bool) *bool { return &value }
func truncate(text string, limit int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return string(runes)
}
func mustDecode[T any](data []byte) T {
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		panic(fmt.Errorf("embedded evaluation data: %w", err))
	}
	return value
}
