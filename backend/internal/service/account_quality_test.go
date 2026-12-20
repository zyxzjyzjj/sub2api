//go:build unit

package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/accountquality"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
)

type qualityAccountsStub struct {
	AccountRepository
	account *Account
}

func TestQualityRetestOnlyOverridesItsOwnPause(t *testing.T) {
	ctx := context.Background()
	account := &Account{ID: 5, Platform: PlatformOpenAI, Status: StatusActive,
		Extra: map[string]any{AccountQualityPauseKey: map[string]any{"paused": true, "test": "candy", "model": "model"}}}
	run := AccountQualityRun{Spec: accountquality.Request{Test: "candy", Model: "model", RetestPaused: true}}
	pass := true
	out := AccountQualityOutcome{Status: "passed", Results: []accountquality.Result{{Status: "passed", Passed: &pass}}}
	require.True(t, account.CanRecoverFromQuality(ctx, run, out))
	require.False(t, account.IsSchedulable(), "testing must not open traffic before commit")
	require.True(t, account.IsQualityPaused())
	require.NotEmpty(t, account.QualityTestBlock(ctx, "model", false))
	run.Spec.Model = "other"
	require.False(t, account.CanRecoverFromQuality(ctx, run, out))
	run.Spec.Model = "model"
	run.Spec.Test = "siwc"
	require.False(t, account.CanRecoverFromQuality(ctx, run, out))
	run.Spec.Test = "candy"
	out.Results = append(out.Results, accountquality.Result{Status: "error"})
	require.False(t, account.CanRecoverFromQuality(ctx, run, out))
	until := time.Now().Add(time.Hour)
	account.RateLimitResetAt = &until
	require.NotEmpty(t, account.QualityTestBlock(ctx, "model", true))
	account.RateLimitResetAt = nil
	account.Status = StatusError
	require.NotEmpty(t, account.QualityTestBlock(ctx, "model", true))
	account.Status = StatusActive
	delete(account.Extra, AccountQualityPauseKey)
	require.NotEmpty(t, account.QualityTestBlock(ctx, "model", true))
	require.NotEmpty(t, account.QualityTestBlock(ctx, "model", false))
}

func (r *qualityAccountsStub) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}
func (r *qualityAccountsStub) UpdateExtra(context.Context, int64, map[string]any) error { return nil }

type qualityRecoveryAccountsStub struct {
	qualityAccountsStub
	resumeCalls int
}

func (r *qualityRecoveryAccountsStub) ResumeQualityAccount(context.Context, int64) error {
	r.resumeCalls++
	delete(r.account.Extra, AccountQualityPauseKey)
	r.account.Schedulable = true
	return nil
}

func TestQualityAdminSchedulingRecoveryPreservesPricingGate(t *testing.T) {
	for _, platform := range []string{PlatformOpenAI, PlatformOllamaCloud} {
		t.Run(platform, func(t *testing.T) {
			repo := &qualityRecoveryAccountsStub{qualityAccountsStub: qualityAccountsStub{account: &Account{
				ID: 7, Platform: platform, Type: AccountTypeAPIKey, Status: StatusActive,
				Credentials: map[string]any{"api_key": "fixture-only"},
				Extra:       map[string]any{AccountQualityPauseKey: map[string]any{"paused": true}},
			}}}
			svc := &adminServiceImpl{accountRepo: repo, billingService: NewBillingService(&config.Config{}, nil)}
			account, err := svc.SetAccountSchedulable(context.Background(), 7, true)
			if platform == PlatformOllamaCloud {
				requireModelPricingMissing(t, err)
				require.Zero(t, repo.resumeCalls, "quality recovery must not bypass upstream pricing admission")
				require.True(t, repo.account.IsQualityPaused())
				return
			}
			require.NoError(t, err)
			require.Equal(t, 1, repo.resumeCalls)
			require.False(t, account.IsQualityPaused())
			require.True(t, account.IsSchedulable())
		})
	}
}

