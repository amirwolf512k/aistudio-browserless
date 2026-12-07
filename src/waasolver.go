package aistudio

// waasolver.go 提供独立的 WAA proof 求解器：不经完整 Worker 页面装配，
// 按官网冷启动的最小路径载入页面、创建 SpiderMonkey VM，为任意 GenerateContent
// 正文生成 fresh WAA proof。与 goWAARuntime.open 的差异：跳过 GetLoggingContext、
// 模型目录与启动 RPC 等只在完整服务中有意义的页面请求，VM 的创建与 proof 的
// 生成路径（Waa/Create → 解释器 → 动态程序 → snapshot）与 Worker 完全一致。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Mag1cFall/AIStudio2API/internal/camoufoxnative"
	appconfig "github.com/Mag1cFall/AIStudio2API/internal/config"
	"github.com/Mag1cFall/AIStudio2API/internal/waa"
)

// ProofSolverOptions 定义 ProofSolver 的页面选项与调试开关
type ProofSolverOptions struct {
	Page camoufoxnative.Options
	// SkipPage 跳过官网页面载入（调试用）：VM 环境缺少页面全局数据与导航计时，
	// 生成的 proof 可能被上游拒绝；正常使用必须载入页面
	SkipPage bool
}

// ProofSolver 以账户 Cookie 在进程内运行一份 BotGuard VM，为请求正文生成 fresh WAA proof
type ProofSolver struct {
	mu        sync.Mutex
	options   ProofSolverOptions
	runtime   *goWAARuntime
	vm        *waa.Runtime
	vmExpires time.Time
	// chat 是上一次 proof 的对话轮次，按官网行为决定下一次是否先开新对话
	chat []json.RawMessage
	// apiKey 是官网页面公共 API Key
	apiKey string
}

// NewProofSolver 载入账户 Cookie 与指纹、请求官网新对话页面、创建并静置 WAA VM
func NewProofSolver(ctx context.Context, options ProofSolverOptions) (*ProofSolver, error) {
	page := options.Page
	if page.Model == "" {
		return nil, errors.New("ProofSolver 缺少页面模型")
	}
	storage, err := LoadStorageState(page.StorageStatePath)
	if err != nil {
		return nil, err
	}
	client, err := newGoWAAHTTPClient(page.Proxy)
	if err != nil {
		return nil, err
	}
	cache, err := loadPageCache(page.StorageStatePath)
	if err != nil {
		return nil, err
	}
	runtime, fingerprint, err := pageRuntime(page, client, &sessionCookies{state: storage}, cache)
	if err != nil {
		return nil, err
	}
	// 以下与 goWAARuntime.open 的页面准备一致
	runtime.pageURL += "?model=" + url.QueryEscape(page.Model) + "&temporary=true"
	runtime.profile.PageURL = runtime.pageURL
	runtime.profile.HasFocus = true
	runtime.profile.Locale, _ = fingerprint["navigator.language"].(string)
	runtime.profile.TimeZone, _ = fingerprint["timezone"].(string)
	runtime.profile.LocalStorage = map[string]string{}
	for _, origin := range runtime.cookies().Origins {
		if origin.Origin != aiStudioOrigin {
			continue
		}
		for _, item := range origin.LocalStorage {
			runtime.profile.LocalStorage[item.Name] = item.Value
		}
	}
	if runtime.storage, err = loadPageStorage(page.StorageStatePath); err != nil {
		return nil, err
	}
	maps.Copy(runtime.profile.LocalStorage, runtime.storage.snapshot())
	appVersion, _ := fingerprint["navigator.appVersion"].(string)
	platform, _ := fingerprint["navigator.platform"].(string)
	runtime.clientDetails = clientDetails(appVersion, platform, runtime.userAgent)
	runtime.cacheDirectory = filepath.Join(filepath.Dir(filepath.Dir(page.StorageStatePath)), appconfig.WAAInterpreterCacheName)
	apiKey := ""
	if options.SkipPage {
		// 调试路径：不经页面，直接创建 VM（环境缺少页面全局数据）
		now := time.Now()
		runtime.pageLoaded = now
		runtime.profile.NavigationStart = now
	} else {
		var document pageDocument
		apiKey, document, err = runtime.loadPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("载入 AI Studio 页面: %w", err)
		}
		runtime.uiLocale = uiLocale(document.frontendBundle())
		runtime.pageLang = strings.TrimSpace(document.lang)
	}
	runtime.serviceStreamz = runtime.newStreamz(nil)
	var challenge waa.Challenge
	if options.SkipPage {
		// 调试路径：不经会话确认直接取 challenge（上游对未确认会话 fail-fast，
		// 调试时 Waa/Create 仍会下发 challenge，只用于验证 VM 机制）
		challenge, err = runtime.createChallengeTolerant(ctx, nil)
	} else {
		challenge, err = runtime.createChallenge(ctx, nil)
	}
	if err != nil {
		return nil, fmt.Errorf("Waa/Create: %w", err)
	}
	vm, err := runtime.startVM(ctx, challenge)
	if err != nil {
		return nil, err
	}
	if err := vm.Settle(ctx); err != nil {
		runtime.closeVM(vm)
		return nil, err
	}
	solver := &ProofSolver{options: options, runtime: runtime, apiKey: apiKey}
	solver.vm, solver.vmExpires = vm, time.Now().Add(waaLifetime)
	return solver, nil
}

