package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"
)

func validSmallModelProtocol(proto string) bool {
	switch proto {
	case smallModelProtoOpenAIChat, smallModelProtoOpenAIResponses, smallModelProtoAnthropicMessages:
		return true
	default:
		return false
	}
}

func normalizeSmallModelBaseURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("base_url is required")
	}
	if strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return "", errors.New("base_url contains invalid control characters")
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("base_url must be a valid http:// or https:// URL")
	}
	if u.User != nil {
		return "", errors.New("base_url must not embed credentials")
	}
	u.Fragment = ""
	u.RawQuery = ""
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String(), nil
}

func smallModelEndpointURL(baseURL, proto string) (string, error) {
	base, err := normalizeSmallModelBaseURL(baseURL)
	if err != nil {
		return "", err
	}
	switch proto {
	case smallModelProtoOpenAIChat:
		if strings.HasSuffix(base, "/chat/completions") {
			return base, nil
		}
		return base + "/chat/completions", nil
	case smallModelProtoOpenAIResponses:
		if strings.HasSuffix(base, "/responses") {
			return base, nil
		}
		return base + "/responses", nil
	case smallModelProtoAnthropicMessages:
		if strings.HasSuffix(base, "/messages") {
			return base, nil
		}
		return base + "/messages", nil
	default:
		return "", fmt.Errorf("unsupported small-model protocol %q", proto)
	}
}

func smallModelModelsURL(baseURL string) (string, error) {
	base, err := normalizeSmallModelBaseURL(baseURL)
	if err != nil {
		return "", err
	}
	for _, suffix := range []string{"/chat/completions", "/responses", "/messages"} {
		if trimmed, ok := strings.CutSuffix(base, suffix); ok {
			base = strings.TrimRight(trimmed, "/")
			break
		}
	}
	if strings.HasSuffix(base, "/models") {
		return base, nil
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	if u.Path == "" {
		return base + "/v1/models", nil
	}
	return base + "/models", nil
}

func scrubSecret(text, secret string) string {
	if secret == "" || text == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, "[REDACTED]")
}

func (sm *smallModelHost) callProtocol(ctx context.Context, proto, baseURL, apiKey, model, sysPrompt, userPrompt string, maxTokens int) (string, error) {
	endpoint, err := smallModelEndpointURL(baseURL, proto)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(model) == "" {
		return "", errors.New("模型名称不能为空")
	}
	if maxTokens <= 0 {
		maxTokens = 160
	}

	var payload any
	switch proto {
	case smallModelProtoOpenAIChat:
		payload = map[string]any{
			"model": model,
			"messages": []map[string]string{
				{"role": "system", "content": sysPrompt},
				{"role": "user", "content": userPrompt},
			},
			"temperature": 0,
			"max_tokens":  maxTokens,
		}
	case smallModelProtoOpenAIResponses:
		payload = map[string]any{
			"model":             model,
			"instructions":      sysPrompt,
			"input":             userPrompt,
			"temperature":       0,
			"max_output_tokens": maxTokens,
		}
	case smallModelProtoAnthropicMessages:
		payload = map[string]any{
			"model":       model,
			"system":      sysPrompt,
			"messages":    []map[string]string{{"role": "user", "content": userPrompt}},
			"temperature": 0,
			"max_tokens":  maxTokens,
		}
	default:
		return "", fmt.Errorf("不支持的协议类型 %q", proto)
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", errors.New(scrubSecret(err.Error(), apiKey))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if proto == smallModelProtoAnthropicMessages {
		req.Header.Set("anthropic-version", "2023-06-01")
		if apiKey != "" {
			req.Header.Set("x-api-key", apiKey)
		}
	} else if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := sm.httpClient.Do(req)
	if err != nil {
		return "", errors.New(scrubSecret(err.Error(), apiKey))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, smallModelMaxRespBytes))
	if err != nil {
		return "", errors.New(scrubSecret(err.Error(), apiKey))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(clip(scrubSecret(string(raw), apiKey), 240))
		if snippet == "" {
			return "", fmt.Errorf("上游返回 HTTP %d", resp.StatusCode)
		}
		return "", fmt.Errorf("上游返回 HTTP %d: %s", resp.StatusCode, snippet)
	}
	text, err := parseSmallModelReply(proto, raw)
	if err != nil {
		return "", errors.New(scrubSecret(err.Error(), apiKey))
	}
	return text, nil
}

