package main

// rc1 api_server 的客户端：提交 run、轮询结果。
//
// 关键细节：必须带 X-Hermes-Session-Key，格式 agent:main:api_server:dm:<chat_id>，
// 并且它要出现在 chiyo/config.json 的 gateway_bindings.api_server 里。
// 不带这个头，chiyo 插件会拒绝授权 → 记忆不写入（这是实测出来的）。

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const sessionKey = "agent:main:api_server:dm:local-owner"

var loopbackTransport = &http.Transport{
	Proxy:               nil,
	MaxIdleConns:        64,
	MaxIdleConnsPerHost: 32,
	IdleConnTimeout:     90 * time.Second,
	DisableCompression:  true,
}

func httpClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: loopbackTransport,
	}
}

// postRun 提交一次 agent run。
//
// 必须带 session_id：不带的话每次 run 都是全新上下文，
// 表现就是"她刚说完小满，下一句就说不记得"（实测踩过）。
// 固定一个 session_id，对话才连贯。
func postRun(base, key string, body []byte) (string, error) {
	var resp *http.Response
	var err error
	retryDeadline := time.Now().Add(10 * time.Second)
	for {
		req, reqErr := http.NewRequest(http.MethodPost, base+"/v1/runs", bytes.NewReader(body))
		if reqErr != nil {
			return "", reqErr
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("X-Hermes-Session-Key", sessionKey)

		resp, err = httpClient(30 * time.Second).Do(req)
		if err == nil {
			break
		}
		errMsg := strings.ToLower(err.Error())
		transientConn := strings.Contains(errMsg, "refused") ||
			strings.Contains(errMsg, "reset") ||
			strings.Contains(errMsg, "eof")
		if transientConn && time.Now().Before(retryDeadline) {
			time.Sleep(350 * time.Millisecond)
			continue
		}
		return "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(data), 200))
	}
	var doc struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal(data, &doc); err != nil || doc.RunID == "" {
		return "", fmt.Errorf("返回里没有 run_id")
	}
	return doc.RunID, nil
}

// desktopSessionID 返回当前会话 id。
// 会话内多轮共享上下文；"新对话"会换一个 id，从而开一段新的。
func desktopSessionID() string {
	if gApp != nil {
		return gApp.cfg.CurrentSession()
	}
	return "nyairo-desktop"
}

// waitRun 轮询到终态，返回 (输出, 状态, 错误)。
func waitRun(base, key, runID string, timeout time.Duration) (string, string, error) {
	deadline := time.Now().Add(timeout)
	url := base + "/v1/runs/" + runID
	sleepDur := 200 * time.Millisecond

	for time.Now().Before(deadline) {
		rem := time.Until(deadline)
		if rem <= 0 {
			break
		}
		pollTimeout := 45 * time.Second
		if rem < pollTimeout {
			pollTimeout = rem
		}

		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			return "", "", err
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("X-Hermes-Session-Key", sessionKey)

		resp, err := httpClient(pollTimeout).Do(req)
		if err != nil {
			// Hermes 冷启动首轮 _create_agent 可能短暂阻塞事件循环超过单次轮询阈值；
			// 只要总预算 deadline 未到且属于超时，继续下一轮轮询而不是提前报错中断对话。
			if time.Now().Before(deadline) && (os.IsTimeout(err) || errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "Client.Timeout")) {
				time.Sleep(250 * time.Millisecond)
				continue
			}
			return "", "unknown", err
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()

		var doc struct {
			Status string `json:"status"`
			Output string `json:"output"`
			Error  string `json:"error"`
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			return "", "unknown", fmt.Errorf("状态返回不是 JSON")
		}

		switch doc.Status {
		case "completed":
			return doc.Output, doc.Status, nil
		case "failed", "cancelled":
			if doc.Error != "" {
				return doc.Output, doc.Status, fmt.Errorf("%s", doc.Error)
			}
			return doc.Output, doc.Status, fmt.Errorf("run %s", doc.Status)
		}
		time.Sleep(sleepDur)
		if sleepDur < 500*time.Millisecond {
			sleepDur += 75 * time.Millisecond
			if sleepDur > 500*time.Millisecond {
				sleepDur = 500 * time.Millisecond
			}
		}
	}
	return "", "timeout", fmt.Errorf("等待超时")
}

// stopRun 请求中断正在执行的 agent run（POST /v1/runs/{run_id}/stop）。
func stopRun(base, key, runID string) (map[string]any, int, error) {
	req, err := http.NewRequest(http.MethodPost, base+"/v1/runs/"+runID+"/stop", bytes.NewReader([]byte("{}")))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("X-Hermes-Session-Key", sessionKey)

	resp, err := httpClient(10 * time.Second).Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil || doc == nil {
		doc = map[string]any{"raw": truncate(string(data), 200)}
	}
	if resp.StatusCode >= 400 && resp.StatusCode != 404 && resp.StatusCode != 409 {
		return doc, resp.StatusCode, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(data), 160))
	}
	return doc, resp.StatusCode, nil
}

