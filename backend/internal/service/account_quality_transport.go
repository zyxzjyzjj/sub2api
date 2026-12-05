package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Wei-Shaw/sub2api/internal/pkg/accountquality"
	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type qualityCallKey struct{}
type qualityPatchedKey struct{}

// Each call owns its observer. Concurrent fingerprint challenges never mutate a
// shared AccountTestService or replace a transport used by production requests.
type qualityCall struct {
	turn                          accountquality.Turn
	account                       *Account
	mu                            sync.Mutex
	text                          strings.Builder
	visibleText                   strings.Builder
	visibleProtocol               bool
	finalText                     string
	responses                     qualityResponseOutput
	usage                         accountquality.Usage
	patched, complete, incomplete bool
	terminated                    bool
	inputUsage, outputUsage       bool
	cacheUsageReported, cacheHit  bool
	err                           error
	status                        int
	code, message                 string
}

func qualityCallFrom(ctx context.Context) *qualityCall {
	call, _ := ctx.Value(qualityCallKey{}).(*qualityCall)
	return call
}

func (s *AccountTestService) ExecuteQuality(ctx context.Context, accountID int64, turn accountquality.Turn) (accountquality.Reply, error) {
	account, err := s.accountRepo.GetByID(ctx, accountID)
	if err != nil {
		return accountquality.Reply{}, err
	}
	if account.IsSyntheticUITest() || account.IsTypeSafe() {
		return accountquality.Reply{}, qualityUnsupported("This account does not expose a real text-generation endpoint")
	}
	mappedModel := strings.ToLower(account.GetMappedModel(turn.Model))
	if isOpenAIImageModel(mappedModel) || isImageGenerationModel(mappedModel) || isGrokVideoGenerationModel(mappedModel) || isGrokImageGenerationModel(mappedModel) || strings.Contains(mappedModel, "embedding") || strings.Contains(mappedModel, "-tts") || strings.Contains(mappedModel, "-audio") || strings.Contains(mappedModel, "-voice") || strings.Contains(mappedModel, "-realtime") {
		return accountquality.Reply{}, qualityUnsupported("Quality benchmarks require a text-generation model")
	}
	credentialAccount := account
	if account.IsCredentialShadow() {
		credentialAccount, err = resolveCredentialAccount(ctx, s.accountRepo, account)
		if err != nil {
			return accountquality.Reply{}, err
		}
	}
	if turn.ContextMode == "codex" && (!credentialAccount.IsOpenAI() || !credentialAccount.IsOAuth()) {
		return accountquality.Reply{}, qualityUnsupported("Full Codex context requires an OpenAI OAuth account")
	}
	if turn.SIWC {
		if !credentialAccount.IsOpenAI() || !credentialAccount.IsOAuth() || credentialAccount.IsOpenAIAgentIdentity() {
			return accountquality.Reply{}, qualityUnsupported("SIWC requires a bound OpenAI OAuth account")
		}
		metadata, _ := credentialAccount.Credentials["siwc"].(map[string]any)
		if qualityString(metadata["access_token"]) == "" || qualityString(metadata["refresh_token"]) == "" || qualityString(metadata["client_id"]) == "" {
			return accountquality.Reply{}, qualityUnsupported("SIWC credentials are not bound; import the authorized siwc credential bundle first")
		}
	}
	call := &qualityCall{turn: turn, account: credentialAccount}
	ctx = context.WithValue(ctx, qualityCallKey{}, call)
	probe := NewAccountTestService(s.accountRepo, s.geminiTokenProvider, s.claudeTokenProvider, s.grokTokenProvider, s.antigravityGatewayService, &qualityHTTPUpstream{HTTPUpstream: s.httpUpstream}, s.cfg, s.tlsFPProfileService)
	probe.settingService, probe.pluginManager, probe.openaiGatewayService = s.settingService, s.pluginManager, s.openaiGatewayService
	probe.agentIdentityWS = s.agentIdentityWS
	probe.qualityParent = s
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/internal/account-quality", nil).WithContext(ctx)
	c.Set(accountTestBackgroundKey, true)
	if turn.SIWC {
		err = probe.executeSIWCProbe(c, account, turn)
	} else {
		err = probe.TestAccountConnection(c, accountID, turn.Model, turn.Prompt, AccountTestModeDefault)
	}
	call.mu.Lock()
	defer call.mu.Unlock()
	text := call.text.String()
	if call.finalText != "" {
		text = call.finalText
	}
	if call.visibleProtocol {
		text = call.visibleText.String()
	}
	if call.responses.active {
		text = call.responses.answer()
	}
	reply := accountquality.Reply{Text: text, Usage: call.usage}
	if ctx.Err() != nil {
		return reply, ctx.Err()
	}
	if call.err != nil {
		return reply, call.err
	}
	if call.cacheHit {
		return accountquality.Reply{Usage: call.usage}, &accountquality.UpstreamError{Code: "quality_cache_hit", Message: "上游报告缓存命中，本次检测不参与判分"}
	}
	if !call.patched {
		return reply, qualityUnsupported("This provider's probe did not execute the evaluation payload; no verdict was made")
	}
	if err != nil || call.status >= 400 || call.incomplete || !call.complete || !call.terminated {
		message := call.message
		if message == "" && err != nil {
			message = err.Error()
		}
		if message == "" {
			message = "Model response was incomplete"
		}
		message = redactQualityError(message, credentialAccount.Credentials)
		if account.Proxy != nil {
			message = redactQualityError(message, map[string]any{"password": account.Proxy.Password, "username": account.Proxy.Username})
		}
		return reply, &accountquality.UpstreamError{Status: call.status, Code: call.code, Message: message, Retryable: call.status == 408 || call.status >= 500}
	}
	if !call.cacheUsageReported {
		return accountquality.Reply{Usage: call.usage}, &accountquality.UpstreamError{Code: "quality_cache_unverified", Message: "上游未提供有效的缓存读取量，本次检测不参与判分"}
	}
	return reply, nil
}

