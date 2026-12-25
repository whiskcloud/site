package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

type Block = map[string]any

type Media struct {
	URL      string `json:"url"`
	Alt      string `json:"alt"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	MimeType string `json:"mimeType"`
}

type ContentPage struct {
	ID          json.Number `json:"id"`
	Title       string      `json:"title"`
	SearchTitle string      `json:"searchTitle"`
	Path        string      `json:"path"`
	Description string      `json:"description"`
	Image       any         `json:"image"`
	Noindex     bool        `json:"noindex"`
	Head        string      `json:"head"`
	Layout      []Block     `json:"layout"`
	Market      string      `json:"market"`
	UpdatedAt   string      `json:"updatedAt"`
}

type Link struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

type MenuItem struct {
	Label    string     `json:"label"`
	URL      string     `json:"url"`
	Children []MenuItem `json:"children"`
}

type Menus struct {
	Name    string     `json:"name"`
	Header  []MenuItem `json:"header"`
	Columns []struct {
		Heading string `json:"heading"`
		Links   []Link `json:"links"`
	} `json:"columns"`
	Note                string `json:"note"`
	ProductsTitle       string `json:"productsTitle"`
	ProductsDescription string `json:"productsDescription"`
	Categories          []struct {
		Handle      string `json:"handle"`
		SearchTitle string `json:"searchTitle"`
		Description string `json:"description"`
	} `json:"categories"`
}

type ProductPage struct {
	Handle      string  `json:"handle"`
	Layout      []Block `json:"layout"`
	SearchTitle string  `json:"searchTitle"`
	Description string  `json:"description"`
	Canonical   string  `json:"canonical"`
}

type Asker struct {
	Preview  bool
	Identity map[string]string
	Market   string
}

type Content interface {
	PageAt(ctx context.Context, a Asker, path string) (ContentPage, bool, error)
	Menus(ctx context.Context, a Asker) Menus
	Listed(ctx context.Context, a Asker) ([]ContentPage, error)
	ProductPage(ctx context.Context, a Asker, handle string) (ProductPage, bool, error)
}

var identityHeaders = []string{"x-whisk-user-id", "x-whisk-email", "x-whisk-name", "x-whisk-audience", "x-whisk-roles"}

const (
	fresh     = 15 * time.Second
	stale     = 24 * time.Hour
	keptLimit = 500
)

type kept struct {
	body []byte
	at   time.Time
}

type Kept struct {
	answers map[string]kept
	order   []string
}

func (k Kept) Keep(key string, body []byte, now time.Time) Kept {
	all := slices.Concat(filter(k.order, func(s string) bool { return s != key }), []string{key})
	order := all[max(0, len(all)-keptLimit):]
	answers := maps.Collect(func(yield func(string, kept) bool) {
		for _, o := range order {
			if !yield(o, k.answers[o]) {
				return
			}
		}
		yield(key, kept{body: body, at: now})
	})
	return Kept{answers: answers, order: order}
}

func (k Kept) Within(key string, now time.Time, age time.Duration) ([]byte, bool) {
	a, ok := k.answers[key]
	if !ok || now.Sub(a.at) >= age {
		return nil, false
	}
	return a.body, true
}

type HTTPContent struct {
	Base         string
	DraftsAtSite bool
	Key          string
	Client       *http.Client
	Now          func() time.Time
	kept         atomic.Pointer[Kept]
}

func DraftsVia(base string, atSite bool, key string, a Asker) (to string, headers map[string]string, ok bool) {
	switch {
	case !a.Preview:
		return base, nil, true
	case !atSite:
		return base, draftHeaders(key, a.Identity), true
	}
	host := a.Identity["host"]
	if host == "" || strings.ContainsAny(host, "/@?#\\ ") {
		return "", nil, false
	}
	return "https://" + host, pick(a.Identity["cookie"] != "", map[string]string{"cookie": a.Identity["cookie"]}, map[string]string{}), true
}

func draftHeaders(key string, identity map[string]string) map[string]string {
	return maps.Collect(func(yield func(string, string) bool) {
		for _, k := range identityHeaders {
			if v := identity[k]; v != "" && !yield(k, v) {
				return
			}
		}
		if key != "" {
			yield(strings.ToLower(contentKeyHeader), key)
		}
	})
}

type question struct {
	url     string
	headers map[string]string
}

func questionFor(base string, atSite bool, key string, a Asker, p string, q url.Values) (question, error) {
	asked := drafted(q, a.Preview)
	to, headers, ok := DraftsVia(base, atSite, key, a)
	if !ok {
		return question{}, errors.New("a draft was asked for with no site address to ask it at")
	}
	return question{url: to + "/cms/api/" + p + "?" + asked.Encode(), headers: headers}, nil
}

func drafted(q url.Values, preview bool) url.Values {
	if !preview {
		return q
	}
	return maps.Collect(func(yield func(string, []string) bool) {
		for _, k := range slices.Sorted(maps.Keys(q)) {
			if !yield(k, q[k]) {
				return
			}
		}
		yield("draft", []string{"true"})
	})
}

func (k Kept) published(key string, now time.Time, age time.Duration, preview bool) ([]byte, bool) {
	body, ok := k.Within(key, now, age)
	return body, ok && !preview
}

func answered(status int) error {
	if status != http.StatusOK {
		return fmt.Errorf("the content engine answered %d", status)
	}
	return nil
}

func decode[T any](body []byte, err error) (T, error) {
	var v T
	if err != nil {
		return v, err
	}
	failed := json.Unmarshal(body, &v)
	return v, failed
}

func lastPage(n int, more bool) bool { return !more || n >= 50 }

type list[T any] struct {
	Docs        []T  `json:"docs"`
	HasNextPage bool `json:"hasNextPage"`
}

func ForSite(docs []ContentPage, market string) (ContentPage, bool) {
	if p, ok := find(docs, func(d ContentPage) bool { return market != "" && d.Market == market }); ok {
		return p, true
	}
	return find(docs, func(d ContentPage) bool { return d.Market == "" })
}

func ListedForSite(docs []ContentPage, market string) []ContentPage {
	paths := uniq(mapOf(docs, func(d ContentPage) string { return d.Path }))
	return keepMap(paths, func(p string) (ContentPage, bool) {
		d, ok := ForSite(filter(docs, func(d ContentPage) bool { return d.Path == p }), market)
		return d, ok && !d.Noindex
	})
}

func OtherForm(p string) (string, bool) {
	switch {
	case p == "/":
		return "", false
	case strings.HasSuffix(p, "/"):
		return strings.TrimSuffix(p, "/"), true
	}
	return p + "/", true
}

func EncodedForm(p string) (string, bool) {
	enc := (&url.URL{Path: p}).EscapedPath()
	return enc, enc != p
}

func PageTitle(p ContentPage, site string) string {
	switch {
	case strings.TrimSpace(p.SearchTitle) != "":
		return strings.TrimSpace(p.SearchTitle)
	case p.Path == "/" || p.Title == "":
		return site
	}
	return p.Title + " | " + site
}

func anyDoc[T any](T) bool { return true }

func (k Kept) standingIn(key string, now time.Time, preview bool, err error) ([]byte, error) {
	if old, ok := k.published(key, now, stale, preview); ok {
		return old, nil
	}
	return nil, err
}
