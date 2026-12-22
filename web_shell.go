//purity:shell

package main

import (
	"net/url"
	"time"
)

func FormFields(contentType string, body []byte) (map[string]any, bool) {
	q, err := url.ParseQuery(string(body))
	return formFields(contentType, body, q, err)
}

func FormReturn(referer, name string) string {
	u, err := url.Parse(referer)
	if err != nil {
		return sentNowhere(name)
	}
	return formReturn(referer, u.Path, u.Query(), name)
}

func SitemapXML(origin string, entries []SitemapEntry) string {
	return sitemapXML(origin, mapOf(entries, func(e SitemapEntry) SitemapEntry {
		return SitemapEntry{Path: e.Path, Updated: lastModified(e.Updated)}
	}))
}

func lastModified(updated string) string {
	t, err := time.Parse(time.RFC3339Nano, updated)
	if err != nil {
		return ""
	}
	return "<lastmod>" + t.UTC().Format("2006-01-02T15:04:05.000Z") + "</lastmod>"
}
