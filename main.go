package main

import (
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Config struct {
	Port         string
	Root         string
	Name         string
	Content      string
	CMSPort      string
	DraftsAtSite bool
	Develop      bool
}

func configFrom(getenv func(string) string, args []string) Config {
	or := func(v, d string) string { return pick(v != "", v, d) }
	cmsPort := or(getenv("CMS_PORT"), "9100")
	return Config{
		Port:         or(getenv("PORT"), "8080"),
		Root:         ".",
		Name:         or(getenv("WHISK_APP_NAME"), "Website"),
		Content:      or(contentURL(getenv), "http://127.0.0.1:"+cmsPort),
		CMSPort:      pick(contentURL(getenv) == "", cmsPort, ""),
		DraftsAtSite: getenv("WHISK_CONTENT_URL") != "",
		Develop:      some(args, func(a string) bool { return a == "--develop" }),
	}
}

type server struct {
	cfg        Config
	site       Site
	theme      func() (Theme, error)
	content    Content
	db         *pgxpool.Pool
	editor     http.Handler
	engineHere bool
	robots     string
}

func requestOf(r *http.Request) Request {
	h := maps.Collect(func(yield func(string, string) bool) {
		for _, k := range slices.Sorted(maps.Keys(r.Header)) {
			if !yield(strings.ToLower(k), strings.Join(r.Header[k], ",")) {
				return
			}
		}
		yield("host", r.Host)
	})
	return Request{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Headers: h}
}

func origin(r *http.Request) string {
	proto := r.Header.Get("x-forwarded-proto")
	return pick(proto == "", "http", proto) + "://" + r.Host
}

func askerOf(req Request, preview bool) Asker {
	return Asker{Preview: preview, Identity: req.Headers}
}

func migrating(args []string) bool { return len(args) > 1 && args[1] == "migrate" }

type refusal struct {
	status  int
	code    string
	message string
	fix     string
}

func formRefused(readErr error, size int, fields map[string]any, parsed, hasDB bool) *refusal {
	switch {
	case readErr != nil:
		return &refusal{http.StatusBadRequest, "INVALID_REQUEST", "The form could not be read.", "Send the form again."}
	case size > formLimit:
		return &refusal{http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "The form was too large.", "Send less than 64 KB; attach large files by email instead."}
	case !parsed:
		return &refusal{http.StatusBadRequest, "INVALID_REQUEST", "The form could not be read.", "Post the form's fields as a form or as a JSON object."}
	case !AnyFilled(fields):
		return &refusal{http.StatusBadRequest, "INVALID_REQUEST", "The form was empty.", "Fill in at least one field."}
	case !hasDB:
		return &refusal{http.StatusServiceUnavailable, "NOT_READY", "Forms are not connected to a database here.", "Set DATABASE_URL."}
	}
	return nil
}

const formLimit = 64 << 10

func unready(database, engine error) string {
	return strings.Join(keepMap([]struct {
		part string
		err  error
	}{{"database: ", database}, {"content engine: ", engine}}, func(c struct {
		part string
		err  error
	}) (string, bool) {
		if c.err == nil {
			return "", false
		}
		return c.part + c.err.Error(), true
	}), "; ")
}

func staticHeaders(f StaticFile, v FileVariant) map[string]string {
	all := map[string]string{"content-type": pick(v.Type != "", v.Type, f.Type), "cache-control": f.Cache, "content-encoding": v.Encoding, "vary": v.Vary}
	return maps.Collect(func(yield func(string, string) bool) {
		for _, k := range slices.Sorted(maps.Keys(all)) {
			if value := all[k]; value != "" && !yield(k, value) {
				return
			}
		}
	})
}

func sitemapEntries(pages []ContentPage) []SitemapEntry {
	return mapOf(pages, func(p ContentPage) SitemapEntry { return SitemapEntry{Path: p.Path, Updated: p.UpdatedAt} })
}

func otherAddress(found bool, path string) (string, bool) {
	other, has := OtherForm(path)
	return other, !found && has
}

const oneMomentPage = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta http-equiv="refresh" content="15"><title>One moment</title><style>body{font:16px/1.5 system-ui,sans-serif;margin:0;display:grid;place-items:center;min-height:100vh;padding:16px;text-align:center}</style></head><body><main><h1>One moment</h1><p>This page tries again by itself.</p><p><a href="/">Home</a></p></main></body></html>`

const formEntries = `create table if not exists form_entries (
  id bigint generated always as identity primary key,
  form text not null,
  page text,
  data jsonb not null,
  created_at timestamptz not null default now()
)`

func previewing(staff bool, asked string) bool { return staff && asked == "1" }