func (s *AccountTestService) executeSIWCProbe(c *gin.Context, account *Account, turn accountquality.Turn) error {
	// SIWC has an independent credential partition. Its health and token expiry
	// must never refresh, mark erroneous or cool down the outer OAuth account.
	body, err := json.Marshal(map[string]any{"model": account.GetMappedModel(turn.Model)})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, "https://api.openai.com/v1/responses", bytes.NewReader(body))
	if err != nil {
		return err
	}
	proxy := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxy = account.Proxy.URL()
	}
	resp, err := s.httpUpstream.DoWithTLS(req, proxy, account.ID, account.Concurrency, s.tlsFPProfileService.ResolveTLSProfile(account))
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, err = io.Copy(io.Discard, resp.Body)
		return err
	}
	return s.processOpenAIStream(c, resp.Body)
}

func (s *AccountTestService) agentIdentityMutex() *sync.Mutex {
	if s.qualityParent != nil {
		return &s.qualityParent.agentIdentityTaskMu
	}
	return &s.agentIdentityTaskMu
}

func qualityUnsupported(message string) error {
	return &accountquality.UpstreamError{Code: "unsupported_test", Message: message}
}
func qualityString(v any) string { s, _ := v.(string); return strings.TrimSpace(s) }

type qualityHTTPUpstream struct{ HTTPUpstream }

func (q *qualityHTTPUpstream) Do(req *http.Request, proxy string, id int64, concurrency int) (*http.Response, error) {
	call := qualityCallFrom(req.Context())
	if call != nil {
		if err := call.patch(req); err != nil {
			return nil, err
		}
	}
	response, err := q.HTTPUpstream.Do(req, proxy, id, concurrency)
	if response != nil && call != nil {
		if cacheErr := call.observeHTTP(response); cacheErr != nil {
			return nil, cacheErr
		}
	}
	return response, err
}
func (q *qualityHTTPUpstream) DoWithTLS(req *http.Request, proxy string, id int64, concurrency int, profile *tlsfingerprint.Profile) (*http.Response, error) {
	call := qualityCallFrom(req.Context())
	if call != nil {
		if err := call.patch(req); err != nil {
			return nil, err
		}
	}
	response, err := q.HTTPUpstream.DoWithTLS(req, proxy, id, concurrency, profile)
	if response != nil && call != nil {
		if cacheErr := call.observeHTTP(response); cacheErr != nil {
			return nil, cacheErr
		}
	}
	return response, err
}

