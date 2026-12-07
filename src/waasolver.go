package aistudio

// waasolver.go provides a standalone WAA proof solver: instead of assembling the
// full worker page, it loads the site over the minimal cold-start path and
// creates a SpiderMonkey VM that produces fresh WAA proofs for arbitrary
// GenerateContent bodies. Unlike goWAARuntime.open it skips page requests that
// only matter to the full service (GetLoggingContext, model catalog, startup
// RPC); the VM creation and proof path (Waa/Create → interpreter → dynamic
// program → snapshot) is identical to the worker.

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

// ProofSolverOptions holds the page options and debug switches of a ProofSolver.
type ProofSolverOptions struct {
	Page camoufoxnative.Options
	// SkipPage skips the site page load (debug only): the VM environment is
	// missing page globals and navigation timings, so the generated proof may
	// be rejected upstream; normal use must load the page.
	SkipPage bool
}

// ProofSolver runs one BotGuard VM in-process with an account cookie and
// generates fresh WAA proofs for request bodies.
type ProofSolver struct {
	mu        sync.Mutex
	options   ProofSolverOptions
	runtime   *goWAARuntime
	vm        *waa.Runtime
	vmExpires time.Time
	// chat is the previous proof's conversation turns; it follows the site
	// behavior for deciding whether the next proof opens a new chat first.
	chat []json.RawMessage
	// apiKey is the public page API key of the site.
	apiKey string
}

// NewProofSolver loads the account cookie and fingerprint, requests a fresh
// site conversation page, and creates and settles the WAA VM.
func NewProofSolver(ctx context.Context, options ProofSolverOptions) (*ProofSolver, error) {
	page := options.Page
	if page.Model == "" {
		return nil, errors.New("ProofSolver: missing page model")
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
	// From here the page preparation matches goWAARuntime.open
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
		// Debug path: create the VM without loading the page (the environment
		// lacks page globals).
		now := time.Now()
		runtime.pageLoaded = now
		runtime.profile.NavigationStart = now
	} else {
		var document pageDocument
		apiKey, document, err = runtime.loadPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("load AI Studio page: %w", err)
		}
		runtime.uiLocale = uiLocale(document.frontendBundle())
		runtime.pageLang = strings.TrimSpace(document.lang)
	}
	runtime.serviceStreamz = runtime.newStreamz(nil)
	var challenge waa.Challenge
	if options.SkipPage {
		// Debug path: fetch the challenge without the session confirmation
		// (upstream fail-fasts on unconfirmed sessions, but Waa/Create still
		// issues a challenge — only useful to verify the VM machinery).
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

// Close shuts down the VM and the page.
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

// APIKey returns the public page API key.
func (solver *ProofSolver) APIKey() string {
	return solver.apiKey
}

// SolveProof generates a fresh proof for a binding prompt (the prompt pasted on
// the page) bound to the SHA-256 digest. contents is this request's wire
// conversation turns, used to follow the site behavior for opening a new chat;
// when nil a new chat is opened first.
func (solver *ProofSolver) SolveProof(ctx context.Context, digest string, prompt string, contents []json.RawMessage) (string, error) {
	solver.mu.Lock()
	defer solver.mu.Unlock()
	if solver.vm == nil || !time.Now().Before(solver.vmExpires) {
		previous := solver.vm
		vm, err := solver.runtime.nextVM(ctx, previous)
		if err != nil {
			return "", fmt.Errorf("rebuild WAA VM: %w", err)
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
			// Without page telemetry the new-chat click still runs on the VM
			// side; only the telemetry record is skipped.
			newChat = func(time.Time) {}
		}
	}
	proof, err := solver.vm.RunProofAfter(ctx, digest, prompt, newChat, nil, pickedPause)
	if err != nil {
		return "", fmt.Errorf("generate fresh WAA proof: %w", err)
	}
	if !strings.HasPrefix(proof, "!") {
		return "", errors.New("fresh WAA proof has an invalid prefix")
	}
	if len(contents) > 0 {
		solver.chat = contents
	}
	return proof, nil
}

// SolveBody generates a fresh proof for a full GenerateContent wire body
// (without the proof field) and returns the proof, the prompt pasted on the
// page and the lowercase SHA-256 digest of the binding prompt.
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

// createChallengeTolerant is createChallenge without treating a missing session
// confirmation cookie as an invalid login (debug use: upstream still issues a
// challenge).
func (runtime *goWAARuntime) createChallengeTolerant(ctx context.Context, refresh []string) (waa.Challenge, error) {
	requestBody := append([]string{waaRequestKey}, refresh...)
	body, _ := json.Marshal(requestBody)
	headers, err := runtime.rpcHeaders(waaAPIKey)
	if err != nil {
		return waa.Challenge{}, err
	}
	response, err := runtime.do(ctx, http.MethodPost, waaCreateURL, body, headers)
	if err != nil {
		return waa.Challenge{}, fmt.Errorf("call Waa/Create: %w", err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return waa.Challenge{}, err
	}
	if response.StatusCode != http.StatusOK {
		return waa.Challenge{}, fmt.Errorf("Waa/Create returned HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(raw)))
	}
	return waa.ParseChallenge(raw)
}

// WireBindingPrompt returns the WAA binding prompt of a wire body: the text,
// inline Base64 data or Drive file IDs of every part of every turn joined with
// spaces — the same semantics as bindingPrompt.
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
			// Part field 2 (index 1) text; field 3 (index 2) inline data [mime, base64]; field 6 (index 5) Drive file [id, ...]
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
