//purity:shell

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"time"
)

func newKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func runEngine(ctx context.Context, e Engine, dir string) error {
	found := isFile(e.Bin)
	if !found {
		return fmt.Errorf("whisk's content engine is not at %s, and WHISK_CONTENT_URL names none: run the site with whisk dev, which downloads it, or deploy it with whisk deploy", e.Bin)
	}
	go supervise(ctx, func() *exec.Cmd {
		cmd := exec.Command(e.Bin, "serve") //nolint:noctx,gosec
		cmd.Dir = dir
		cmd.Env = slices.Concat(os.Environ(), EngineEnv(e))
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		return cmd
	})
	return nil
}

func supervise(ctx context.Context, command func() *exec.Cmd) {
	counts := make(chan int, 1)
	counts <- 0
	for failures := range counts {
		if ctx.Err() != nil {
			return
		}
		next, again := runOnce(ctx, command, failures)
		if !again {
			return
		}
		counts <- next
	}
}

func runOnce(ctx context.Context, command func() *exec.Cmd, failures int) (int, bool) {
	cmd := command()
	started := time.Now()
	cancelled := runUntilDone(ctx, cmd)
	if cancelled {
		return failures, false
	}
	next := failuresAfter(failures, time.Since(started))
	slog.Warn("content engine: stopped; starting again", "inSeconds", RestartDelay(next).Seconds())
	return next, waitFor(ctx, RestartDelay(next))
}

func runUntilDone(ctx context.Context, cmd *exec.Cmd) (cancelled bool) {
	if err := cmd.Start(); err != nil {
		return false
	}
	done := make(chan struct{})
	go func() {
		if err := cmd.Wait(); err != nil {
			slog.Warn("content engine: exited", "error", err.Error())
		}
		close(done)
	}()
	select {
	case <-ctx.Done():
		_ = cmd.Process.Signal(os.Interrupt)
		<-done
		return true
	case <-done:
		return false
	}
}

func waitFor(ctx context.Context, delay time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(delay):
		return true
	}
}

func editorProxy(base, key string) http.Handler {
	target, _ := url.Parse(base)
	keyed := key != ""
	return &httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
		pr.SetURL(target)
		pr.Out.Host = pr.In.Host
		maps.Copy(pr.Out.Header, forwarded(pr.In.Header))
		pr.Out.Header.Del(contentKeyHeader)
		if keyed {
			pr.Out.Header.Set(contentKeyHeader, key)
		}
	}, ErrorHandler: editorUnavailable}
}

func editorUnavailable(w http.ResponseWriter, _ *http.Request, _ error) {
	w.Header().Set("content-type", "application/json")
	w.Header().Set("retry-after", "5")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write(ErrorBody("CMS_UNAVAILABLE", "The site editor is starting.", "Try again in a few seconds."))
}