type qualityRepoStub struct {
	AccountQualityRepository
	outcome   AccountQualityOutcome
	completed bool
	policy    *AccountQualityPolicy
}

func (r *qualityRepoStub) Policy(_ context.Context, id int64) (*AccountQualityPolicy, error) {
	if r.policy != nil {
		return r.policy, nil
	}
	return &AccountQualityPolicy{AccountID: id, Phase: "normal"}, nil
}

func (r *qualityRepoStub) Complete(_ context.Context, _ AccountQualityRun, out AccountQualityOutcome, _ string) (bool, error) {
	r.outcome = out
	r.completed = true
	return false, nil
}

type qualityUpstreamStub struct {
	HTTPUpstream
	answers    []string
	bodies     []string
	auth, host string
	status     int
	rawStream  string
}

func (s *qualityUpstreamStub) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	body, _ := io.ReadAll(req.Body)
	s.bodies = append(s.bodies, string(body))
	s.auth = req.Header.Get("Authorization")
	s.host = req.URL.Host
	answer := "21"
	if len(s.answers) > 0 {
		answer = s.answers[0]
		s.answers = s.answers[1:]
	}
	status := s.status
	if status == 0 {
		status = 200
	}
	data := "data: {\"type\":\"response.output_text.delta\",\"delta\":" + strconvQuoteQuality(answer) + "}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":10,\"output_tokens\":2,\"input_tokens_details\":{\"cached_tokens\":0}}}}\n\n"
	if s.rawStream != "" {
		data = s.rawStream
	}
	if status >= 400 {
		data = `{"error":{"code":"subscription_sharing_user_not_eligible","message":"restricted"}}`
	}
	header := http.Header{}
	header.Set("Content-Type", "text/event-stream")
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(data))}, nil
}
func (s *qualityUpstreamStub) DoWithTLS(req *http.Request, proxy string, id int64, n int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return s.Do(req, proxy, id, n)
}
func strconvQuoteQuality(s string) string { data, _ := json.Marshal(s); return string(data) }

func newQualityFixture() (*AccountQualityService, *qualityRepoStub, *qualityUpstreamStub) {
	account := &Account{ID: 7, Name: "fixture", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 2, Credentials: map[string]any{"api_key": "fixture-key", "model_mapping": map[string]any{"alias": "mapped", "mapped": "must-not-select"}}, Extra: map[string]any{}}
	accounts := &qualityAccountsStub{account: account}
	repo := &qualityRepoStub{}
	up := &qualityUpstreamStub{}
	tester := NewAccountTestService(accounts, nil, nil, nil, nil, up, &config.Config{}, nil)
	return NewAccountQualityService(repo, accounts, tester, nil), repo, up
}
func qualityTestSpec() accountquality.Request {
	r := accountquality.Request{Model: "alias", ContextMode: "minimal", Effort: "none", StopOnFailure: true}
	r.Defaults()
	return r
}

func TestQualityQuarantineUsesOneVerdictPerScheduledRound(t *testing.T) {
	s, repo, up := newQualityFixture()
	defer s.Stop()
	repo.policy = &AccountQualityPolicy{AccountID: 7, Enabled: true, Phase: "normal", Revision: 4}
	up.answers = []string{"20", "20", "20", "20", "20"}
	spec := qualityTestSpec()
	spec.Runs = 5
	spec.FailureThreshold = 5
	s.run(AccountQualityRun{ID: 1, AccountID: 7, Spec: spec, PolicyRevision: 4})
	require.Len(t, up.bodies, 1, "five failures must be five timed rounds, not five requests in the same job")
	require.True(t, repo.outcome.ConfirmedFailure)
	require.Len(t, repo.outcome.Results, 1)
}

