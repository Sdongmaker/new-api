package service

import (
	"bytes"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	MaxAgentFooterHTMLLen   = 2048
	MaxAgentBrandNameLen    = 64
	MaxAgentContactInfoLen  = 255
	MaxAgentApplyReasonLen  = 1000
	MaxAgentReviewRemarkLen = 255
)

var allowedFooterTags = map[atom.Atom]bool{
	atom.A:      true,
	atom.P:      true,
	atom.Span:   true,
	atom.Br:     true,
	atom.Strong: true,
	atom.Em:     true,
	atom.Small:  true,
}

// dropSubtreeTags are completely removed along with all inner text and children.
var dropSubtreeTags = map[atom.Atom]bool{
	atom.Script:   true,
	atom.Style:    true,
	atom.Iframe:   true,
	atom.Svg:      true,
	atom.Object:   true,
	atom.Embed:    true,
	atom.Math:     true,
	atom.Form:     true,
	atom.Input:    true,
	atom.Textarea: true,
	atom.Select:   true,
	atom.Button:   true,
	atom.Template: true,
	atom.Noscript: true,
	atom.Head:     true,
	atom.Meta:     true,
	atom.Link:     true,
	atom.Base:     true,
}

// SanitizeAgentFooterHTML strictly sanitizes agent whitelabel footer HTML using
// an HTML5 fragment parser with a tight allowlist:
//   - Rejects raw input exceeding MaxAgentFooterHTMLLen (2048 runes).
//   - Drops dangerous subtrees (<script>, <style>, <iframe>, <svg>, <form>, etc.) entirely.
//   - Allows only <a>, <p>, <span>, <br>, <strong>, <em>, <small>.
//   - Strips all event handlers, inline styles, and unknown attributes.
//   - On <a>, permits only https:// or mailto: hrefs and forces rel="noopener noreferrer".
func SanitizeAgentFooterHTML(raw string) (string, error) {
	cleaned := stripControlChars(strings.TrimSpace(raw), true)
	if cleaned == "" {
		return "", nil
	}
	if utf8.RuneCountInString(cleaned) > MaxAgentFooterHTMLLen {
		return "", common.NewMessage("Footer HTML exceeds the maximum allowed length")
	}
	contextNode := &html.Node{
		Type:     html.ElementNode,
		DataAtom: atom.Div,
		Data:     "div",
	}
	nodes, err := html.ParseFragment(strings.NewReader(cleaned), contextNode)
	if err != nil {
		return "", common.NewMessage("Invalid footer HTML")
	}
	var buf bytes.Buffer
	for _, n := range nodes {
		renderSanitizedFooterNode(&buf, n)
	}
	result := strings.TrimSpace(buf.String())
	if utf8.RuneCountInString(result) > MaxAgentFooterHTMLLen {
		return "", common.NewMessage("Footer HTML exceeds the maximum allowed length")
	}
	return result, nil
}

func renderSanitizedFooterNode(buf *bytes.Buffer, n *html.Node) {
	if n == nil {
		return
	}
	switch n.Type {
	case html.TextNode:
		buf.WriteString(html.EscapeString(n.Data))
	case html.ElementNode:
		if dropSubtreeTags[n.DataAtom] {
			return
		}
		if !allowedFooterTags[n.DataAtom] {
			// Unwrap disallowed benign containers (e.g. <div>, <b>) by rendering safe children only.
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				renderSanitizedFooterNode(buf, c)
			}
			return
		}
		if n.DataAtom == atom.Br {
			buf.WriteString("<br>")
			return
		}
		if n.DataAtom == atom.A {
			safeHref := extractSafeFooterHref(n.Attr)
			if safeHref == "" {
				// Unsafe or missing href: emit escaped text children without an <a> wrapper.
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					renderSanitizedFooterNode(buf, c)
				}
				return
			}
			buf.WriteString(`<a href="`)
			buf.WriteString(html.EscapeString(safeHref))
			buf.WriteString(`" rel="noopener noreferrer">`)
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				renderSanitizedFooterNode(buf, c)
			}
			buf.WriteString("</a>")
			return
		}
		tag := n.DataAtom.String()
		buf.WriteByte('<')
		buf.WriteString(tag)
		buf.WriteByte('>')
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			renderSanitizedFooterNode(buf, c)
		}
		buf.WriteString("</")
		buf.WriteString(tag)
		buf.WriteByte('>')
	}
}

func extractSafeFooterHref(attrs []html.Attribute) string {
	for _, a := range attrs {
		if !strings.EqualFold(a.Key, "href") {
			continue
		}
		val := strings.TrimSpace(stripControlChars(a.Val, false))
		if val == "" || strings.HasPrefix(val, "//") {
			return ""
		}
		u, err := url.Parse(val)
		if err != nil {
			return ""
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme == "https" && u.Host != "" {
			return val
		}
		if scheme == "mailto" && u.Opaque != "" {
			return val
		}
		return ""
	}
	return ""
}

// ValidateAgentName trims, strips control characters, and enforces <= 64 runes.
func ValidateAgentName(raw string) (string, error) {
	cleaned := strings.TrimSpace(stripControlChars(raw, false))
	if utf8.RuneCountInString(cleaned) > MaxAgentBrandNameLen {
		return "", common.NewMessage("Agent name exceeds the maximum allowed length")
	}
	return cleaned, nil
}

// ValidateAgentBrandName trims, strips control characters, and enforces <= 64 runes.
func ValidateAgentBrandName(raw string) (string, error) {
	cleaned := strings.TrimSpace(stripControlChars(raw, false))
	if utf8.RuneCountInString(cleaned) > MaxAgentBrandNameLen {
		return "", common.NewMessage("Brand name exceeds the maximum allowed length")
	}
	return cleaned, nil
}

// ValidateAgentContactInfo trims, strips control characters, and enforces <= 255 runes.
func ValidateAgentContactInfo(raw string) (string, error) {
	cleaned := strings.TrimSpace(stripControlChars(raw, false))
	if utf8.RuneCountInString(cleaned) > MaxAgentContactInfoLen {
		return "", common.NewMessage("Contact info exceeds the maximum allowed length")
	}
	return cleaned, nil
}

// ValidateAgentApplyReason trims, strips unsafe control characters (preserving newlines),
// and enforces <= 1000 runes.
func ValidateAgentApplyReason(raw string) (string, error) {
	cleaned := strings.TrimSpace(stripControlChars(raw, true))
	if utf8.RuneCountInString(cleaned) > MaxAgentApplyReasonLen {
		return "", common.NewMessage("Application description exceeds the maximum allowed length")
	}
	return cleaned, nil
}

// ValidateAgentReviewRemark trims, strips control characters, and enforces <= 255 runes.
func ValidateAgentReviewRemark(raw string) (string, error) {
	cleaned := strings.TrimSpace(stripControlChars(raw, false))
	if utf8.RuneCountInString(cleaned) > MaxAgentReviewRemarkLen {
		return "", common.NewMessage("Review remark exceeds the maximum allowed length")
	}
	return cleaned, nil
}

func stripControlChars(s string, allowNewline bool) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if allowNewline && (r == '\n' || r == '\t') {
			b.WriteRune(r)
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