func (q *qualityCall) patch(req *http.Request) (err error) {
	defer func() {
		if err != nil {
			q.mu.Lock()
			q.err = err
			q.mu.Unlock()
		}
	}()
	if done, _ := req.Context().Value(qualityPatchedKey{}).(bool); done {
		return nil
	}
	if req.Body == nil {
		return qualityUnsupported("Evaluation transport has no JSON body")
	}
	raw, err := io.ReadAll(io.LimitReader(req.Body, accountquality.MaxOutputBytes+1))
	_ = req.Body.Close()
	if err != nil {
		return err
	}
	if len(raw) > accountquality.MaxOutputBytes {
		return errors.New("evaluation request exceeds limit")
	}
	var payload map[string]any
	if json.Unmarshal(raw, &payload) != nil {
		return qualityUnsupported("Evaluation transport is not JSON")
	}
	prompt := q.turn.Prompt
	path := strings.ToLower(req.URL.Path)
	requestID := uuid.New()
	// Account header overrides can include both spellings of Codex session headers.
	// Remove continuation state before installing this turn's own headers.
	for key := range req.Header {
		switch strings.ReplaceAll(strings.ToLower(key), "_", "-") {
		case "session-id", "thread-id", "conversation-id", "x-codex-window-id", "x-codex-turn-metadata", "x-codex-turn-state", "x-client-request-id", "previous-response-id", "x-previous-response-id", "idempotency-key", "if-none-match", "if-modified-since":
			delete(req.Header, key)
		}
	}
	for _, key := range []string{"conversation", "previous_response_id", "prompt_cache_key", "prompt_cache_retention", "prompt_cache_options", "client_metadata", "cache_control"} {
		delete(payload, key)
	}
	if q.turn.SIWC {
		metadata, _ := q.account.Credentials["siwc"].(map[string]any)
		req.URL, _ = url.Parse("https://api.openai.com/v1/responses")
		req.Host = "api.openai.com"
		req.Header = http.Header{"Authorization": {"Bearer " + qualityString(metadata["access_token"])}, "Content-Type": {"application/json"}, "Accept": {"text/event-stream"}, "User-Agent": {"sub2api-account-quality/1.0"}}
		payload = map[string]any{"model": payload["model"], "store": false, "stream": true, "input": []map[string]string{{"role": "user", "content": q.turn.Prompt}}}
	} else {
		switch {
		case strings.Contains(path, "chat/completions"):
			messages := []map[string]string{}
			if q.turn.Instructions != "" {
				messages = append(messages, map[string]string{"role": "system", "content": q.turn.Instructions})
			}
			payload["messages"] = append(messages, map[string]string{"role": "user", "content": prompt})
			if strings.EqualFold(req.URL.Hostname(), "api.openai.com") {
				payload["prompt_cache_key"] = requestID.String()
			}
			delete(payload, "temperature")
			delete(payload, "reasoning_effort")
			if q.turn.Effort != "none" {
				payload["reasoning_effort"] = q.turn.Effort
			}
			payload["stream_options"] = map[string]bool{"include_usage": true}
		case strings.HasSuffix(path, "/responses"):
			full := q.turn.ContextMode == "codex" || (q.turn.ContextMode == "auto" && q.account.IsOpenAI() && q.account.IsOAuth())
			if full {
				turn := q.turn
				turn.Model = qualityString(payload["model"])
				body, headers := accountquality.BuildCodexTurn(strconv.FormatInt(q.account.ID, 10), turn)
				data, e := json.Marshal(body)
				if e != nil {
					return e
				}
				payload = nil // Discard instructions from the generic connection probe.
				if e = json.Unmarshal(data, &payload); e != nil {
					return e
				}
				for key, values := range headers {
					if strings.EqualFold(key, "User-Agent") || strings.EqualFold(key, "Originator") {
						continue
					}
					req.Header[key] = values
				}
			} else {
				payload["store"] = false
				payload["input"] = []map[string]string{{"role": "user", "content": prompt}}
				delete(payload, "instructions")
				if q.turn.Instructions != "" {
					payload["instructions"] = q.turn.Instructions
				}
				delete(payload, "reasoning")
				if q.turn.Effort != "none" {
					payload["reasoning"] = map[string]string{"effort": q.turn.Effort}
				}
			}
		case strings.Contains(path, "generatecontent"):
			body := payload
			if nested, ok := payload["request"].(map[string]any); ok {
				body = nested
			}
			delete(body, "cachedContent")
			delete(body, "cached_content")
			if _, ok := body["sessionId"]; ok {
				body["sessionId"] = strconv.FormatInt(-int64(binary.BigEndian.Uint64(requestID[:8])>>1), 10)
			}
			body["contents"] = []any{map[string]any{"role": "user", "parts": []any{map[string]string{"text": prompt}}}}
			if q.account.Platform != PlatformAntigravity {
				delete(body, "systemInstruction")
			}
			if q.turn.Instructions != "" {
				system, _ := body["systemInstruction"].(map[string]any)
				if system == nil {
					system = map[string]any{}
				}
				parts, _ := system["parts"].([]any)
				system["parts"] = append(parts, map[string]string{"text": q.turn.Instructions})
				body["systemInstruction"] = system
			}
			delete(body, "tools")
			model := qualityString(payload["model"])
			if model == "" {
				_, modelPath, found := strings.Cut(req.URL.Path, "models/")
				if found {
					model, _, _ = strings.Cut(modelPath, ":")
				} else {
					model = q.account.GetMappedModel(q.turn.Model)
				}
			}
			var configErr error
			if q.account.Platform == PlatformAntigravity && strings.Contains(strings.ToLower(model), "claude") {
				configErr = qualityAntigravityClaudeConfig(body, model, q.turn.Effort)
			} else {
				configErr = qualityGeminiConfig(body, model, q.turn.Effort)
			}
			if configErr != nil {
				return configErr
			}
		case strings.Contains(path, "messages") || strings.Contains(path, "invoke") || strings.Contains(path, "rawpredict"):
			payload["messages"] = []map[string]any{{"role": "user", "content": []map[string]string{{"type": "text", "text": prompt}}}}
			if !q.account.IsOAuth() {
				delete(payload, "system")
			}
			if system, ok := payload["system"].([]any); ok {
				for _, item := range system {
					if block, ok := item.(map[string]any); ok {
						delete(block, "cache_control")
					}
				}
			}
			if q.turn.Instructions != "" {
				parts, _ := payload["system"].([]any)
				payload["system"] = append(parts, map[string]string{"type": "text", "text": q.turn.Instructions})
			}
			delete(payload, "tools")
			delete(payload, "thinking")
			delete(payload, "output_config")
			model := qualityString(payload["model"])
			if model == "" {
				model = q.account.GetMappedModel(q.turn.Model)
			}
			if err := qualityClaudeConfig(payload, model, q.turn.Effort); err != nil {
				return err
			}
		default:
			return qualityUnsupported("No compatible text-evaluation protocol for this endpoint")
		}
	}
	req.Header.Set("Cache-Control", "no-cache, no-store")
	req.Header.Set("Pragma", "no-cache")
	if req.Header.Get("X-Client-Request-Id") == "" {
		req.Header.Set("X-Client-Request-Id", requestID.String())
	}
	if strings.HasSuffix(path, "/responses") || q.turn.SIWC {
		if q.account.IsOpenAI() && (q.account.IsOAuth() || strings.EqualFold(req.URL.Hostname(), "api.openai.com")) {
			if _, full := payload["prompt_cache_key"]; !full {
				payload["prompt_cache_key"] = requestID.String()
			}
			if !q.turn.SIWC && q.account.IsOAuth() && req.Header.Get("Session-Id") == "" {
				req.Header.Set("Session-Id", requestID.String())
				req.Header.Set("Thread-Id", requestID.String())
			}
			if strings.EqualFold(req.URL.Hostname(), "api.openai.com") && qualityExplicitCacheModel(qualityString(payload["model"])) {
				payload["prompt_cache_options"] = map[string]string{"mode": "explicit"}
			}
		}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req.Body = io.NopCloser(bytes.NewReader(data))
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }
	req.ContentLength = int64(len(data))
	*req = *req.WithContext(context.WithValue(req.Context(), qualityPatchedKey{}, true))
	q.mu.Lock()
	q.patched = true
	q.mu.Unlock()
	return nil
}