func TestQualityCacheEvidenceControlsVerdict(t *testing.T) {
	for _, tc := range []struct{ usage, diagnostic string }{
		{`{"input_tokens_details":{"cached_tokens":0}}`, ""},
		{`{"input_tokens_details":{"cached_tokens":128}}`, "quality_cache_hit"},
		{`{"input_tokens_details":{"cached_tokens":0},"prompt_cache_hit_tokens":64}`, "quality_cache_hit"},
		{`{"input_tokens":1888}`, "quality_cache_unverified"},
		{`{"input_tokens_details":{"cached_tokens":null}}`, "quality_cache_unverified"},
	} {
		s, repo, up := newQualityFixture()
		up.rawStream = "data: " + `{"type":"response.output_text.delta","delta":"20"}` + "\n\ndata: " +
			`{"type":"response.completed","response":{"status":"completed","usage":` + tc.usage + "}}\n\n"
		s.run(AccountQualityRun{ID: 1, AccountID: 7, Spec: qualityTestSpec()})
		s.Stop()
		require.Equal(t, tc.diagnostic == "", repo.outcome.ConfirmedFailure)
		require.Equal(t, tc.diagnostic, repo.outcome.Results[0].ErrorCode)
		if tc.diagnostic != "" {
			require.Nil(t, repo.outcome.Results[0].Passed)
			require.Empty(t, repo.outcome.Results[0].Answer)
		}
	}
}

func TestQualityRequestsStartFresh(t *testing.T) {
	for _, mode := range []string{"minimal", "codex"} {
		var previous string
		for range 2 {
			req, err := http.NewRequest("POST", "https://chatgpt.com/backend-api/codex/responses", strings.NewReader(`{"model":"gpt-6","conversation":"old","previous_response_id":"old","prompt_cache_key":"old","input":"old"}`))
			require.NoError(t, err)
			req.Header.Set("session_id", "old")
			req.Header.Set("X-Codex-Turn-State", "old")
			call := qualityCall{turn: accountquality.Turn{Prompt: "test question", ContextMode: mode, Effort: "none"}, account: &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth}}
			require.NoError(t, call.patch(req))
			var body map[string]any
			require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
			session := req.Header.Get("Session-Id")
			require.NotEmpty(t, session)
			require.NotEqual(t, "old", session)
			require.NotEqual(t, previous, session)
			require.Equal(t, session, body["prompt_cache_key"])
			require.Equal(t, false, body["store"])
			require.NotContains(t, body, "conversation")
			require.NotContains(t, body, "previous_response_id")
			require.Empty(t, req.Header.Get("session_id"))
			require.Empty(t, req.Header.Get("X-Codex-Turn-State"))
			require.Contains(t, req.Header.Get("Cache-Control"), "no-store")
			previous = session
		}
	}
}

func TestQualityQuarantineDoesNotSendStaleRetest(t *testing.T) {
	s, repo, up := newQualityFixture()
	defer s.Stop()
	repo.policy = &AccountQualityPolicy{AccountID: 7, Enabled: true, Phase: "quarantined", Revision: 4, Cycle: 3, IdentityHash: "different-owner"}
	s.run(AccountQualityRun{ID: 1, AccountID: 7, Spec: qualityTestSpec(), PolicyRevision: 4, QuarantineCycle: 3})
	require.Empty(t, up.bodies)
	require.False(t, repo.outcome.ConfirmedFailure)
}

func TestQualityRunConfirmationAndNoFalsePause(t *testing.T) {
	for _, tc := range []struct {
		name     string
		answers  []string
		status   int
		wrong    bool
		requests int
	}{{"confirmed", []string{"20", "20"}, 0, true, 2}, {"recovered", []string{"20", "21"}, 0, false, 2}, {"quota", nil, 429, false, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			s, repo, up := newQualityFixture()
			defer s.Stop()
			up.answers = tc.answers
			up.status = tc.status
			s.run(AccountQualityRun{ID: 1, AccountID: 7, Spec: qualityTestSpec()})
			require.True(t, repo.completed)
			require.Equal(t, tc.wrong, repo.outcome.ConfirmedFailure)
			require.Len(t, up.bodies, tc.requests)
			for _, body := range up.bodies {
				require.Contains(t, body, `"model":"mapped"`)
				require.NotContains(t, body, "must-not-select")
				require.Contains(t, body, "糖果")
			}
		})
	}
}