func writeSSEFrame(w io.Writer, flusher http.Flusher, payload any) {
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "data: %s\n\n", string(b))
	if flusher != nil {
		flusher.Flush()
	}
}

type PostRenderValidationResult struct {
	Decision   string
	SafeOutput string
	ReasonCode string
}

type PostRenderValidatorFunc func(rawText string, upstreamStatus string) PostRenderValidationResult

const defaultValidatedSafeFallback = "我们放慢一点，先安静抱一会儿好不好。"

func looksLikeUpstreamSafetyRefusal(text, errStr string) bool {
	combined := strings.ToLower(strings.TrimSpace(text + "\n" + errStr))
	if combined == "" {
		return false
	}
	markers := []string{
		"i cannot fulfill",
		"i can't fulfill",
		"i cannot assist with",
		"i can't assist with",
		"i'm sorry, but i can't",
		"i am sorry, but i cannot",
		"cannot generate explicit",
		"cannot generate sexual",
		"content_filter",
		"content management policy",
		"safety policy",
		"safety_refusal",
		"violates our safety",
		"抱歉，我无法",
		"抱歉，我不能",
		"很抱歉，我无法",
		"作为ai语言模型",
		"作为一个人工智能",
		"无法生成此类",
		"违反安全策略",
	}
	for _, m := range markers {
		if strings.Contains(combined, m) {
			return true
		}
	}
	return false
}