func (q *qualityCall) event(event TestEvent) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if event.Type == "content" && !q.responses.active && !q.visibleProtocol {
		if q.text.Len()+len(event.Text) > accountquality.MaxOutputBytes {
			q.err = errors.New("model output exceeds 8 MiB")
			return
		}
		_, _ = q.text.WriteString(event.Text)
	}
	if event.Type == "test_complete" {
		q.complete = event.Success
	}
	if event.Type == "error" && q.message == "" {
		q.message = event.Error
	}
}

func (q *qualityCall) observeHTTP(response *http.Response) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.status = response.StatusCode
	// Native authentication and endpoint recovery can issue a second HTTP request.
	// Evidence about the previous response cannot verify this response.
	q.cacheUsageReported, q.cacheHit = false, false
	age, _ := strconv.ParseInt(response.Header.Get("Age"), 10, 64)
	if age > 0 || strings.Contains(strings.ToUpper(response.Header.Get("X-Cache")), "HIT") || strings.EqualFold(response.Header.Get("CF-Cache-Status"), "HIT") {
		if response.Body != nil {
			_ = response.Body.Close()
		}
		q.err = &accountquality.UpstreamError{Code: "quality_cache_hit", Message: "代理返回了缓存的响应，本次检测不参与判分"}
		return q.err
	}
	if response.Body != nil {
		response.Body = &qualityBody{ReadCloser: response.Body, call: q, jsonBody: !strings.Contains(response.Header.Get("Content-Type"), "event-stream")}
	}
	return nil
}