func TestQualityRunWithoutPausingKeepsRequestedCount(t *testing.T) {
	s, repo, up := newQualityFixture()
	defer s.Stop()
	up.answers = []string{"20", "20", "20"}
	spec := qualityTestSpec()
	spec.StopOnFailure = false
	spec.Runs = 3
	s.run(AccountQualityRun{ID: 1, AccountID: 7, Spec: spec})
	require.Len(t, up.bodies, 3)
	require.Len(t, repo.outcome.Results, 3)
}

func TestQualityRepeatedDrawingsKeepRequestedCount(t *testing.T) {
	s, repo, up := newQualityFixture()
	defer s.Stop()
	up.answers = []string{"```html\n<svg></svg>\n```", "```html\n<svg></svg>\n```"}
	spec := qualityTestSpec()
	spec.Test, spec.Runs = "pelican", 2
	s.run(AccountQualityRun{ID: 1, AccountID: 7, Spec: spec})
	require.Len(t, up.bodies, 2)
	require.Len(t, repo.outcome.Results, 2)
	require.Equal(t, "review", repo.outcome.Status)
	require.False(t, repo.outcome.ConfirmedFailure)
}

func TestQualityObserverRejectsTruncatedResponsesAndIgnoresThoughts(t *testing.T) {
	for _, text := range []string{`{"type":"message_delta","delta":{"stop_reason":"max_tokens"}}`, `{"candidates":[{"finishReason":"MAX_TOKENS"}]}`, `{"choices":[{"finish_reason":"tool_calls"}]}`, `{"type":"response.incomplete"}`} {
		q := &qualityCall{}
		var data map[string]any
		require.NoError(t, json.Unmarshal([]byte(text), &data))
		q.observeJSON(data)
		require.True(t, q.incomplete)
	}
	q := &qualityCall{}
	var data map[string]any
	require.NoError(t, json.Unmarshal([]byte(`{"candidates":[{"content":{"parts":[{"thought":true,"text":"maybe 21"},{"text":"20"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":1}}`), &data))
	q.observeJSON(data)
	require.Equal(t, "20", q.visibleText.String())
	require.True(t, q.terminated)
	require.Equal(t, 1, q.usage.ReportedRequests)
	require.Zero(t, q.usage.ReasoningReportedRequests)
}

func TestQualityResponsesScoreOnlyTheCompletedAnswer(t *testing.T) {
	const commentary = `{"type":"message","phase":"commentary","content":[{"type":"output_text","text":"possibly 21"}]}`
	const final = `{"type":"message","phase":"final_answer","content":[{"type":"output_text","text":"20"}]}`
	const done = `{"type":"response.completed","response":{"status":"completed","output":[]}}`
	for _, tc := range []struct {
		name   string
		events []string
		answer string
		err    bool
	}{
		{"done_items_without_deltas", []string{`{"type":"response.output_item.done","output_index":0,"item":` + commentary + `}`, `{"type":"response.output_item.done","output_index":1,"item":` + final + `}`, done}, "20", false},
		{"authoritative_final", []string{`{"type":"response.output_text.delta","delta":"21"}`, `{"type":"response.completed","response":{"output":[{"type":"reasoning","content":[{"text":"21"}]},` + commentary + "," + final + `]}}`}, "20", false},
		{"indexed_deltas", []string{`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","phase":"commentary"}}`, `{"type":"response.output_text.delta","output_index":0,"delta":"21"}`, `{"type":"response.output_text.delta","output_index":1,"delta":"20"}`, done}, "20", false},
		{"tool_only", []string{`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call"}}`, done}, "", true},
		{"commentary_only", []string{`{"type":"response.completed","response":{"output":[` + commentary + `]}}`}, "", false},
		{"conflicting_status", []string{`{"type":"response.completed","response":{"status":"failed"}}`}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, up := newQualityFixture()
			defer s.Stop()
			stream := strings.Join(tc.events, "\n\ndata: ")
			up.rawStream = "data: " + strings.ReplaceAll(stream, `"type":"response.completed","response":{`, `"type":"response.completed","response":{"usage":{"input_tokens_details":{"cached_tokens":0}},`) + "\n\n"
			reply, err := s.tester.ExecuteQuality(context.Background(), 7, accountquality.Turn{Model: "alias", Prompt: "question", Effort: "none", ContextMode: "minimal"})
			require.Equal(t, tc.err, err != nil)
			require.Equal(t, tc.answer, reply.Text)
		})
	}
}

