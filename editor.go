package main

import (
	"maps"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

const contentKeyHeader = "X-Whisk-Content-Key"

func contentURL(getenv func(string) string) string {
	return strings.TrimRight(pick(getenv("WHISK_CONTENT_URL") != "", getenv("WHISK_CONTENT_URL"), getenv("CMS_URL")), "/")
}

type Engine struct {
	Bin    string
	Listen string
	Key    string
}

func engineFor(getenv func(string) string, root, port, key string) Engine {
	// doctor: allow W020
	return Engine{Bin: pick(getenv("WHISK_CONTENT_ENGINE") != "", getenv("WHISK_CONTENT_ENGINE"), filepath.Join(root, "engine", "content")), Listen: "127.0.0.1:" + port, Key: key}
}

func EngineEnv(e Engine) []string {
	return []string{"WHISK_CONTENT_KEY=" + e.Key, "WHISK_CONTENT_LISTEN=" + e.Listen}
}

func RestartDelay(failures int) time.Duration {
	n := max(failures, 1)
	if n > 7 {
		return time.Minute
	}
	return min(time.Minute, time.Second<<(n-1))
}

func failuresAfter(failures int, ran time.Duration) int {
	return pick(ran > 2*time.Minute, 1, failures+1)
}

func forwarded(in http.Header) http.Header {
	return maps.Collect(func(yield func(string, []string) bool) {
		for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"} {
			if v := in.Values(h); len(v) > 0 && !yield(h, v) {
				return
			}
		}
	})
}
