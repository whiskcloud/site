package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
)

var fileTypes = map[string]string{
	".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8",
	".css": "text/css; charset=utf-8", ".svg": "image/svg+xml", ".png": "image/png",
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".avif": "image/avif",
	".gif": "image/gif", ".ico": "image/x-icon", ".woff": "font/woff", ".woff2": "font/woff2",
	".json": "application/json", ".webmanifest": "application/manifest+json",
	".txt": "text/plain; charset=utf-8", ".map": "application/json", ".xml": "application/xml",
	".pdf": "application/pdf", ".ttf": "font/ttf", ".otf": "font/otf", ".mp4": "video/mp4",
	".webm": "video/webm", ".mp3": "audio/mpeg", ".html": "text/html; charset=utf-8",
}

type StaticFile struct {
	File  string
	Ext   string
	Type  string
	Cache string
}

func StaticFileFor(root, urlPath string) (StaticFile, bool) {
	decoded, err := url.PathUnescape(urlPath)
	if err != nil || !strings.HasPrefix(decoded, "/") || strings.Contains(decoded, "\x00") ||
		some(strings.Split(decoded, "/"), func(p string) bool { return p == ".." || strings.HasPrefix(p, ".") }) {
		return StaticFile{}, false
	}
	ext := strings.ToLower(path.Ext(decoded))
	typ, ok := fileTypes[ext]
	if !ok {
		return StaticFile{}, false
	}
	return StaticFile{File: strings.TrimSuffix(root, "/") + decoded, Ext: ext, Type: typ, Cache: cacheFor(typ)}, true
}

func cacheFor(typ string) string {
	if some([]string{"image/", "font/", "video/", "audio/", "application/pdf"}, func(p string) bool { return strings.HasPrefix(typ, p) }) {
		return "public, max-age=86400, stale-while-revalidate=604800"
	}
	return "public, max-age=3600, stale-while-revalidate=86400"
}

func Accepts(header, token string) bool {
	return some(strings.Split(header, ","), func(part string) bool {
		bits := strings.Split(strings.ToLower(strings.TrimSpace(part)), ";")
		if strings.TrimSpace(bits[0]) != token {
			return false
		}
		q, ok := find(mapOf(bits[1:], strings.TrimSpace), func(p string) bool { return strings.HasPrefix(p, "q=") })
		if !ok {
			return true
		}
		n, err := strconv.ParseFloat(q[2:], 64)
		return err == nil && n > 0
	})
}

type FileVariant struct {
	File     string
	Type     string
	Encoding string
	Vary     string
}

func FileVariantFor(f StaticFile, accept, acceptEncoding string, has func(string) bool) FileVariant {
	if f.Ext == ".png" || f.Ext == ".jpg" || f.Ext == ".jpeg" {
		switch {
		case !has(f.File + ".webp"):
			return FileVariant{File: f.File}
		case Accepts(accept, "image/webp"):
			return FileVariant{File: f.File + ".webp", Type: "image/webp", Vary: "Accept"}
		default:
			return FileVariant{File: f.File, Vary: "Accept"}
		}
	}
	for _, enc := range [][2]string{{"br", ".br"}, {"gzip", ".gz"}} {
		if Accepts(acceptEncoding, enc[0]) && has(f.File+enc[1]) {
			return FileVariant{File: f.File + enc[1], Encoding: enc[0], Vary: "Accept-Encoding"}
		}
	}
	if has(f.File+".br") || has(f.File+".gz") {
		return FileVariant{File: f.File, Vary: "Accept-Encoding"}
	}
	return FileVariant{File: f.File}
}

type Redirect struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Status int    `json:"status"`
}

func redirectHit(list []Redirect, p, query string) (Redirect, bool) {
	if hit, ok := find(list, func(r Redirect) bool { return query != "" && r.From == p+"?"+query }); ok {
		return hit, true
	}
	return find(list, func(r Redirect) bool { return r.From == p })
}

func RedirectFor(list []Redirect, p, query string) (Redirect, bool) {
	hit, ok := redirectHit(list, p, query)
	switch {
	case !ok:
		return Redirect{}, false
	case hit.Status == 410:
		return Redirect{From: hit.From, Status: 410}, true
	case hit.To == "":
		return Redirect{}, false
	case hit.Status == 302 || hit.Status == 307 || hit.Status == 308:
		return hit, true
	}
	return Redirect{From: hit.From, To: hit.To, Status: 301}, true
}

func ParseRedirects(data []byte) []Redirect {
	var list []Redirect
	if json.Unmarshal(data, &list) != nil {
		return nil
	}
	return list
}

func ParseSitemaps(data []byte) []string {
	var list []any
	if json.Unmarshal(data, &list) != nil {
		return nil
	}
	return mapOf(filter(list, func(v any) bool { _, ok := v.(string); return ok }), func(v any) string { return v.(string) })
}

func IsSitemap(aliases []string, p string) bool {
	return p == "/sitemap.xml" || some(aliases, func(a string) bool { return a == p })
}

func formFields(contentType string, body []byte, q url.Values, err error) (map[string]any, bool) {
	if strings.Contains(contentType, "application/json") {
		return jsonFields(body)
	}
	if err != nil {
		return nil, false
	}
	return maps.Collect(func(yield func(string, any) bool) {
		for _, k := range slices.Sorted(maps.Keys(q)) {
			if !yield(k, q[k][0]) {
				return
			}
		}
	}), true
}

func jsonFields(body []byte) (map[string]any, bool) {
	var out map[string]any
	if json.Unmarshal(body, &out) != nil || out == nil {
		return nil, false
	}
	return out, true
}

func AnyFilled(fields map[string]any) bool {
	for _, v := range fields {
		if v != nil && strings.TrimSpace(fmt.Sprint(v)) != "" {
			return true
		}
	}
	return false
}

func sentNowhere(name string) string { return "/?sent=" + url.QueryEscape(name) }

func formReturn(referer, path string, q url.Values, name string) string {
	if referer == "" || strings.HasPrefix(path, "//") || path == "" {
		return sentNowhere(name)
	}
	return path + "?" + marked(q, name).Encode()
}

func marked(q url.Values, name string) url.Values {
	return maps.Collect(func(yield func(string, []string) bool) {
		for _, k := range slices.Sorted(maps.Keys(q)) {
			if !yield(k, q[k]) {
				return
			}
		}
		yield("sent", []string{name})
	})
}

func ErrorBody(code, message, fix string) []byte {
	b, _ := json.Marshal(map[string]map[string]string{"error": {"code": code, "message": message, "fix": fix}})
	return b
}

type SitemapEntry struct {
	Path    string
	Updated string
}

func sitemapXML(origin string, entries []SitemapEntry) string {
	lines := mapOf(entries, func(e SitemapEntry) string {
		return "<url><loc>" + xmlEscape(origin+e.Path) + "</loc>" + e.Updated + "</url>"
	})
	return strings.Join(slices.Concat([]string{`<?xml version="1.0" encoding="UTF-8"?>`, `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`}, lines, []string{"</urlset>", ""}), "\n")
}

func xmlEscape(s string) string {
	amp := strings.ReplaceAll(s, "&", "&amp;")
	lt := strings.ReplaceAll(amp, "<", "&lt;")
	gt := strings.ReplaceAll(lt, ">", "&gt;")
	return strings.ReplaceAll(gt, `"`, "&quot;")
}

func LocalPath(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.ContainsAny(p, "\\\r\n") {
		return "/"
	}
	return p
}