type qualityBody struct {
	io.ReadCloser
	call     *qualityCall
	pending  []byte
	total    int
	jsonBody bool
	finished bool
}

func (b *qualityBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.total += n
		if b.total > 32<<20 {
			return 0, errors.New("upstream evaluation stream exceeds 32 MiB")
		}
		b.pending = append(b.pending, p[:n]...)
		if prefix := bytes.TrimSpace(b.pending); b.jsonBody && (bytes.HasPrefix(prefix, []byte("data:")) || bytes.HasPrefix(prefix, []byte("event:"))) {
			b.jsonBody = false
		}
		if !b.jsonBody {
			for {
				line, rest, found := bytes.Cut(b.pending, []byte("\n"))
				if !found {
					break
				}
				b.parse(line)
				b.pending = rest
			}
		}
		if len(b.pending) > accountquality.MaxOutputBytes {
			return 0, errors.New("upstream evaluation event exceeds 8 MiB")
		}
	}
	if err == io.EOF && !b.finished {
		b.parse(b.pending)
		b.finished = true
	}
	return n, err
}
func (b *qualityBody) Close() error {
	if !b.finished && len(b.pending) > 0 {
		b.parse(b.pending)
		b.finished = true
	}
	return b.ReadCloser.Close()
}
func (b *qualityBody) parse(line []byte) {
	line = bytes.TrimSpace(line)
	if data, ok := bytes.CutPrefix(line, []byte("data:")); ok {
		line = bytes.TrimSpace(data)
	}
	var data map[string]any
	if json.Unmarshal(line, &data) != nil {
		return
	}
	b.call.mu.Lock()
	defer b.call.mu.Unlock()
	b.call.observeJSON(data)
}

