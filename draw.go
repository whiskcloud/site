package main

import (
	"fmt"
	"html/template"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

type Theme struct {
	tmpl *template.Template
	css  template.CSS
}

func (th Theme) CSS() template.CSS { return th.css }

type globbed struct {
	names []string
	err   error
}

func matched(found []globbed) ([]string, error) {
	if failed, ok := find(found, func(g globbed) bool { return g.err != nil }); ok {
		return nil, failed.err
	}
	return slices.Concat(mapOf(found, func(g globbed) []string { return g.names })...), nil
}

type BlockData struct {
	B     Block
	First bool
	View  any
}

func Funcs(draw func(name string, data any) (template.HTML, error)) template.FuncMap {
	return template.FuncMap{
		"draw": func(b Block, i int, v any) (template.HTML, error) {
			kind, _ := b["blockType"].(string)
			if !blockName.MatchString(kind) {
				return "", nil
			}
			return draw(path.Join("blocks", kind), BlockData{B: b, First: i == 0, View: v})
		},
		"part": func(name string, data any) (template.HTML, error) {
			if !blockName.MatchString(name) {
				return "", fmt.Errorf("no part %q", name)
			}
			return draw(path.Join("parts", name), data)
		},
		"page": func(name string, data any) (template.HTML, error) {
			if !blockName.MatchString(name) {
				return "", fmt.Errorf("no page %q", name)
			}
			return draw(path.Join("pages", name), data)
		},
		"dict": func(kv ...any) (map[string]any, error) {
			if len(kv)%2 != 0 {
				return nil, fmt.Errorf("dict takes pairs")
			}
			return pairs(kv), nil
		},
		"media":     AsMedia,
		"picture":   Picture,
		"img":       func(v any, width int, eager bool, class string) template.HTML { return Img(v, width, eager, class, "") },
		"imgSized":  Img,
		"hasPrefix": strings.HasPrefix,
		"pick": func(cond any, yes, no any) any {
			if truthy(cond) {
				return yes
			}
			return no
		},
		// doctor: allow W097
		"html":  func(s any) template.HTML { return template.HTML(str(s)) }, //nolint:gosec
		"lines": Lines,
		"tel":   Tel,
		"str":   str,
		"list":  asList,
		"embed": Embed,
		"cells": Cells,
		"add":   func(a, b int) int { return a + b },
	}
}

func pairs(kv []any) map[string]any {
	return maps.Collect(func(yield func(string, any) bool) {
		for i := range len(kv) / 2 {
			if !yield(str(kv[2*i]), kv[2*i+1]) {
				return
			}
		}
	})
}

type Video struct {
	Kind string
	Src  string
}

var (
	youTube = regexp.MustCompile(`^https://(?:www\.|m\.)?(?:youtube\.com/(?:watch\?(?:.*&)?v=|embed/|shorts/)|youtu\.be/)([A-Za-z0-9_-]{6,20})`)
	vimeo   = regexp.MustCompile(`^https://(?:www\.|player\.)?vimeo\.com/(?:video/)?([0-9]{4,12})`)
	file    = regexp.MustCompile(`^(?:https://[^\s"'<>]+|/[^\s"'<>]*)\.(?:mp4|webm|mov)(?:\?[^\s"'<>]*)?$`)
)

func Embed(v any) Video {
	u := strings.TrimSpace(str(v))
	if m := youTube.FindStringSubmatch(u); m != nil {
		return Video{"frame", "https://www.youtube-nocookie.com/embed/" + m[1]}
	}
	if m := vimeo.FindStringSubmatch(u); m != nil {
		return Video{"frame", "https://player.vimeo.com/video/" + m[1] + "?dnt=1"}
	}
	if file.MatchString(u) {
		return Video{"file", u}
	}
	return Video{}
}

func Cells(line string) []string { return mapOf(strings.Split(line, "|"), strings.TrimSpace) }

var blockName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,60}$`)

func str(v any) string {
	switch s := v.(type) {
	case nil:
		return ""
	case string:
		return s
	}
	return fmt.Sprint(v)
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case float64:
		return x != 0
	case int:
		return x != 0
	}
	return true
}

func AsMedia(v any) Media {
	m, ok := v.(map[string]any)
	if !ok {
		return Media{}
	}
	num := func(k string) int {
		f, _ := m[k].(float64)
		return int(f)
	}
	return Media{URL: str(m["url"]), Alt: str(m["alt"]), Width: num("width"), Height: num("height"), MimeType: str(m["mimeType"])}
}

type Pic struct {
	Src    string
	Srcset string
	Sizes  string
}

var widths = []int{160, 320, 480, 640, 800, 1200, 1600}

func Picture(u string, width int) Pic {
	at := strings.Index(u, "/.whisk/img/")
	switch {
	case u == "":
		return Pic{}
	case at < 0:
		return Pic{Src: u}
	}
	base, _, _ := strings.Cut(u[at:], "?")
	ws := slices.Sorted(slices.Values(uniq(slices.Concat(filter(widths, func(w int) bool { return w < width*2 }), []int{width, width * 2}))))
	return Pic{
		Src:    sized(base, width),
		Srcset: strings.Join(mapOf(ws, func(w int) string { return fmt.Sprintf("%s %dw", sized(base, w), w) }), ", "),
		Sizes:  fmt.Sprintf("%dpx", width),
	}
}

func sized(base string, w int) string { return fmt.Sprintf("%s?w=%d&format=auto", base, w) }

func ScaledHeight(m Media, width int) int {
	if m.Width == 0 || m.Height == 0 {
		return 0
	}
	return (width*m.Height + m.Width/2) / m.Width
}

func Lines(v any) []string {
	return filter(mapOf(strings.Split(strings.ReplaceAll(str(v), "\r\n", "\n"), "\n"), strings.TrimSpace), func(s string) bool { return s != "" })
}

func Tel(v any) template.URL {
	keep := strings.Map(func(r rune) rune {
		if r == '+' || (r >= '0' && r <= '9') {
			return r
		}
		return -1
	}, str(v))
	return template.URL("tel:" + keep) //nolint:gosec
}

func imgAttrs(v any, width int, eager bool, class, sizes string) ImgAttrs {
	m := mediaAt(v)
	pic := Picture(m.URL, width)
	if pic.Src == "" {
		return ImgAttrs{}
	}
	return ImgAttrs{
		Class: class, Src: pic.Src, Srcset: pic.Srcset, Sizes: pick(sizes != "", sizes, pic.Sizes), Alt: m.Alt,
		Width: width, Height: ScaledHeight(m, width), Loading: pick(eager, "eager", "lazy"), Priority: pick(eager, "high", "auto"),
	}
}

func mediaAt(v any) Media {
	if s, ok := v.(string); ok {
		return Media{URL: s}
	}
	return AsMedia(v)
}

type ImgAttrs struct {
	Class, Src, Srcset, Sizes, Alt string
	Width, Height                  int
	Loading, Priority              string
}

var imgTag = template.Must(template.New("img").Parse(`<img{{with .Class}} class="{{.}}"{{end}} src="{{.Src}}"` +
	`{{with .Srcset}} srcset="{{.}}"{{end}}{{with .Sizes}} sizes="{{.}}"{{end}} alt="{{.Alt}}" width="{{.Width}}"` +
	`{{with .Height}} height="{{.}}"{{end}} loading="{{.Loading}}" decoding="async" fetchpriority="{{.Priority}}">`))

func imgMarkup(src, drawn string, err error) template.HTML {
	if src == "" || err != nil {
		return ""
	}
	// doctor: allow W097
	return template.HTML(drawn) //nolint:gosec
}
