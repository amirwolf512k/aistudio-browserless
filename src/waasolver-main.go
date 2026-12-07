// waasolver 以 AI Studio 账户 Cookie 在进程内运行官方 WAA BotGuard VM（SpiderMonkey），
// 通过本机 HTTP 接口为 GenerateContent 请求生成 fresh proof，全程不需要浏览器。
//
//	./waasolver -cookie-file cookies.txt -listen 127.0.0.1:8787
//
// 接口：
//
//	GET  /health          {"ok":true}
//	POST /proof           {"body":[...wire GenerateContent 数组（不含 proof）]}
//	                     → {"proof":"!...","digest":"...","prompt":"..."}
//	POST /prompt          {"prompt":"...","digest":"<可选 sha256 hex>"}
//	                     → {"proof":"!...","digest":"..."}
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Mag1cFall/AIStudio2API/internal/aistudio"
	"github.com/Mag1cFall/AIStudio2API/internal/camoufoxnative"
)

type proofRequest struct {
	Body   json.RawMessage `json:"body"`
	Prompt string          `json:"prompt"`
	Digest string          `json:"digest"`
}

func main() {
	listen := flag.String("listen", "127.0.0.1:8787", "HTTP 监听地址")
	dataDir := flag.String("data", "waasolver-data", "账户与解释器缓存目录")
	cookie := flag.String("cookie", "", "Cookie 请求头（单行）")
	cookieFile := flag.String("cookie-file", "", "Cookie 文件：请求头一行、扩展导出 JSON 或 Netscape cookies.txt")
	stateFile := flag.String("state", "", "已存在的 storage-state.json 路径（默认 auth/<label>/storage-state.json）")
	label := flag.String("label", "default", "账户目录名")
	model := flag.String("model", "gemini-2.5-flash", "页面载入使用的模型 ID")
	locale := flag.String("locale", "en-US", "账户语言")
	timezone := flag.String("timezone", "UTC", "账户时区")
	proxy := flag.String("proxy", "", "HTTP、HTTPS 或 SOCKS5 代理")
	authUser := flag.Int("authuser", 0, "Google 多账户会话序号")
	timeout := flag.Duration("timeout", 5*time.Minute, "VM 一次 proof 的期限")
	skipPage := flag.Bool("skip-page", false, "调试：跳过官网页面载入直接创建 VM（proof 可能被上游拒绝）")
	flag.Parse()

	if *stateFile == "" {
		*stateFile = filepath.Join(*dataDir, "auth", *label, "storage-state.json")
	}
	if err := os.MkdirAll(filepath.Dir(*stateFile), 0o700); err != nil {
		fatal("创建账户目录", err)
	}

	if *cookie != "" || *cookieFile != "" {
		text := *cookie
		if text == "" {
			raw, err := os.ReadFile(*cookieFile)
			if err != nil {
				fatal("读取 Cookie 文件", err)
			}
			text = string(raw)
		}
		state, err := aistudio.ParseCookieText(text)
		if err != nil {
			fatal("解析 Cookie", err)
		}
		if err := aistudio.WriteStorageState(*stateFile, state); err != nil {
			fatal("保存 storage state", err)
		}
		slog.Info("已从 Cookie 保存账户状态", "path", *stateFile)
	}
	if _, err := os.Stat(*stateFile); err != nil {
		fatal("缺少账户状态，请用 -cookie 或 -state 提供", err)
	}

	options := camoufoxnative.Options{
		StorageStatePath: *stateFile,
		Model:            *model,
		Locale:           *locale,
		Timezone:         *timezone,
		Proxy:            strings.TrimSpace(*proxy),
		AuthUser:         *authUser,
		StartupProgress: func(stage camoufoxnative.StartupStage) {
			slog.Info("启动", "stage", string(stage))
		},
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	slog.Info("正在启动 WAA VM（载入页面、Waa/Create、解释器、BotGuard 程序）…")
	started := time.Now()
	solver, err := aistudio.NewProofSolver(ctx, aistudio.ProofSolverOptions{
		Page:     options,
		SkipPage: *skipPage,
	})
	if err != nil {
		fatal("启动 WAA VM", err)
	}
	slog.Info("WAA VM 就绪", "took", time.Since(started).Round(time.Millisecond), "api_key", solver.APIKey())
	defer solver.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /proof", func(w http.ResponseWriter, r *http.Request) {
		var request proofRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 32<<20)).Decode(&request); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求不是 JSON: " + err.Error()})
			return
		}
		if len(request.Body) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 body（GenerateContent wire 数组）"})
			return
		}
		callCtx, cancel := context.WithTimeout(r.Context(), *timeout)
		defer cancel()
		proof, prompt, digest, err := solver.SolveBody(callCtx, request.Body)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"proof": proof, "digest": digest, "prompt": prompt})
	})
	mux.HandleFunc("POST /prompt", func(w http.ResponseWriter, r *http.Request) {
		var request proofRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&request); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求不是 JSON: " + err.Error()})
			return
		}
		if strings.TrimSpace(request.Prompt) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 prompt"})
			return
		}
		digest := strings.ToLower(strings.TrimSpace(request.Digest))
		if digest == "" {
			sum := sha256Hex(request.Prompt)
			digest = sum
		}
		callCtx, cancel := context.WithTimeout(r.Context(), *timeout)
		defer cancel()
		proof, err := solver.SolveProof(callCtx, digest, request.Prompt, nil)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"proof": proof, "digest": digest, "prompt": request.Prompt})
	})

	server := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 30 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	slog.Info("waasolver 已就绪", "listen", *listen, "endpoints", "GET /health, POST /proof, POST /prompt")
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fatal("HTTP 服务", err)
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// sha256Hex 返回文本的 SHA-256 小写十六进制摘要
func sha256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func fatal(message string, err error) {
	fmt.Fprintf(os.Stderr, "waasolver: %s: %v\n", message, err)
	os.Exit(1)
}