func (q *qualityCall) observeJSON(data map[string]any) {
	if err := q.responses.observe(data); err != nil {
		q.err = err
	}
	if nested, ok := data["response"].(map[string]any); ok {
		kind := qualityString(data["type"])
		// Responses lifecycle snapshots may contain placeholder zero usage.
		if kind != "response.created" && kind != "response.in_progress" {
			q.observeJSON(nested)
		}
	}
	if nested, ok := data["message"].(map[string]any); ok {
		q.observeJSON(nested)
	}
	if delta, ok := data["delta"].(map[string]any); ok && qualityString(delta["stop_reason"]) != "" {
		q.observeJSON(delta)
	}
	if usage, ok := data["usage"].(map[string]any); ok {
		q.observeCacheReads(usage, "cache_read_input_tokens", "prompt_cache_hit_tokens", "cached_tokens")
		for _, key := range []string{"input_tokens_details", "prompt_tokens_details"} {
			details, _ := usage[key].(map[string]any)
			q.observeCacheReads(details, "cached_tokens")
		}
		_, input := usage["input_tokens"]
		_, prompt := usage["prompt_tokens"]
		_, output := usage["output_tokens"]
		_, completion := usage["completion_tokens"]
		if input || prompt {
			q.inputUsage = true
		}
		if output || completion {
			q.outputUsage = true
		}
		if q.inputUsage && q.outputUsage {
			q.usage.ReportedRequests = 1
		}
		q.usage.InputTokens = qualityMax(q.usage.InputTokens, qualityNumber(usage["input_tokens"]), qualityNumber(usage["prompt_tokens"]))
		q.usage.OutputTokens = qualityMax(q.usage.OutputTokens, qualityNumber(usage["output_tokens"]), qualityNumber(usage["completion_tokens"]))
		for _, key := range []string{"output_tokens_details", "completion_tokens_details"} {
			if details, ok := usage[key].(map[string]any); ok {
				if _, found := details["reasoning_tokens"]; found {
					q.usage.ReasoningReportedRequests = 1
				}
				q.usage.ReasoningTokens = qualityMax(q.usage.ReasoningTokens, qualityNumber(details["reasoning_tokens"]))
			}
		}
	}
	if usage, ok := data["usageMetadata"].(map[string]any); ok {
		q.observeCacheReads(usage, "cachedContentTokenCount")
		_, input := usage["promptTokenCount"]
		_, output := usage["candidatesTokenCount"]
		if input && output {
			q.usage.ReportedRequests = 1
		}
		if _, found := usage["thoughtsTokenCount"]; found {
			q.usage.ReasoningReportedRequests = 1
		}
		q.usage.InputTokens = qualityMax(q.usage.InputTokens, qualityNumber(usage["promptTokenCount"]))
		q.usage.OutputTokens = qualityMax(q.usage.OutputTokens, qualityNumber(usage["candidatesTokenCount"]))
		q.usage.ReasoningTokens = qualityMax(q.usage.ReasoningTokens, qualityNumber(usage["thoughtsTokenCount"]))
	}
	if problem, ok := data["error"].(map[string]any); ok {
		q.code = qualityString(problem["code"])
		q.message = qualityString(problem["message"])
	}
	if q.status >= 400 {
		if code := qualityString(data["code"]); code != "" {
			q.code = code
		}
		if message := qualityString(data["message"]); message != "" {
			q.message = message
		}
	}
	kind, status, stop := qualityString(data["type"]), qualityString(data["status"]), qualityString(data["stop_reason"])
	if kind == "response.completed" || kind == "response.done" || status == "completed" || kind == "message_stop" || stop == "end_turn" || stop == "stop_sequence" {
		q.terminated = true
	}
	if (q.responses.active && (q.responses.unusable || data["error"] != nil)) || kind == "response.incomplete" || kind == "response.failed" || status == "incomplete" || status == "failed" || stop == "max_tokens" || stop == "tool_use" || stop == "refusal" || stop == "pause_turn" {
		q.incomplete = true
	}
	if choices, ok := data["choices"].([]any); ok {
		for _, item := range choices {
			if choice, ok := item.(map[string]any); ok {
				if message, ok := choice["message"].(map[string]any); ok {
					if text := qualityString(message["content"]); text != "" {
						q.finalText = text
					}
				}
				finish := qualityString(choice["finish_reason"])
				if finish == "stop" {
					q.terminated = true
				}
				if finish != "" && finish != "stop" {
					q.incomplete = true
				}
			}
		}
	}
	if candidates, ok := data["candidates"].([]any); ok {
		q.visibleProtocol = true
		for _, raw := range candidates {
			candidate, _ := raw.(map[string]any)
			content, _ := candidate["content"].(map[string]any)
			parts, _ := content["parts"].([]any)
			for _, rawPart := range parts {
				part, _ := rawPart.(map[string]any)
				if part["functionCall"] != nil {
					q.incomplete = true
				}
				thought, _ := part["thought"].(bool)
				if !thought {
					value, _ := part["text"].(string)
					q.appendVisible(value)
				}
			}
			finish := qualityString(candidate["finishReason"])
			if finish == "STOP" {
				q.terminated = true
			} else if finish != "" {
				q.incomplete = true
			}
		}
	}
	if kind == "message" {
		if content, ok := data["content"].([]any); ok {
			var text strings.Builder
			for _, raw := range content {
				part, _ := raw.(map[string]any)
				if qualityString(part["type"]) == "text" {
					value, _ := part["text"].(string)
					if text.Len()+len(value) <= accountquality.MaxOutputBytes {
						_, _ = text.WriteString(value)
					} else {
						q.err = errors.New("model output exceeds 8 MiB")
					}
				}
			}
			if text.Len() > 0 {
				q.finalText = text.String()
			}
		}
	}
}

