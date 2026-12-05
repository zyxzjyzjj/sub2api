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

func (r *qualityAccountsStub) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}
func (r *qualityAccountsStub) UpdateExtra(context.Context, int64, map[string]any) error { return nil }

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
	data := "data: {\"type\":\"response.output_text.delta\",\"delta\":" + strconvQuoteQuality(answer) + "}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":10,\"output_tokens\":2}}}\n\n"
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
			up.rawStream = "data: " + strings.Join(tc.events, "\n\ndata: ") + "\n\n"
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