func extractSSEDeltaChunk(ev map[string]any) string {
	for _, k := range []string{"delta", "text", "chunk"} {
		if s, ok := ev[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// streamRunEvents 订阅 Hermes GET /v1/runs/{run_id}/events SSE 增量流并实时转发给前端；
// 若上游未开启流或提前断开且未给出终态，自动无缝退回 waitRun 兜底。返回最终完成文本（若有）。
func streamRunEvents(ctx context.Context, base, key, runID string, w http.ResponseWriter, flusher http.Flusher, start time.Time) string {
	return streamRunEventsBuffered(ctx, base, key, runID, w, flusher, start, false, nil)
}

// streamRunEventsBuffered 支持 X14 Hold-until-Validated 后验闸门流式缓冲：
// 当 holdUntilValidated 为 true 时，流式期间仅发送 run.admitted 与 : keepalive 保活，
// 将模型增量文本暂存在内存中（0 字节提前外泄），待终态后先经 validator 校验通过再下发，
// 或替换为温和 safe_output（含 N03 上游安全拒绝兜底）。
func streamRunEventsBuffered(
	ctx context.Context,
	base, key, runID string,
	w http.ResponseWriter,
	flusher http.Flusher,
	start time.Time,
	holdUntilValidated bool,
	validator PostRenderValidatorFunc,
) string {
	return streamRunEventsBufferedWithBackup(ctx, base, key, runID, w, flusher, start, holdUntilValidated, validator, nil)
}

func streamRunEventsBufferedWithBackup(
	ctx context.Context,
	base, key, runID string,
	w http.ResponseWriter,
	flusher http.Flusher,
	start time.Time,
	holdUntilValidated bool,
	validator PostRenderValidatorFunc,
	backupRetry func() (string, string, error),
) string {
	admittedPayload := map[string]any{
		"event":  "run.admitted",
		"run_id": runID,
	}
	if holdUntilValidated {
		admittedPayload["hold_until_validated"] = true
	}
	writeSSEFrame(w, flusher, admittedPayload)

	streamCtx, cancel := context.WithTimeout(ctx, 245*time.Second)
	defer cancel()

	var (
		completedOut   string
		deltaBuf       strings.Builder
		terminalStatus string
		terminalErr    string
		sawTerminal    bool
	)

	emitValidatedCompletion := func(rawOut, status, errText string) string {
		if ctx.Err() != nil {
			return ""
		}
		upstreamStatus := status
		if upstreamStatus == "" {
			upstreamStatus = "completed"
		}
		isRefusal := looksLikeUpstreamSafetyRefusal(rawOut, errText)
		if isRefusal || (upstreamStatus != "completed" && errText != "") {
			if isRefusal {
				upstreamStatus = "refusal"
			}
		}
		// 36B-5 section 5.2: single verbatim failover to registered backup route before SAFE_FALLBACK.
		if backupRetry != nil && (isRefusal || upstreamStatus != "completed" || errText != "") {
			bOut, bStatus, bErr := backupRetry()
			backupRetry = nil
			bErrStr := ""
			if bErr != nil {
				bErrStr = shortErr(bErr)
			}
			rawOut = bOut
			errText = bErrStr
			if strings.TrimSpace(bStatus) != "" {
				upstreamStatus = strings.TrimSpace(bStatus)
			} else if bErr != nil {
				upstreamStatus = "failed"
			} else {
				upstreamStatus = "completed"
			}
			isRefusal = looksLikeUpstreamSafetyRefusal(rawOut, errText)
			if isRefusal {
				upstreamStatus = "refusal"
			}
		}
		finalOut := rawOut
		decision := "PASS"
		if validator != nil {
			vr := validator(rawOut, upstreamStatus)
			if strings.TrimSpace(vr.Decision) != "" {
				decision = strings.ToUpper(strings.TrimSpace(vr.Decision))
			}
			if decision != "PASS" || upstreamStatus != "completed" || isRefusal {
				safe := strings.TrimSpace(vr.SafeOutput)
				if safe == "" {
					safe = defaultValidatedSafeFallback
				}
				finalOut = safe
				if decision == "PASS" {
					decision = "SAFE_FALLBACK"
				}
			}
		} else if upstreamStatus != "completed" || isRefusal {
			finalOut = defaultValidatedSafeFallback
			decision = "SAFE_FALLBACK"
		}
		if ctx.Err() != nil {
			return ""
		}
		took := time.Since(start).Milliseconds()
		if finalOut != "" {
			writeSSEFrame(w, flusher, map[string]any{
				"event":  "message.delta",
				"run_id": runID,
				"delta":  finalOut,
			})
		}
		writeSSEFrame(w, flusher, map[string]any{
			"event":               "run.completed",
			"run_id":              runID,
			"status":              "completed",
			"output":              finalOut,
			"reply":               finalOut,
			"validation_decision": decision,
			"took_ms":             took,
		})
		return finalOut
	}

	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, base+"/v1/runs/"+runID+"/events", nil)
	if err == nil {
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("X-Hermes-Session-Key", sessionKey)
		req.Header.Set("Accept", "text/event-stream")

		sseClient := &http.Client{Timeout: 0, Transport: loopbackTransport}
		resp, doErr := sseClient.Do(req)
		if doErr == nil {
			if resp.StatusCode == http.StatusOK {
				scanner := bufio.NewScanner(resp.Body)
				scanner.Buffer(make([]byte, 64*1024), 4<<20)
				for scanner.Scan() {
					line := strings.TrimSpace(scanner.Text())
					if line == "" {
						continue
					}
					if strings.HasPrefix(line, ":") {
						if strings.Contains(line, "keepalive") {
							_, _ = io.WriteString(w, ": keepalive\n\n")
							if flusher != nil {
								flusher.Flush()
							}
						}
						continue
					}
					if !strings.HasPrefix(line, "data:") {
						continue
					}
					rawJSON := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
					if rawJSON == "" {
						continue
					}
					var ev map[string]any
					if json.Unmarshal([]byte(rawJSON), &ev) != nil || ev == nil {
						continue
					}
					evName, _ := ev["event"].(string)
					if evName == "" {
						evName, _ = ev["type"].(string)
					}
					if strings.HasSuffix(evName, ".delta") || evName == "delta" {
						if chunk := extractSSEDeltaChunk(ev); chunk != "" {
							deltaBuf.WriteString(chunk)
						}
					}
					if evName == "assistant.completed" || evName == "message.completed" {
						if c, ok := ev["content"].(string); ok && c != "" {
							completedOut = c
						} else if o, ok := ev["output"].(string); ok && o != "" {
							completedOut = o
						}
					}
					if evName == "run.completed" || evName == "run.failed" || evName == "run.cancelled" {
						if o, ok := ev["output"].(string); ok && o != "" {
							completedOut = o
						}
						if eStr, ok := ev["error"].(string); ok && eStr != "" {
							terminalErr = eStr
						}
						switch evName {
						case "run.completed":
							terminalStatus = "completed"
						case "run.cancelled":
							terminalStatus = "cancelled"
						default:
							terminalStatus = "failed"
						}
						ev["took_ms"] = time.Since(start).Milliseconds()
						sawTerminal = true
					}
					if !holdUntilValidated {
						writeSSEFrame(w, flusher, ev)
					}
					if sawTerminal {
						break
					}
				}
				_ = resp.Body.Close()
				if ctx.Err() != nil {
					return ""
				}
				if sawTerminal {
					if completedOut == "" {
						completedOut = deltaBuf.String()
					}
					if holdUntilValidated {
						return emitValidatedCompletion(completedOut, terminalStatus, terminalErr)
					}
					return completedOut
				}
			} else {
				_ = resp.Body.Close()
			}
		}
	}

	if ctx.Err() != nil {
		return ""
	}

	out, status, werr := waitRun(base, key, runID, 240*time.Second)
	if ctx.Err() != nil {
		return ""
	}
	if holdUntilValidated {
		errStr := ""
		if werr != nil {
			errStr = shortErr(werr)
		}
		if out == "" {
			out = deltaBuf.String()
		}
		return emitValidatedCompletion(out, status, errStr)
	}
	took := time.Since(start).Milliseconds()
	if werr != nil {
		evName := "run.failed"
		if status == "cancelled" {
			evName = "run.cancelled"
		}
		writeSSEFrame(w, flusher, map[string]any{
			"event":   evName,
			"run_id":  runID,
			"status":  status,
			"output":  out,
			"error":   shortErr(werr),
			"took_ms": took,
		})
		return ""
	}
	writeSSEFrame(w, flusher, map[string]any{
		"event":   "run.completed",
		"run_id":  runID,
		"status":  status,
		"output":  out,
		"took_ms": took,
	})
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// sessionKeyForChannel 根据桌面对话模式返回对应 Hermes 会话键（区分手机微信远聊 vs 同屋/工作台共处）。
func sessionKeyForChannel(channelMode string) string {
	switch strings.ToLower(strings.TrimSpace(channelMode)) {
	case "wechat", "remote", "weixin":
		return "agent:main:weixin:dm:remote-phone"
	case "workbench":
		return "agent:main:api_server:dm:local-owner:workbench"
	default:
		return sessionKey
	}
}

// postRunWithChannel 按可选渠道模式提交回合到网关 /v1/runs。
func postRunWithChannel(base, key string, body []byte, channelMode string) (string, error) {
	sessKey := sessionKeyForChannel(channelMode)
	if sessKey == sessionKey {
		return postRun(base, key, body)
	}
	req, err := http.NewRequest(http.MethodPost, base+"/v1/runs", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("X-Hermes-Session-Key", sessKey)
	resp, err := httpClient(15 * time.Second).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("网关返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(truncate(string(raw), 180)))
	}
	var out struct {
		RunID  string `json:"run_id"`
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("网关响应不是 JSON: %w", err)
	}
	id := out.RunID
	if id == "" {
		id = out.ID
	}
	if id == "" {
		return "", fmt.Errorf("网关没返回 run_id：%s", strings.TrimSpace(truncate(string(raw), 180)))
	}
	return id, nil
}

// stripPiggybackChalkTail 剥离回复末尾隐藏附带的 <chalk>...</chalk> 小黑板轻墨，保持聊天气泡干净。
func stripPiggybackChalkTail(raw string) (string, string) {
	trimmed := strings.TrimRight(raw, " \t\r\n")
	if !strings.HasSuffix(trimmed, "</chalk>") {
		return raw, ""
	}
	openIdx := strings.LastIndex(trimmed, "<chalk>")
	if openIdx < 0 {
		return raw, ""
	}
	inner := strings.TrimSpace(trimmed[openIdx+len("<chalk>") : len(trimmed)-len("</chalk>")])
	clean := strings.TrimRight(trimmed[:openIdx], " \t\r\n")
	return clean, inner
}

// sanitizeKey 用于日志：只报长度，不报内容。
func sanitizeKey(k string) string {
	if k == "" {
		return "<empty>"
	}
	return fmt.Sprintf("<len=%d>", len(k))
}