func (q *qualityCall) appendVisible(text string) {
	if q.visibleText.Len()+len(text) > accountquality.MaxOutputBytes {
		q.err = errors.New("model output exceeds 8 MiB")
		return
	}
	_, _ = q.visibleText.WriteString(text)
}

// Follow the same model-family compatibility rules as native production calls.
// Unsupported effort choices are explicit diagnostic errors, never silent no-ops.
func qualityGeminiConfig(body map[string]any, model, effort string) error {
	config, _ := body["generationConfig"].(map[string]any)
	if config == nil {
		config = map[string]any{}
		body["generationConfig"] = config
	}
	config["maxOutputTokens"] = 32768
	delete(config, "thinkingConfig")
	if effort == "none" {
		return nil
	}
	if !slices.Contains([]string{"minimal", "low", "medium", "high"}, effort) {
		return qualityUnsupported("Gemini supports minimal, low, medium or high effort")
	}
	if geminiModelNameCarriesThinkingTier(model) {
		return qualityUnsupported("This Gemini model fixes reasoning in its name; select default effort")
	}
	intent := claudeThinkingIntent{tier: effort}
	switch geminiThinkingParamForModel(model) {
	case geminiThinkingParamLevel:
		config["thinkingConfig"] = map[string]any{"thinkingLevel": geminiThinkingLevelFor(model, intent)}
	case geminiThinkingParamBudget:
		budget, _ := geminiThinkingBudgetFor(model, intent)
		config["thinkingConfig"] = map[string]any{"thinkingBudget": budget}
	default:
		return qualityUnsupported("This Gemini model has no configurable reasoning; select default effort")
	}
	return nil
}

func qualityClaudeConfig(payload map[string]any, model, effort string) error {
	payload["max_tokens"] = 16384
	if effort == "none" {
		return nil
	}
	if levels := claude.EffortLevelsForModel(model); len(levels) > 0 {
		if !slices.Contains(levels, effort) {
			return qualityUnsupported("Reasoning effort is unsupported for this Claude model")
		}
		if strings.Contains(model, "opus-4-5") {
			payload["thinking"] = map[string]any{"type": "enabled", "budget_tokens": 8192}
		} else {
			payload["thinking"] = map[string]string{"type": "adaptive"}
		}
		payload["output_config"] = map[string]string{"effort": effort}
		return nil
	}
	name := strings.ToLower(model)
	if !strings.Contains(name, "claude-3-7") && !strings.Contains(name, "claude-sonnet-4") && !strings.Contains(name, "claude-opus-4") {
		return qualityUnsupported("This Claude model has no configurable reasoning; select default effort")
	}
	budgets := map[string]int{"minimal": 1024, "low": 2048, "medium": 4096, "high": 8192}
	budget, ok := budgets[effort]
	if !ok {
		return qualityUnsupported("This Claude model supports minimal, low, medium or high effort")
	}
	payload["thinking"] = map[string]any{"type": "enabled", "budget_tokens": budget}
	delete(payload, "temperature")
	return nil
}