func TestQualityProtocolCompatibilityAndIdempotentSigning(t *testing.T) {
	q := &qualityCall{turn: accountquality.Turn{Prompt: "challenge", Instructions: "system instructions", Model: "claude-sonnet-4-6", Effort: "low"}, account: &Account{Platform: PlatformAnthropic}}
	req, _ := http.NewRequestWithContext(context.WithValue(context.Background(), qualityCallKey{}, q), "POST", "https://bedrock.example/model/claude/invoke", strings.NewReader(`{"anthropic_version":"bedrock-2023-05-31","model":"claude-sonnet-4-6","messages":[]}`))
	first, err := qualityPatchBeforeSigning(req)
	require.NoError(t, err)
	require.Contains(t, string(first), "challenge")
	require.Contains(t, string(first), `"type":"adaptive"`)
	second, err := qualityPatchBeforeSigning(req)
	require.NoError(t, err)
	require.Equal(t, string(first), string(second))
	gemini := map[string]any{}
	require.NoError(t, qualityGeminiConfig(gemini, "gemini-2.5-pro", "high"))
	require.Equal(t, 32768, gemini["generationConfig"].(map[string]any)["thinkingConfig"].(map[string]any)["thinkingBudget"])
	require.Error(t, qualityGeminiConfig(map[string]any{}, "gemini-3.1-pro", "ultra"))
	require.NoError(t, qualityAntigravityClaudeConfig(map[string]any{}, "claude-sonnet-4-6", "low"))
}

func TestQualityProviderCacheControls(t *testing.T) {
	for _, tc := range []struct{ platform, endpoint, body string }{
		{PlatformAnthropic, "https://example.test/v1/messages", `{"model":"claude-sonnet-4-6","system":[{"type":"text","text":"system","cache_control":{"type":"ephemeral"}}],"cache_control":{},"messages":[]}`},
		{PlatformAntigravity, "https://example.test/v1internal:streamGenerateContent", `{"model":"gemini-2.5-pro","request":{"contents":[],"cachedContent":"old-cache","sessionId":"-111"}}`},
		{PlatformOpenAI, "https://api.openai.com/v1/responses", `{"model":"gpt-5.6","prompt_cache_retention":"24h"}`},
	} {
		req, err := http.NewRequest("POST", tc.endpoint, strings.NewReader(tc.body))
		require.NoError(t, err)
		call := qualityCall{turn: accountquality.Turn{Prompt: "question", Effort: "none", ContextMode: "minimal"}, account: &Account{Platform: tc.platform, Type: AccountTypeOAuth}}
		require.NoError(t, call.patch(req))
		patched, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		for _, stale := range []string{"cache_control", "old-cache", "-111", "prompt_cache_retention"} {
			require.NotContains(t, string(patched), stale)
		}
		if tc.platform == PlatformOpenAI {
			require.Contains(t, string(patched), `"prompt_cache_options":{"mode":"explicit"}`)
		}
	}
	call := &qualityCall{}
	resp := &http.Response{StatusCode: 401, Header: http.Header{"X-Cache": {"HIT"}}, Body: http.NoBody}
	require.Error(t, call.observeHTTP(resp), "a cached error must be rejected before native account handling")
}

