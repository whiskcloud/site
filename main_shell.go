//purity:shell

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error("the server stopped", "error", err.Error())
		os.Exit(1)
	}
}

func run() error {
	cfg := configFrom(os.Getenv, os.Args[1:])
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	migrates := migrating(os.Args)
	if migrates {
		return migrate(ctx, os.Getenv("DATABASE_URL"))
	}
	return serveSite(ctx, cfg)
}

func serveSite(ctx context.Context, cfg Config) error {
	at := func(f string) string { return filepath.Join(cfg.Root, f) }
	key, err := startEditor(ctx, cfg)
	if err != nil {
		return err
	}
	themes, err := themeSource(cfg.Develop, at("theme"))
	if err != nil {
		return fmt.Errorf("the theme does not parse: %w", err)
	}
	site := siteAt(at)
	content := NewHTTPContent(cfg.Content, cfg.DraftsAtSite, key)
	editor := editorProxy(cfg.Content, key)
	robots := string(fileOrNothing(at("robots.txt")))
	db, err := openDB(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	if db != nil {
		defer db.Close()
	}
	s := &server{cfg: cfg, site: site, theme: themes, content: content, db: db, editor: editor, engineHere: given(key), robots: robots}

	slog.Info("listening", "port", cfg.Port, "content", cfg.Content, "engineHere", given(key))
	return serve(ctx, ":"+cfg.Port, withHealth(s, s.ready))
}

func themeSource(develop bool, dir string) (func() (Theme, error), error) {
	load := func() (Theme, error) { return LoadTheme(os.DirFS(dir), "site.css", nil) }
	theme, err := load()
	if err != nil {
		return nil, err
	}
	return pick(develop, load, func() (Theme, error) { return theme, nil }), nil
}

func siteAt(at func(string) string) Site {
	return Site{
		Redirects: ParseRedirects(fileOrNothing(at("redirects.json"))),
		Sitemaps:  ParseSitemaps(fileOrNothing(at("sitemaps.json"))),
		Public:    at("public"),
		Has:       isFile,
	}
}

func fileOrNothing(f string) []byte {
	b, _ := os.ReadFile(f)
	return b
}

func newServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 150 * time.Second}
}

func serve(ctx context.Context, addr string, handler http.Handler) error {
	srv := newServer(addr, handler)
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shut)
	}()
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func startEditor(ctx context.Context, cfg Config) (string, error) {
	elsewhere := cfg.CMSPort == ""
	if elsewhere {
		return "", nil
	}
	key, err := newKey()
	if err != nil {
		return "", err
	}
	if err := runEngine(ctx, engineFor(os.Getenv, cfg.Root, cfg.CMSPort, key), cfg.Root); err != nil {
		return "", err
	}
	return key, nil
}

func openDB(ctx context.Context, url string) (*pgxpool.Pool, error) {
	unset := url == ""
	if unset {
		return nil, nil
	}
	pc, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("DATABASE_URL: %w", err)
	}
	pc.MaxConns = 3
	pc.ConnConfig.ConnectTimeout = 5 * time.Second
	return pgxpool.NewWithConfig(ctx, pc)
}

func isFile(f string) bool {
	st, err := os.Stat(f)
	return err == nil && st.Mode().IsRegular()
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	req := requestOf(r)
	a := Decide(s.site, req)
	switch a.Kind {
	case Health:
		s.ready(w, r)
	case Form:
		s.form(w, r, a.Form)
	case Go:
		w.Header().Set("cache-control", "no-store")
		http.Redirect(w, r, a.Location, http.StatusFound)
	case Editor:
		s.editor.ServeHTTP(w, r)
	case Moved:
		moved(w, r, a.Moved)
	case Static:
		s.static(w, r, a.File)
	case Sitemap:
		s.sitemap(w, r, req)
	case Robots:
		w.Header().Set("content-type", "text/plain; charset=utf-8")
		w.Header().Set("cache-control", "public, max-age=3600")
		_, _ = io.WriteString(w, RobotsTxt(origin(r), s.robots))
	case Page:
		s.page(w, r, req)
	}
}

