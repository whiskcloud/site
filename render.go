package main

import (
	"html/template"
	"net/http"
	"net/url"
	"strings"
)

type View struct {
	Name        string
	Title       string
	Description string
	Canonical   string
	Image       string
	Noindex     bool
	Head        template.HTML
	Preview     bool
	Status      int
	Menus       Menus
	Page        ContentPage
	Sent        string
	Year        int
	CSS         template.CSS
}

func viewOf(name, origin, path, sent string, menus Menus, p ContentPage, found, preview bool, year int) View {
	site := pick(strings.TrimSpace(menus.Name) != "", strings.TrimSpace(menus.Name), name)
	v := View{Name: site, Menus: menus, Page: p, Preview: preview, Year: year, Status: http.StatusOK, Canonical: origin + path, Sent: sent}
	if !found {
		return missing(v, site)
	}
	return shown(v, p, site, preview)
}

func missing(v View, site string) View {
	return View{Name: v.Name, Menus: v.Menus, Page: v.Page, Preview: v.Preview, Year: v.Year, Canonical: v.Canonical, Sent: v.Sent,
		Status: http.StatusNotFound, Title: "Not found | " + site, Noindex: true}
}

func shown(v View, p ContentPage, site string, preview bool) View {
	return View{Name: v.Name, Menus: v.Menus, Page: v.Page, Preview: v.Preview, Year: v.Year, Status: v.Status, Canonical: v.Canonical, Sent: v.Sent,
		Title: PageTitle(p, site), Description: p.Description, Image: AsMedia(p.Image).URL, Noindex: p.Noindex || preview,
		// doctor: allow W097
		Head: template.HTML(p.Head)} //nolint:gosec
}

func PageView(name, origin string, req Request, menus Menus, p ContentPage, found, preview bool, year int) View {
	q, _ := url.ParseQuery(req.Query)
	return viewOf(name, origin, req.Path, q.Get("sent"), menus, p, found, preview, year)
}