// Close 关闭 VM 与页面
func (solver *ProofSolver) Close() {
	solver.mu.Lock()
	defer solver.mu.Unlock()
	if solver.vm != nil {
		solver.runtime.closeVM(solver.vm)
		solver.vm = nil
	}
	solver.runtime.closeTelemetry()
	solver.runtime.closeBackground()
}

// APIKey 返回官网页面公共 API Key
func (solver *ProofSolver) APIKey() string {
	return solver.apiKey
}

// SolveProof 为 binding prompt（页面上粘贴的提示词）生成绑定到 SHA-256 digest 的 fresh proof。
// contents 为本次请求的 wire 对话轮次，按官网行为判断是否先开新对话；为 nil 时先开新对话。
func (solver *ProofSolver) SolveProof(ctx context.Context, digest string, prompt string, contents []json.RawMessage) (string, error) {
	solver.mu.Lock()
	defer solver.mu.Unlock()
	if solver.vm == nil || !time.Now().Before(solver.vmExpires) {
		previous := solver.vm
		vm, err := solver.runtime.nextVM(ctx, previous)
		if err != nil {
			return "", fmt.Errorf("重建 WAA VM: %w", err)
		}
		if previous != nil {
			solver.runtime.closeVM(previous)
		}
		solver.vm, solver.vmExpires = vm, time.Now().Add(waaLifetime)
		solver.chat = nil
	}
	var newChat func(at time.Time)
	if contents == nil || camoufoxnative.StartsNewChat(solver.chat, contents) {
		if solver.runtime.analytics != nil {
			newChat = solver.runtime.newChat
		} else {
			// 页面遥测未装配时，new-chat 的点击仍由 VM 侧执行，仅跳过遥测记录
			newChat = func(time.Time) {}
		}
	}
	proof, err := solver.vm.RunProofAfter(ctx, digest, prompt, newChat, nil, pickedPause)
	if err != nil {
		return "", fmt.Errorf("生成 fresh WAA proof: %w", err)
	}
	if !strings.HasPrefix(proof, "!") {
		return "", errors.New("fresh WAA proof 前缀无效")
	}
	if len(contents) > 0 {
		solver.chat = contents
	}
	return proof, nil
}

// SolveBody 为完整 GenerateContent wire 正文（不含 proof 字段）生成 fresh proof，
// 返回 proof、页面上粘贴的提示词与 binding prompt 的 SHA-256 小写十六进制摘要
func (solver *ProofSolver) SolveBody(ctx context.Context, body []byte) (string, string, string, error) {
	contents := generateContents(body)
	prompt, _ := camoufoxnative.GeneratePrompt(body)
	binding := WireBindingPrompt(body)
	sum := sha256.Sum256([]byte(binding))
	digest := hex.EncodeToString(sum[:])
	proof, err := solver.SolveProof(ctx, digest, prompt, contents)
	if err != nil {
		return "", "", "", err
	}
	return proof, prompt, digest, nil
}

// createChallengeTolerant 与 createChallenge 相同，但不把缺失的会话确认 Cookie
// 当作登录态失效（调试用：上游仍会下发 challenge）
func (runtime *goWAARuntime) createChallengeTolerant(ctx context.Context, refresh []string) (waa.Challenge, error) {
	requestBody := append([]string{waaRequestKey}, refresh...)
	body, _ := json.Marshal(requestBody)
	headers, err := runtime.rpcHeaders(waaAPIKey)
	if err != nil {
		return waa.Challenge{}, err
	}
	response, err := runtime.do(ctx, http.MethodPost, waaCreateURL, body, headers)
	if err != nil {
		return waa.Challenge{}, fmt.Errorf("调用 Waa/Create: %w", err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return waa.Challenge{}, err
	}
	if response.StatusCode != http.StatusOK {
		return waa.Challenge{}, fmt.Errorf("Waa/Create 返回 HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(raw)))
	}
	return waa.ParseChallenge(raw)
}

// WireBindingPrompt 返回 wire 正文的 WAA binding prompt：各轮次各 Part 的文本、
// 内联数据 Base64 或 Drive 文件 ID 以空格连接，与 bindingPrompt 的语义一致
func WireBindingPrompt(body []byte) string {
	contents := generateContents(body)
	values := make([]string, 0, 8)
	for _, content := range contents {
		var turn []json.RawMessage
		if json.Unmarshal(content, &turn) != nil || len(turn) == 0 {
			continue
		}
		var parts [][]json.RawMessage
		if json.Unmarshal(turn[0], &parts) != nil {
			continue
		}
		for _, part := range parts {
			// Part field 2（index 1）文本；field 3（index 2）内联数据 [mime, base64]；field 6（index 5）Drive 文件 [id, ...]
			if len(part) > 1 {
				var text string
				if json.Unmarshal(part[1], &text) == nil && text != "" {
					values = append(values, text)
					continue
				}
			}
			if len(part) > 2 {
				var blob []string
				if json.Unmarshal(part[2], &blob) == nil && len(blob) > 1 && blob[1] != "" {
					values = append(values, blob[1])
					continue
				}
			}
			if len(part) > 5 {
				var file []string
				if json.Unmarshal(part[5], &file) == nil && len(file) > 0 && file[0] != "" {
					values = append(values, file[0])
				}
			}
		}
	}
	return strings.Join(values, " ")
}
