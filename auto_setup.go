package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Only the explicitly packaged automatic setup edition opts into downloads.
var autoSetup = "no"

const installerURL = "https://github.com/ollama/ollama/releases/download/v0.40.25/OllamaSetup.exe"
const installerBytes = 2108669680
const installerHash = "60604424688d1f4faf091db6fc83b7c995124f2f5880ef49385108cd8fad2489"

type setupView struct {
	Label   string `json:"label"`
	Detail  string `json:"detail"`
	Running bool   `json:"running"`
	Retry   bool   `json:"retry"`
}
type modelSetup struct {
	mu     sync.Mutex
	view   setupView
	cancel context.CancelFunc
}

func (a *modelSetup) snapshot() setupView { a.mu.Lock(); defer a.mu.Unlock(); return a.view }

type reportSetup func(string, string)
type setupDeps struct {
	tags    func(context.Context) error
	install func(context.Context, reportSetup) error
	pull    func(context.Context, reportSetup) error
}

var restartRuntime = func(ctx context.Context) error { return checkOllama(ctx, localSpeechClient) }
var installRuntime = func(context.Context, reportSetup) error { return errors.New("Windows x64 is required.") }
var errOllamaOffline = errors.New("Start Ollama for Windows, then check again.")
var errModelMissing = errors.New("Run ollama pull " + qwenModel + " in PowerShell.")

func prepareModel(ctx context.Context, d setupDeps, report reportSetup) error {
	err := d.tags(ctx)
	if errors.Is(err, errOllamaOffline) && ctx.Err() == nil {
		if err = d.install(ctx, report); err != nil && !errors.Is(err, errModelMissing) {
			return err
		}
		err = d.tags(ctx)
	}
	if !errors.Is(err, errModelMissing) || ctx.Err() != nil {
		return err
	}
	report("Getting Qwen", "Downloading Qwen3-VL 2B through Ollama…")
	if err = d.pull(ctx, report); err != nil {
		return err
	}
	report("Verifying", "Checking the installed model…")
	return d.tags(ctx)
}

func setupMarker() string {
	dir, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(dir) {
		return ""
	}
	return filepath.Join(dir, "OpenDive", "qwen3-vl-2b.setup")
}
func markSetup(value string) error {
	path := setupMarker()
	if path == "" || os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return errors.New("Cannot save setup status.")
	}
	return os.WriteFile(path, []byte(value), 0600)
}
func (a *modelSetup) pause() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		_ = markSetup("paused")
		a.cancel()
		a.view.Label = "Pausing…"
		a.view.Detail = "Waiting for the current step to finish safely."
	}
}

func (a *modelSetup) start(parent context.Context, retry bool) {
	if autoSetup != "yes" || parent.Err() != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil || !retry && a.view.Label != "" {
		return
	}
	var existing bool
	if !retry {
		data, _ := os.ReadFile(setupMarker())
		if string(data) == "paused" {
			a.view = setupView{Label: "Setup paused", Detail: "Retry to continue Ollama and Qwen setup.", Retry: true}
			return
		}
		existing = string(data) == "ready"
	}
	ctx, cancel := context.WithTimeout(parent, 4*time.Hour)
	a.cancel = cancel
	a.view = setupView{Label: "Checking", Detail: "Checking for Ollama and Qwen…", Running: true}
	go func() {
		defer cancel()
		report := func(label, detail string) {
			a.mu.Lock()
			defer a.mu.Unlock()
			if ctx.Err() == nil {
				a.view = setupView{Label: label, Detail: detail, Running: true}
			}
		}
		var err error
		if existing {
			err = restartRuntime(ctx)
			if err != nil {
				err = errors.New("Retry to start Ollama or restore Qwen.")
			}
		} else {
			err = prepareModel(ctx, setupDeps{func(c context.Context) error { return checkOllama(c, localSpeechClient) }, installRuntime, pullQwen}, report)
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		a.cancel = nil
		switch {
		case ctx.Err() != nil:
			a.view = setupView{Label: "Setup paused", Detail: "Retry to continue Ollama and Qwen setup.", Retry: true}
		case err != nil:
			a.view = setupView{Label: "Setup failed", Detail: err.Error(), Retry: true}
		case existing:
			a.view = setupView{Detail: "Qwen3-VL 2B is ready."}
		default:
			_ = markSetup("ready")
			a.view = setupView{Label: "Qwen ready", Detail: "Qwen3-VL 2B is ready. Choose your access settings."}
			time.AfterFunc(5*time.Second, func() {
				a.mu.Lock()
				defer a.mu.Unlock()
				if a.view.Label == "Qwen ready" {
					a.view.Label = ""
				}
			})
		}
	}()
}

func pullQwen(ctx context.Context, report reportSetup) error {
	client := *localSpeechClient
	client.Timeout = 0 // Individual model layers can take minutes over a slow link.
	data, _ := json.Marshal(map[string]any{"model": qwenModel, "stream": true})
	req, _ := http.NewRequestWithContext(ctx, "POST", ollamaBase+"/api/pull", strings.NewReader(string(data)))
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return errors.New("Lost connection to Ollama. Retry setup.")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("Ollama could not download Qwen. Check network and disk space.")
	}
	return readPull(res.Body, report)
}

