//purity:shell

package main

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"strings"
)

func LoadTheme(fsys fs.FS, css string, extra template.FuncMap) (Theme, error) {
	t := template.New("theme")
	t.Funcs(Funcs(drawsWith(t))).Funcs(extra).Option("missingkey=zero")
	found := mapOf([]string{"*.html", "blocks/*.html", "parts/*.html", "pages/*.html"}, func(pattern string) globbed {
		names, err := fs.Glob(fsys, pattern)
		return globbed{names, err}
	})
	files, err := matched(found)
	if err != nil {
		return Theme{}, err
	}
	for _, f := range files {
		src, err := fs.ReadFile(fsys, f)
		if err != nil {
			return Theme{}, err
		}
		if _, err := t.New(strings.TrimSuffix(f, ".html")).Parse(string(src)); err != nil {
			return Theme{}, fmt.Errorf("%s: %w", f, err)
		}
	}
	sheet, _ := fs.ReadFile(fsys, css)
	return Theme{tmpl: t, css: template.CSS(sheet)}, nil //nolint:gosec
}

func drawsWith(t *template.Template) func(name string, data any) (template.HTML, error) {
	return func(name string, data any) (template.HTML, error) {
		if t.Lookup(name) == nil {
			return "", nil
		}
		var b bytes.Buffer
		if err := t.ExecuteTemplate(&b, name, data); err != nil {
			return "", err
		}
		// doctor: allow W097
		return template.HTML(b.String()), nil //nolint:gosec
	}
}

func (th Theme) Render(name string, data any) ([]byte, error) {
	var b bytes.Buffer
	if err := th.tmpl.ExecuteTemplate(&b, name, data); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func Img(v any, width int, eager bool, class, sizes string) template.HTML {
	return ImgTag(imgAttrs(v, width, eager, class, sizes))
}

func ImgTag(a ImgAttrs) template.HTML {
	var b bytes.Buffer
	err := imgTag.Execute(&b, a)
	return imgMarkup(a.Src, b.String(), err)
}