func parseSmallModelReply(proto string, raw []byte) (string, error) {
	switch proto {
	case smallModelProtoOpenAIChat:
		var out struct {
			Choices []struct {
				Message struct {
					Content json.RawMessage `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return "", fmt.Errorf("解析 OpenAI Chat 响应失败: %v", err)
		}
		if len(out.Choices) == 0 {
			return "", errors.New("OpenAI Chat 响应缺少 choices")
		}
		var s string
		if json.Unmarshal(out.Choices[0].Message.Content, &s) == nil {
			return strings.TrimSpace(s), nil
		}
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(out.Choices[0].Message.Content, &parts) == nil {
			var b strings.Builder
			for _, part := range parts {
				if part.Text != "" {
					b.WriteString(part.Text)
				}
			}
			return strings.TrimSpace(b.String()), nil
		}
		return "", errors.New("OpenAI Chat 响应 content 格式不支持")

	case smallModelProtoOpenAIResponses:
		var out struct {
			OutputText string `json:"output_text"`
			Output     []struct {
				Type    string `json:"type"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"output"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return "", fmt.Errorf("解析 OpenAI Responses 响应失败: %v", err)
		}
		if strings.TrimSpace(out.OutputText) != "" {
			return strings.TrimSpace(out.OutputText), nil
		}
		var b strings.Builder
		for _, item := range out.Output {
			for _, c := range item.Content {
				if c.Text != "" {
					if b.Len() > 0 {
						b.WriteByte('\n')
					}
					b.WriteString(c.Text)
				}
			}
		}
		if b.Len() == 0 {
			return "", errors.New("OpenAI Responses 响应缺少输出文本")
		}
		return strings.TrimSpace(b.String()), nil

	case smallModelProtoAnthropicMessages:
		var out struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return "", fmt.Errorf("解析 Anthropic Messages 响应失败: %v", err)
		}
		var b strings.Builder
		for _, c := range out.Content {
			if c.Type == "text" && c.Text != "" {
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(c.Text)
			}
		}
		if b.Len() == 0 {
			return "", errors.New("Anthropic Messages 响应缺少 text 内容")
		}
		return strings.TrimSpace(b.String()), nil
	default:
		return "", fmt.Errorf("不支持的协议类型 %q", proto)
	}
}

func (sm *smallModelHost) fetchModels(ctx context.Context, spec SmallModelTestSpec) ([]string, error) {
	proto, baseURL, apiKey := strings.TrimSpace(spec.Protocol), strings.TrimSpace(spec.BaseURL), strings.TrimSpace(spec.APIKey)
	if spec.ProviderID != "" {
		if p, savedKey, ok := sm.providerWithSecret(spec.ProviderID); ok {
			if proto == "" {
				proto = p.Protocol
			}
			if baseURL == "" {
				baseURL = p.BaseURL
			}
			if apiKey == "" {
				apiKey = savedKey
			}
		}
	}
	if proto == "" {
		proto = smallModelProtoOpenAIChat
	}
	if !validSmallModelProtocol(proto) {
		return nil, fmt.Errorf("不支持的协议类型 %q", proto)
	}
	modelsURL, err := smallModelModelsURL(baseURL)
	if err != nil {
		return nil, err
	}
	fctx, cancel := context.WithTimeout(ctx, smallModelFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(fctx, http.MethodGet, modelsURL, nil)
	if err != nil {
		return nil, errors.New(scrubSecret(err.Error(), apiKey))
	}
	req.Header.Set("Accept", "application/json")
	if proto == smallModelProtoAnthropicMessages {
		req.Header.Set("anthropic-version", "2023-06-01")
		if apiKey != "" {
			req.Header.Set("x-api-key", apiKey)
		}
	} else if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := sm.httpClient.Do(req)
	if err != nil {
		return nil, errors.New(scrubSecret(err.Error(), apiKey))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, smallModelMaxRespBytes))
	if err != nil {
		return nil, errors.New(scrubSecret(err.Error(), apiKey))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(clip(scrubSecret(string(raw), apiKey), 240))
		return nil, fmt.Errorf("拉取模型列表失败（HTTP %d）: %s", resp.StatusCode, snippet)
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Models []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("解析模型列表失败: %v", err)
	}
	var ids []string
	for _, item := range payload.Data {
		if id := strings.TrimSpace(item.ID); id != "" {
			ids = append(ids, id)
		}
	}
	for _, item := range payload.Models {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			id = strings.TrimSpace(item.Name)
		}
		if id != "" {
			ids = append(ids, id)
		}
	}
	ids = cleanModelList(ids)
	sort.Strings(ids)
	return ids, nil
}

func (sm *smallModelHost) testConnection(ctx context.Context, spec SmallModelTestSpec) SmallModelTestResult {
	proto, baseURL, model, apiKey := strings.TrimSpace(spec.Protocol), strings.TrimSpace(spec.BaseURL), strings.TrimSpace(spec.Model), strings.TrimSpace(spec.APIKey)
	if spec.ProviderID != "" {
		if p, savedKey, ok := sm.providerWithSecret(spec.ProviderID); ok {
			if proto == "" {
				proto = p.Protocol
			}
			if baseURL == "" {
				baseURL = p.BaseURL
			}
			if model == "" {
				model = p.DefaultModel
				if model == "" && len(p.Models) > 0 {
					model = p.Models[0]
				}
			}
			if apiKey == "" {
				apiKey = savedKey
			}
		}
	}
	res := SmallModelTestResult{Protocol: proto, Model: model}
	if !validSmallModelProtocol(proto) {
		res.Error = fmt.Sprintf("不支持的协议类型 %q", proto)
		return res
	}
	if model == "" {
		res.Error = "请先填写或选择一个模型名再测试连通性"
		return res
	}
	tctx, cancel := context.WithTimeout(ctx, smallModelTestTimeout)
	defer cancel()
	start := time.Now()
	reply, err := sm.callProtocol(tctx, proto, baseURL, apiKey, model,
		"You are a connectivity check endpoint. Reply with exactly: OK",
		"ping", 24)
	res.LatencyMs = time.Since(start).Milliseconds()
	if err != nil {
		res.Error = scrubSecret(err.Error(), apiKey)
		return res
	}
	res.OK = true
	res.Reply = clip(oneLine(reply), 80)
	return res
}