func moved(w http.ResponseWriter, r *http.Request, m Redirect) {
	w.Header().Set("cache-control", "public, max-age=300")
	switch m.Status {
	case http.StatusGone:
		w.Header().Set("content-type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusGone)
		_, _ = io.WriteString(w, "This page has been removed.")
	default:
		http.Redirect(w, r, m.To, m.Status)
	}
}

func writeError(w http.ResponseWriter, status int, code, message, fix string) {
	w.Header().Set("content-type", "application/json")
	w.Header().Set("cache-control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(ErrorBody(code, message, fix))
}

func (s *server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	database := s.pingDatabase(ctx)
	failed := unready(database, s.askEngine(ctx))
	healthy := failed == ""
	if !healthy {
		w.Header().Set("retry-after", "5")
		writeError(w, http.StatusServiceUnavailable, "NOT_READY", "Not ready: "+failed+".", "Wait for the database and the content engine to start.")
		return
	}
	w.Header().Set("content-type", "application/json")
	w.Header().Set("cache-control", "no-store")
	_, _ = io.WriteString(w, `{"ok":true}`)
}

func (s *server) pingDatabase(ctx context.Context) error {
	if s.db == nil {
		return errors.New("DATABASE_URL is not set")
	}
	return s.db.Ping(ctx)
}

func (s *server) askEngine(ctx context.Context) error {
	if !s.engineHere {
		return nil
	}
	_, err := s.content.Listed(ctx, Asker{})
	return err
}

func (s *server) form(w http.ResponseWriter, r *http.Request, name string) {
	body, err := io.ReadAll(io.LimitReader(r.Body, formLimit+1))
	fields, ok := FormFields(r.Header.Get("content-type"), body)
	refused := formRefused(err, len(body), fields, ok, s.db != nil)
	if refused != nil {
		writeError(w, refused.status, refused.code, refused.message, refused.fix)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	referer := r.Header.Get("referer")
	if _, err := s.db.Exec(ctx, "insert into form_entries (form, page, data) values ($1, $2, $3)", name, pick[any](referer == "", nil, referer), fields); err != nil {
		slog.Error("form entry not kept", "form", name, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "NOT_READY", "The form could not be kept just now.", "Send it again in a moment.")
		return
	}
	http.Redirect(w, r, FormReturn(referer, name), http.StatusSeeOther)
}

func (s *server) static(w http.ResponseWriter, r *http.Request, f StaticFile) {
	v := FileVariantFor(f, r.Header.Get("accept"), r.Header.Get("accept-encoding"), isFile)
	file, err := os.Open(v.File)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	h := w.Header()
	for k, value := range staticHeaders(f, v) {
		h.Set(k, value)
	}
	if st, err := file.Stat(); err == nil {
		h.Set("content-length", fmt.Sprint(st.Size()))
	}
	switch r.Method {
	case http.MethodHead:
	default:
		_, _ = io.Copy(w, file)
	}
}

func (s *server) sitemap(w http.ResponseWriter, r *http.Request, req Request) {
	pages, err := s.content.Listed(r.Context(), askerOf(req, false))
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "CMS_UNAVAILABLE", "The site's pages could not be listed just now.", "Try again in a few seconds.")
		return
	}
	w.Header().Set("content-type", "application/xml; charset=utf-8")
	w.Header().Set("cache-control", "public, max-age=3600")
	_, _ = io.WriteString(w, SitemapXML(origin(r), sitemapEntries(pages)))
}

func (s *server) page(w http.ResponseWriter, r *http.Request, req Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.read(w, r, req)
	default:
		w.Header().Set("allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "INVALID_REQUEST", "A page is only read.", "Use GET.")
	}
}

func (s *server) read(w http.ResponseWriter, r *http.Request, req Request) {
	staff := IsStaff(req.Headers)
	ask := askerOf(req, previewing(staff, r.URL.Query().Get("preview")))
	theme, err := s.theme()
	if err != nil {
		s.oneMoment(w, err)
		return
	}
	found, ok, err := s.content.PageAt(r.Context(), ask, req.Path)
	if err != nil {
		s.oneMoment(w, err)
		return
	}
	if there, moved := s.otherPage(r.Context(), ask, ok, req.Path); moved {
		w.Header().Set("location", LocalPath(there.Path)+withMark(req.Query))
		w.WriteHeader(http.StatusMovedPermanently)
		return
	}
	menus := s.content.Menus(r.Context(), ask)
	view := PageView(s.cfg.Name, origin(r), req, menus, found, ok, ask.Preview, time.Now().Year())
	view.CSS = theme.CSS()
	body, err := theme.Render("site", view)
	if err != nil {
		s.oneMoment(w, err)
		return
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	w.Header().Set("cache-control", pick(staff, "private, no-store", "public, max-age=300"))
	w.WriteHeader(view.Status)
	send(w, r, body)
}

func send(w http.ResponseWriter, r *http.Request, body []byte) {
	switch r.Method {
	case http.MethodHead:
	default:
		_, _ = w.Write(body)
	}
}

func (s *server) otherPage(ctx context.Context, ask Asker, found bool, path string) (ContentPage, bool) {
	other, elsewhere := otherAddress(found, path)
	if !elsewhere {
		return ContentPage{}, false
	}
	there, ok, _ := s.content.PageAt(ctx, ask, other)
	return there, ok
}

func (s *server) oneMoment(w http.ResponseWriter, err error) {
	slog.Error("page failed", "error", err.Error())
	w.Header().Set("content-type", "text/html; charset=utf-8")
	w.Header().Set("cache-control", "no-store")
	w.Header().Set("retry-after", "15")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = io.WriteString(w, oneMomentPage)
}

func withHealth(h http.Handler, ready http.HandlerFunc) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health/ready", ready)
	mux.Handle("/", h)
	return mux
}

func migrate(ctx context.Context, url string) error {
	unset := url == ""
	if unset {
		return errors.New("DATABASE_URL is not set: run the migrate step with whisk dev or whisk deploy, which set it")
	}
	within, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	db, err := pgxpool.New(within, url)
	if err != nil {
		return err
	}
	defer db.Close()
	_, failed := db.Exec(within, formEntries)
	return failed
}