func qualityAntigravityClaudeConfig(body map[string]any, model, effort string) error {
	// Reuse the native Claude-to-Gemini transformer, including adaptive thinking
	// budgets, instead of treating an Antigravity Claude model as a Gemini model.
	payload := map[string]any{"model": model, "messages": []map[string]string{{"role": "user", "content": "configuration"}}}
	if err := qualityClaudeConfig(payload, model, effort); err != nil {
		return err
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	var request antigravity.ClaudeRequest
	if err = json.Unmarshal(data, &request); err != nil {
		return err
	}
	converted, err := antigravity.TransformClaudeToGemini(&request, "", model)
	if err != nil {
		return err
	}
	var wrapper struct {
		Request struct {
			GenerationConfig map[string]any `json:"generationConfig"`
		} `json:"request"`
	}
	if err = json.Unmarshal(converted, &wrapper); err != nil {
		return err
	}
	if wrapper.Request.GenerationConfig == nil {
		return qualityUnsupported("Antigravity did not expose a compatible reasoning configuration")
	}
	body["generationConfig"] = wrapper.Request.GenerationConfig
	return nil
}

func qualityNumber(v any) int64 {
	number, _ := v.(float64)
	if number < 0 {
		return 0
	}
	return int64(number)
}

// The public Responses API supports explicit-only caching starting with GPT-5.6.
// Custom endpoints and the Codex OAuth endpoint may reject this option.
func qualityExplicitCacheModel(model string) bool {
	version, _, _ := strings.Cut(strings.TrimPrefix(model, "gpt-"), "-")
	if !strings.HasPrefix(model, "gpt-") {
		return false
	}
	majorText, minorText, _ := strings.Cut(version, ".")
	major, majorErr := strconv.Atoi(majorText)
	minor, minorErr := strconv.Atoi(minorText)
	return majorErr == nil && (major >= 6 || (major == 5 && minorErr == nil && minor >= 6))
}

func (q *qualityCall) observeCacheReads(usage map[string]any, fields ...string) {
	for _, field := range fields {
		count, ok := usage[field].(float64)
		if ok && count >= 0 && math.Trunc(count) == count {
			q.cacheUsageReported = true
			q.cacheHit = q.cacheHit || count > 0
		}
	}
}
func redactQualityError(message string, credentials map[string]any) string {
	for key, value := range credentials {
		if nested, ok := value.(map[string]any); ok {
			message = redactQualityError(message, nested)
			continue
		}
		name := strings.ToLower(key)
		if strings.Contains(name, "token") || strings.Contains(name, "api_key") || strings.Contains(name, "secret") || strings.Contains(name, "password") || strings.Contains(name, "authorization") || strings.Contains(name, "cookie") || strings.Contains(name, "private_key") {
			if value, ok := value.(string); ok && len(value) >= 6 {
				message = strings.ReplaceAll(message, value, "[redacted]")
			}
		}
	}
	if len(message) > 1000 {
		message = message[:1000]
	}
	return message
}

func qualityPatchBeforeSigning(req *http.Request) ([]byte, error) {
	call := qualityCallFrom(req.Context())
	if call == nil {
		return nil, nil
	}
	if err := call.patch(req); err != nil {
		return nil, err
	}
	copyBody, err := req.GetBody()
	if err != nil {
		return nil, err
	}
	defer func() { _ = copyBody.Close() }()
	return io.ReadAll(copyBody)
}

var _ HTTPUpstream = (*qualityHTTPUpstream)(nil)

func qualityMax(values ...int64) int64 {
	var result int64
	for _, value := range values {
		if value > result {
			result = value
		}
	}
	return result
}