func readPull(r io.Reader, report reportSetup) error {
	scan := bufio.NewScanner(r)
	for scan.Scan() {
		var p struct {
			Status, Error    string
			Completed, Total int64
		}
		if json.Unmarshal(scan.Bytes(), &p) != nil || p.Error != "" {
			return errors.New("Qwen download failed. Check network and disk space.")
		}
		if p.Status == "success" {
			return nil
		}
		if p.Total > 10<<20 && p.Completed >= 0 && p.Completed <= p.Total {
			report(fmt.Sprintf("Qwen %.0f%%", 100*float64(p.Completed)/float64(p.Total)), fmt.Sprintf("Qwen layer · %d of %d MB", p.Completed/1000000, p.Total/1000000))
		} else if strings.HasPrefix(p.Status, "verifying") || strings.HasPrefix(p.Status, "writing") {
			report("Verifying", "Ollama is verifying the model…")
		}
	}
	return errors.New("Qwen download interrupted. Retry to continue.")
}

type installerProgress struct {
	n      int64
	report reportSetup
}

func (p *installerProgress) Write(b []byte) (int, error) {
	old := p.n
	p.n += int64(len(b))
	if old/1000000 != p.n/1000000 {
		p.report(fmt.Sprintf("Ollama %d%%", 100*p.n/installerBytes), fmt.Sprintf("Ollama installer · %d of %d MB", p.n/1000000, installerBytes/1000000))
	}
	return len(b), nil
}
func checkedCopy(dst io.Writer, src io.Reader, size int64, expected string) error {
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, hash), io.LimitReader(src, size+1))
	if err != nil || n != size || fmt.Sprintf("%x", hash.Sum(nil)) != expected {
		return errors.New("Installer incomplete or invalid. Check disk space and retry.")
	}
	return nil
}
func fetchInstaller(ctx context.Context, path string, report reportSetup) error {
	report("Get Ollama", "Downloading the official Ollama installer (2.1 GB)…")
	req, _ := http.NewRequestWithContext(ctx, "GET", installerURL, nil)
	client := &http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 5 || r.URL.Scheme != "https" || !(r.URL.Host == "github.com" || strings.HasSuffix(r.URL.Host, ".githubusercontent.com")) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	res, err := client.Do(req)
	if err != nil {
		return errors.New("Cannot reach GitHub. Check your connection and retry.")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("Ollama installer unavailable. Retry later.")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("Cannot create the installer in temporary storage.")
	}
	err = checkedCopy(io.MultiWriter(f, &installerProgress{report: report}), res.Body, installerBytes, installerHash)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return errors.New("Cannot save the installer. Check disk space.")
	}
	return ctx.Err()
}
