package markdown

import (
	"bytes"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/util"

	"github.com/udit-001/harbor/internal/urls"
)

// linkRenderer writes every markdown link: external (http/https) ones open in
// a new tab with no opener, and a destination the browser would execute rather
// than follow renders as plain text instead of an anchor. The artifact iframe
// is same-origin and unsandboxed, so an href here runs with the dashboard's
// own privileges.
type linkRenderer struct{}

func (e *linkRenderer) Extend(m goldmark.Markdown) {
	m.Renderer().AddOptions(renderer.WithNodeRenderers(
		util.Prioritized(&linkRenderer{}, 0),
	))
}

func (r *linkRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindLink, r.renderLink)
	reg.Register(ast.KindAutoLink, r.renderAutoLink)
}

// renderAutoLink applies the same policy as a link: `<javascript:…>` and an
// unknown scheme stay as text. Goldmark's own renderer has a scheme list too,
// and one allowlist for every anchor is the point of this file.
func (r *linkRenderer) renderAutoLink(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	n := node.(*ast.AutoLink)
	if !entering {
		return ast.WalkContinue, nil
	}
	href := string(n.URL(source))
	if n.AutoLinkType == ast.AutoLinkEmail && !strings.HasPrefix(strings.ToLower(href), "mailto:") {
		href = "mailto:" + href
	}
	label := n.Label(source)
	safe, ok := urls.LinkHref(href)
	if !ok {
		_, _ = w.WriteString("<span>")
		_, _ = w.Write(util.EscapeHTML(label))
		_, _ = w.WriteString("</span>")
		return ast.WalkContinue, nil
	}
	_, _ = w.WriteString(`<a href="`)
	_, _ = w.Write(util.EscapeHTML(util.URLEscape([]byte(safe), false)))
	_, _ = w.WriteString(`"`)
	if isExternalURL(safe) {
		_, _ = w.WriteString(` target="_blank" rel="noopener noreferrer"`)
	}
	_, _ = w.WriteString(">")
	_, _ = w.Write(util.EscapeHTML(label))
	_, _ = w.WriteString("</a>")
	return ast.WalkContinue, nil
}

func (r *linkRenderer) renderLink(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	n := node.(*ast.Link)
	href, ok := urls.LinkHref(string(n.Destination))
	if !ok {
		// The children still render; only the anchor is dropped.
		if entering {
			_, _ = w.WriteString("<span>")
		} else {
			_, _ = w.WriteString("</span>")
		}
		return ast.WalkContinue, nil
	}
	if entering {
		_, _ = w.WriteString(`<a href="`)
		_, _ = w.Write(util.EscapeHTML([]byte(href)))
		_ = w.WriteByte('"')
		if len(n.Title) > 0 {
			_, _ = w.WriteString(` title="`)
			_, _ = w.Write(util.EscapeHTML(n.Title))
			_ = w.WriteByte('"')
		}
		if isExternalURL(href) {
			_, _ = w.WriteString(` target="_blank" rel="noopener noreferrer"`)
		}
		_, _ = w.WriteString(">")
	} else {
		_, _ = w.WriteString("</a>")
	}
	return ast.WalkContinue, nil
}

func isExternalURL(href string) bool {
	return bytes.HasPrefix([]byte(href), []byte("http://")) || bytes.HasPrefix([]byte(href), []byte("https://"))
}
