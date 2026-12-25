//purity:shell

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

func NewHTTPContent(base string, atSite bool, key string) *HTTPContent {
	c := &HTTPContent{Base: strings.TrimSuffix(base, "/"), DraftsAtSite: atSite, Key: key, Client: &http.Client{Timeout: 5 * time.Second}, Now: time.Now}
	c.kept.Store(&Kept{})
	return c
}

func (c *HTTPContent) ask(ctx context.Context, a Asker, p string, q url.Values) ([]byte, error) {
	to, err := questionFor(c.Base, c.DraftsAtSite, c.Key, a, p, q)
	if err != nil {
		return nil, err
	}
	now := c.Now()
	recent, usable := c.kept.Load().published(to.url, now, fresh, a.Preview)
	if usable {
		return recent, nil
	}
	body, err := c.fetch(ctx, to.headers, to.url)
	if err != nil {
		return c.kept.Load().standingIn(to.url, now, a.Preview, err)
	}
	return c.answeredNow(a, to.url, body, now), nil
}

func (c *HTTPContent) answeredNow(a Asker, key string, body []byte, now time.Time) []byte {
	if !a.Preview {
		c.keep(key, body, now)
	}
	return body
}

func (c *HTTPContent) keep(key string, body []byte, now time.Time) {
	was := c.kept.Load()
	next := was.Keep(key, body, now)
	swapped := c.kept.CompareAndSwap(was, &next)
	if !swapped {
		c.keep(key, body, now)
	}
}

func (c *HTTPContent) fetch(ctx context.Context, headers map[string]string, u string) ([]byte, error) {
	within, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(within, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if err := answered(res.StatusCode); err != nil {
		return nil, err
	}
	var raw json.RawMessage
	decoder := json.NewDecoder(res.Body)
	if err := decoder.Decode(&raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func (c *HTTPContent) pagesAt(ctx context.Context, a Asker, p string) (ContentPage, bool, error) {
	got, err := decode[list[ContentPage]](c.ask(ctx, a, "pages", url.Values{"where[path][equals]": {p}, "depth": {"2"}, "limit": {"10"}}))
	if err != nil {
		return ContentPage{}, false, err
	}
	page, ok := ForSite(got.Docs, a.Market)
	return page, ok, nil
}

func (c *HTTPContent) PageAt(ctx context.Context, a Asker, p string) (ContentPage, bool, error) {
	page, ok, err := c.pagesAt(ctx, a, p)
	if err != nil {
		return ContentPage{}, false, err
	}
	if ok {
		return page, true, nil
	}
	enc, differs := EncodedForm(p)
	if differs {
		return c.pagesAt(ctx, a, enc)
	}
	return ContentPage{}, false, nil
}

func (c *HTTPContent) Menus(ctx context.Context, a Asker) Menus {
	m, err := decode[Menus](c.ask(ctx, a, "globals/menus", url.Values{"depth": {"0"}}))
	if err != nil {
		return Menus{}
	}
	return m
}

func (c *HTTPContent) listedFrom(ctx context.Context, a Asker, n int) ([]ContentPage, error) {
	q := url.Values{"select[path]": {"true"}, "select[noindex]": {"true"}, "select[market]": {"true"}, "select[updatedAt]": {"true"},
		"depth": {"0"}, "limit": {"200"}, "page": {strconv.Itoa(n)}, "sort": {"path"}}
	got, err := decode[list[ContentPage]](c.ask(ctx, a, "pages", q))
	if err != nil {
		return nil, err
	}
	done := lastPage(n, got.HasNextPage)
	if done {
		return got.Docs, nil
	}
	rest, err := c.listedFrom(ctx, a, n+1)
	if err != nil {
		return nil, err
	}
	return slices.Concat(got.Docs, rest), nil
}

func (c *HTTPContent) Listed(ctx context.Context, a Asker) ([]ContentPage, error) {
	all, err := c.listedFrom(ctx, a, 1)
	if err != nil {
		return nil, err
	}
	return ListedForSite(all, a.Market), nil
}

func (c *HTTPContent) ProductPage(ctx context.Context, a Asker, handle string) (ProductPage, bool, error) {
	got, err := decode[list[ProductPage]](c.ask(ctx, a, "product-pages", url.Values{"where[handle][equals]": {handle}, "depth": {"2"}, "limit": {"1"}}))
	if err != nil {
		return ProductPage{}, false, err
	}
	doc, ok := find(got.Docs, anyDoc[ProductPage])
	return doc, ok, nil
}