func TestQualitySIWCUsesOnlyBoundToken(t *testing.T) {
	s, _, up := newQualityFixture()
	defer s.Stop()
	account := s.accounts.(*qualityAccountsStub).account
	account.Type = AccountTypeOAuth
	account.Credentials = map[string]any{"access_token": "outer-never-use", "siwc": map[string]any{"access_token": "nested-token", "refresh_token": "nested-refresh", "client_id": "issued-client"}}
	reply, err := s.tester.ExecuteQuality(context.Background(), account.ID, accountquality.Turn{Prompt: "Reply with OK.", Model: "gpt-5.4", Effort: "none", ContextMode: "minimal", SIWC: true})
	require.NoError(t, err)
	require.NotEmpty(t, reply.Text)
	require.Equal(t, "Bearer nested-token", up.auth)
	require.Equal(t, "api.openai.com", up.host)
	require.NotContains(t, up.bodies[0], "outer-never-use")
	delete(account.Credentials, "siwc")
	_, err = s.tester.ExecuteQuality(context.Background(), account.ID, accountquality.Turn{SIWC: true})
	var diagnostic *accountquality.UpstreamError
	require.True(t, errors.As(err, &diagnostic))
	require.Equal(t, "unsupported_test", diagnostic.Code)
}

func TestQualityPauseGateSurvivesSchedulingAndIdentityRefresh(t *testing.T) {
	a := &Account{Status: StatusActive, Schedulable: true, Credentials: map[string]any{"access_token": "old", "email": "a@example.test"}, Extra: map[string]any{}}
	a.Credentials["access_token"] = "e30." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"stable-user","exp":1}`)) + ".signature"
	before := QualityAccountIdentity(a, "model")
	a.Credentials["access_token"] = "e30." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"stable-user","exp":2}`)) + ".signature"
	require.Equal(t, before, QualityAccountIdentity(a, "model"))
	a.Extra[AccountQualityPauseKey] = map[string]any{"paused": true, "time": time.Now()}
	require.False(t, a.IsSchedulable())
	require.NotEqual(t, before, QualityAccountIdentity(a, "model"))
}

func TestQualityDiagnosticRedactsNestedCredentials(t *testing.T) {
	credentials := map[string]any{"api_key": "secret-api-key", "header_overrides": map[string]any{"Authorization": "Bearer override-secret", "Cookie": "session-private"}, "siwc": map[string]any{"access_token": "nested-secret"}}
	message := redactQualityError("secret-api-key Bearer override-secret session-private nested-secret", credentials)
	for _, secret := range []string{"secret-api-key", "override-secret", "session-private", "nested-secret"} {
		require.NotContains(t, message, secret)
	}
}

type overviewRepoStub struct{ AccountQualityRepository }

func (overviewRepoStub) Overview(_ context.Context, after int64, limit int) ([]QualityOverviewRow, error) {
	rows := []QualityOverviewRow{}
	for i := after + 1; i <= 251 && len(rows) < limit; i++ {
		rows = append(rows, QualityOverviewRow{ID: i})
	}
	return rows, nil
}
func TestQualityOverviewCursor(t *testing.T) {
	s := NewAccountQualityService(overviewRepoStub{}, nil, nil, nil)
	defer s.Stop()
	rows, next, err := s.Overview(context.Background(), 0)
	require.NoError(t, err)
	require.Len(t, rows, 250)
	require.Equal(t, int64(250), next)
	rows, next, err = s.Overview(context.Background(), next)
	require.NoError(t, err)
	require.Equal(t, []QualityOverviewRow{{ID: 251}}, rows)
	require.Zero(t, next)
}
