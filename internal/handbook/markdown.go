package handbook

import (
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// The handbook is written in a small, fixed subset of Markdown. The renderer
// escapes every piece of text and emits only the tags below, so the HTML is
// safe to insert as it is; anything outside the subset is an error, which
// the content tests report.
//
//	## Heading {#anchor}        h2 (anchor required: it is shared by both languages)
//	### Heading {#anchor}       h3 (anchor optional)
//	paragraphs, **bold**, *italic*, `code`, [text](target)
//	- item                      list
//	1. item                     steps (numbered circles)
//	> [!TIPP] / [!ACHTUNG] / [!HINWEIS] (en: TIP, WARNING, NOTE)
//	```yaml Title               code block with copy button
//	![Caption](file.svg)        figure with a diagram from docs/handbuch/assets
//	| a | b |                   table (second line |---|---|)
//
// Link targets: hb:chapter/article#anchor (handbook), app:/route (open in
// CON10ER), #anchor, https://…

// Section is a part of an article: the introduction (ID "") or an h2 with
// what follows up to the next h2.
type Section struct {
	ID    string
	Title string
	HTML  string
	Text  string
	// Source is the Markdown of the section, heading included.
	Source string
}

// Heading is an entry of the table of contents.
type Heading struct {
	ID    string
	Title string
	Level int
}

// rendered is the output of render.
type rendered struct {
	html     string
	sections []Section
	toc      []Heading
	links    []string // hb: targets
	routes   []string // app: targets
	images   []string
}

var (
	headingRe = regexp.MustCompile(`^(#{2,3})\s+(.+?)(?:\s+\{#([a-z0-9-]+)\})?\s*$`)
	orderedRe = regexp.MustCompile(`^(\d+)\.\s+(.*)$`)
	imageRe   = regexp.MustCompile(`^!\[([^\]]*)\]\(([a-z0-9-]+\.svg)\)\s*$`)
	calloutRe = regexp.MustCompile(`^>\s*\[!([A-Z]+)\]\s*$`)
	slugRe    = regexp.MustCompile(`[^a-z0-9]+`)
)

var calloutKinds = map[string]struct{ kind, title string }{
	"TIPP":    {"tip", "Tipp"},
	"TIP":     {"tip", "Tip"},
	"ACHTUNG": {"warning", "Achtung"},
	"WARNING": {"warning", "Warning"},
	"HINWEIS": {"note", "Hinweis"},
	"NOTE":    {"note", "Note"},
}

// Inline SVG icons (attributes only, no style attributes).
const (
	iconOpen    = `<svg class="hb-icon" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M14 4h6v6M20 4l-9 9M18 14v5a1 1 0 01-1 1H5a1 1 0 01-1-1V7a1 1 0 011-1h5"/></svg>`
	iconTip     = `<svg class="hb-callout-icon" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M9 18h6M10 21h4M12 3a6 6 0 00-3.5 10.9c.6.5 1 1.2 1 2.1h5c0-.9.4-1.6 1-2.1A6 6 0 0012 3z"/></svg>`
	iconWarning = `<svg class="hb-callout-icon" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 3l10 18H2z"/><path d="M12 10v5M12 18v.5"/></svg>`
	iconNote    = `<svg class="hb-callout-icon" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M12 11v6M12 7.5v.5"/></svg>`
)

// slugify makes an anchor from a heading.
func slugify(s string) string {
	r := strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "Ä", "ae", "Ö", "oe", "Ü", "ue")
	s = strings.ToLower(r.Replace(s))
	return strings.Trim(slugRe.ReplaceAllString(s, "-"), "-")
}

type renderer struct {
	lang string
	out  strings.Builder
	text strings.Builder
	res  rendered
	errs []string

	cur      *Section
	srcLines []string
	ids      map[string]bool
}

func (r *renderer) errf(line int, format string, args ...any) {
	r.errs = append(r.errs, fmt.Sprintf("Zeile %d: %s", line, fmt.Sprintf(format, args...)))
}

// startSection closes the current section and opens a new one.
func (r *renderer) startSection(id, title string) {
	r.closeSection()
	r.cur = &Section{ID: id, Title: title}
}

func (r *renderer) closeSection() {
	if r.cur == nil {
		return
	}
	r.cur.HTML = r.out.String()
	r.cur.Text = strings.TrimSpace(r.text.String())
	r.cur.Source = strings.TrimSpace(strings.Join(r.srcLines, "\n"))
	r.res.sections = append(r.res.sections, *r.cur)
	r.out.Reset()
	r.text.Reset()
	r.srcLines = nil
}

func (r *renderer) plain(s string) {
	r.text.WriteString(s)
	r.text.WriteString("\n")
}

// render turns the body of an article into HTML, split into sections.
func render(lang, body string) (rendered, []string) {
	r := &renderer{lang: lang, ids: map[string]bool{}}
	r.startSection("", "")
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	var para []string
	flush := func() {
		if len(para) > 0 {
			t := strings.Join(para, " ")
			r.out.WriteString("<p>" + r.inline(t, 0) + "</p>\n")
			r.plain(plainText(t))
			para = nil
		}
	}
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		ln := i + 1
		if m := headingRe.FindStringSubmatch(trimmed); m != nil {
			flush()
			level := len(m[1])
			title, id := m[2], m[3]
			if id == "" {
				if level == 2 {
					r.errf(ln, "Überschrift %q braucht einen Anker {#…}", title)
				}
				id = slugify(title)
			}
			if r.ids[id] {
				r.errf(ln, "Anker %q doppelt", id)
			}
			r.ids[id] = true
			if level == 2 {
				r.startSection(id, plainText(title))
			}
			r.srcLines = append(r.srcLines, line)
			r.res.toc = append(r.res.toc, Heading{ID: id, Title: plainText(title), Level: level})
			if level == 3 {
				fmt.Fprintf(&r.out, "<h3 id=\"%s\">%s</h3>\n", id, r.inline(title, ln))
				r.plain(plainText(title))
			}
			continue
		}
		r.srcLines = append(r.srcLines, line)
		switch {
		case trimmed == "":
			flush()
		case strings.HasPrefix(trimmed, "```"):
			flush()
			spec := strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
			lang, title, _ := strings.Cut(spec, " ")
			var code []string
			closed := false
			for i++; i < len(lines); i++ {
				r.srcLines = append(r.srcLines, lines[i])
				if strings.TrimSpace(lines[i]) == "```" {
					closed = true
					break
				}
				code = append(code, lines[i])
			}
			if !closed {
				r.errf(ln, "Codeblock nicht geschlossen")
			}
			r.code(lang, strings.TrimSpace(title), code)
		case calloutRe.MatchString(trimmed):
			flush()
			kind := calloutRe.FindStringSubmatch(trimmed)[1]
			ck, ok := calloutKinds[kind]
			if !ok {
				r.errf(ln, "unbekannter Hinweis [!%s]", kind)
				ck = calloutKinds["NOTE"]
			}
			var parts []string
			for i+1 < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i+1]), ">") {
				i++
				r.srcLines = append(r.srcLines, lines[i])
				parts = append(parts, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i]), ">")))
			}
			t := strings.Join(parts, " ")
			icon := map[string]string{"tip": iconTip, "warning": iconWarning, "note": iconNote}[ck.kind]
			fmt.Fprintf(&r.out, "<aside class=\"hb-callout hb-callout-%s\">%s<div><b class=\"hb-callout-title\">%s</b><span>%s</span></div></aside>\n",
				ck.kind, icon, ck.title, r.inline(t, ln))
			r.plain(ck.title + ": " + plainText(t))
		case strings.HasPrefix(trimmed, ">"):
			r.errf(ln, "Zitate gibt es nicht; nur Hinweise mit [!TIPP], [!ACHTUNG] oder [!HINWEIS]")
		case imageRe.MatchString(trimmed):
			flush()
			m := imageRe.FindStringSubmatch(trimmed)
			r.res.images = append(r.res.images, m[2])
			fmt.Fprintf(&r.out, "<figure class=\"hb-figure\"><img src=\"/handbook-assets/%s\" alt=\"%s\"><figcaption>%s</figcaption></figure>\n",
				m[2], html.EscapeString(plainText(m[1])), r.inline(m[1], ln))
			r.plain(plainText(m[1]))
		case strings.HasPrefix(trimmed, "!["):
			r.errf(ln, "Bilder nur als ![Beschriftung](datei.svg)")
		case strings.HasPrefix(trimmed, "- ") || orderedRe.MatchString(trimmed):
			flush()
			ordered := !strings.HasPrefix(trimmed, "- ")
			// An ordered list continues its numbering after a code block: "2." starts at 2.
			start := 1
			if ordered {
				start, _ = strconv.Atoi(orderedRe.FindStringSubmatch(trimmed)[1])
				start = max(start, 1)
			}
			var items []string
			for {
				cur := strings.TrimSpace(lines[i])
				if ordered {
					items = append(items, orderedRe.FindStringSubmatch(cur)[2])
				} else {
					items = append(items, strings.TrimPrefix(cur, "- "))
				}
				// Continuation lines are indented.
				for i+1 < len(lines) && strings.HasPrefix(lines[i+1], "  ") && strings.TrimSpace(lines[i+1]) != "" {
					i++
					r.srcLines = append(r.srcLines, lines[i])
					items[len(items)-1] += " " + strings.TrimSpace(lines[i])
				}
				if i+1 >= len(lines) {
					break
				}
				next := strings.TrimSpace(lines[i+1])
				if (ordered && orderedRe.MatchString(next)) || (!ordered && strings.HasPrefix(next, "- ")) {
					i++
					r.srcLines = append(r.srcLines, lines[i])
					continue
				}
				break
			}
			r.list(ordered, start, items, ln)
		case strings.HasPrefix(trimmed, "|"):
			flush()
			rows := [][]string{splitRow(trimmed)}
			for i+1 < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i+1]), "|") {
				i++
				r.srcLines = append(r.srcLines, lines[i])
				rows = append(rows, splitRow(strings.TrimSpace(lines[i])))
			}
			r.table(rows, ln)
		case strings.HasPrefix(trimmed, "#"):
			r.errf(ln, "nur Überschriften ## und ### sind erlaubt")
		case strings.HasPrefix(trimmed, "<"):
			r.errf(ln, "HTML ist nicht erlaubt")
		default:
			para = append(para, trimmed)
		}
	}
	flush()
	r.closeSection()
	var all strings.Builder
	for _, s := range r.res.sections {
		if s.ID != "" {
			fmt.Fprintf(&all, "<h2 id=\"%s\">%s</h2>\n", s.ID, html.EscapeString(s.Title))
		}
		all.WriteString(s.HTML)
	}
	r.res.html = all.String()
	return r.res, r.errs
}

func splitRow(line string) []string {
	line = strings.TrimSuffix(strings.TrimPrefix(line, "|"), "|")
	cells := strings.Split(line, "|")
	for i := range cells {
		cells[i] = strings.TrimSpace(cells[i])
	}
	return cells
}

func (r *renderer) table(rows [][]string, ln int) {
	if len(rows) < 2 || !strings.HasPrefix(strings.ReplaceAll(strings.Join(rows[1], ""), ":", ""), "---") {
		r.errf(ln, "Tabelle braucht eine Trennzeile |---|")
		return
	}
	r.out.WriteString("<div class=\"hb-table\"><table><thead><tr>")
	for _, c := range rows[0] {
		r.out.WriteString("<th>" + r.inline(c, ln) + "</th>")
	}
	r.out.WriteString("</tr></thead><tbody>")
	var txt []string
	for _, row := range rows[2:] {
		if len(row) != len(rows[0]) {
			r.errf(ln, "Tabellenzeile mit %d statt %d Spalten", len(row), len(rows[0]))
		}
		r.out.WriteString("<tr>")
		for _, c := range row {
			r.out.WriteString("<td>" + r.inline(c, ln) + "</td>")
			txt = append(txt, plainText(c))
		}
		r.out.WriteString("</tr>")
	}
	r.out.WriteString("</tbody></table></div>\n")
	r.plain(strings.Join(txt, " · "))
}

func (r *renderer) list(ordered bool, start int, items []string, ln int) {
	if ordered {
		if start > 1 {
			fmt.Fprintf(&r.out, "<ol class=\"hb-steps\" start=\"%d\">", start)
		} else {
			r.out.WriteString("<ol class=\"hb-steps\">")
		}
		for n, it := range items {
			fmt.Fprintf(&r.out, "<li><span class=\"hb-step-no\" aria-hidden=\"true\">%d</span><span class=\"hb-step-body\">%s</span></li>", start+n, r.inline(it, ln))
			r.plain(fmt.Sprintf("%d. %s", start+n, plainText(it)))
		}
		r.out.WriteString("</ol>\n")
		return
	}
	r.out.WriteString("<ul>")
	for _, it := range items {
		r.out.WriteString("<li>" + r.inline(it, ln) + "</li>")
		r.plain("- " + plainText(it))
	}
	r.out.WriteString("</ul>\n")
}

func (r *renderer) code(lang, title string, lines []string) {
	copyLabel := "Kopieren"
	if r.lang == "en" {
		copyLabel = "Copy"
	}
	if title == "" {
		title = map[string]string{"bash": "Terminal", "sh": "Terminal", "yaml": "YAML", "json": "JSON", "text": "", "ini": ""}[lang]
	}
	r.out.WriteString("<div class=\"hb-code\"><div class=\"hb-code-head\"><span>" + html.EscapeString(title) +
		"</span><button type=\"button\" class=\"hb-copy\" data-hb-copy>" + copyLabel + "</button></div><pre><code>")
	for i, l := range lines {
		if i > 0 {
			r.out.WriteString("\n")
		}
		r.out.WriteString(highlight(lang, l))
	}
	r.out.WriteString("</code></pre></div>\n")
	r.plain(strings.Join(lines, "\n"))
}

var (
	yamlKeyRe  = regexp.MustCompile(`^(\s*(?:-\s+)?)([A-Za-z0-9_./-]+)(:)(.*)$`)
	jsonKeyRe  = regexp.MustCompile(`^(\s*)("[^"]*")(\s*:)(.*)$`)
	shellCmdRe = regexp.MustCompile(`^(\s*)(#.*)$`)
)

// highlight colours keys, strings and comments with classes.
func highlight(lang, line string) string {
	esc := html.EscapeString
	switch lang {
	case "yaml":
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			return `<span class="hb-c">` + esc(line) + `</span>`
		}
		if m := yamlKeyRe.FindStringSubmatch(line); m != nil {
			val := m[4]
			out := esc(m[1]) + `<span class="hb-k">` + esc(m[2]) + `</span>` + m[3]
			if v := strings.TrimSpace(val); v != "" && v != "|" && v != ">" {
				lead := val[:len(val)-len(strings.TrimLeft(val, " "))]
				return out + lead + `<span class="hb-s">` + esc(strings.TrimLeft(val, " ")) + `</span>`
			}
			return out + esc(val)
		}
		if t := strings.TrimSpace(line); strings.HasPrefix(t, "- ") {
			lead := line[:len(line)-len(strings.TrimLeft(line, " "))]
			return esc(lead) + "- " + `<span class="hb-s">` + esc(strings.TrimPrefix(t, "- ")) + `</span>`
		}
	case "json":
		if m := jsonKeyRe.FindStringSubmatch(line); m != nil {
			return esc(m[1]) + `<span class="hb-k">` + esc(m[2]) + `</span>` + esc(m[3]) + highlightJSONValue(m[4])
		}
	case "bash", "sh":
		if m := shellCmdRe.FindStringSubmatch(line); m != nil {
			return esc(m[1]) + `<span class="hb-c">` + esc(m[2]) + `</span>`
		}
	}
	return esc(line)
}

func highlightJSONValue(v string) string {
	t := strings.TrimSpace(v)
	if strings.HasPrefix(t, `"`) {
		lead := v[:len(v)-len(strings.TrimLeft(v, " "))]
		return html.EscapeString(lead) + `<span class="hb-s">` + html.EscapeString(strings.TrimLeft(v, " ")) + `</span>`
	}
	return html.EscapeString(v)
}

// inline renders bold, italic, code and links; everything else is escaped.
func (r *renderer) inline(s string, ln int) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		switch {
		case s[i] == '`':
			end := strings.IndexByte(s[i+1:], '`')
			if end < 0 {
				r.errf(ln, "`code` nicht geschlossen")
				b.WriteString(html.EscapeString(s[i:]))
				return b.String()
			}
			b.WriteString("<code>" + html.EscapeString(s[i+1:i+1+end]) + "</code>")
			i += end + 2
		case strings.HasPrefix(s[i:], "**"):
			end := strings.Index(s[i+2:], "**")
			if end < 0 {
				r.errf(ln, "**fett** nicht geschlossen")
				b.WriteString(html.EscapeString(s[i:]))
				return b.String()
			}
			b.WriteString("<b>" + r.inline(s[i+2:i+2+end], ln) + "</b>")
			i += end + 4
		case s[i] == '*' && i+1 < len(s) && s[i+1] != ' ':
			end := strings.IndexByte(s[i+1:], '*')
			if end < 0 {
				b.WriteString("*")
				i++
				continue
			}
			b.WriteString("<em>" + r.inline(s[i+1:i+1+end], ln) + "</em>")
			i += end + 2
		case s[i] == '[':
			closeText := strings.Index(s[i:], "](")
			if closeText < 0 {
				b.WriteString("[")
				i++
				continue
			}
			closeURL := strings.IndexByte(s[i+closeText:], ')')
			if closeURL < 0 {
				r.errf(ln, "Link nicht geschlossen")
				b.WriteString(html.EscapeString(s[i:]))
				return b.String()
			}
			text := s[i+1 : i+closeText]
			target := s[i+closeText+2 : i+closeText+closeURL]
			b.WriteString(r.link(text, target, ln))
			i += closeText + closeURL + 1
		default:
			// Copy up to the next special character.
			j := i + 1
			for j < len(s) && !strings.ContainsRune("`*[", rune(s[j])) {
				j++
			}
			b.WriteString(html.EscapeString(s[i:j]))
			i = j
		}
	}
	return b.String()
}

var (
	hbLinkRe  = regexp.MustCompile(`^hb:([a-z0-9-]+/[a-z0-9-]+)(#[a-z0-9-]+)?$`)
	appLinkRe = regexp.MustCompile(`^app:(/[A-Za-z0-9/_.?=&-]*)$`)
	webLinkRe = regexp.MustCompile(`^https://[A-Za-z0-9.-]+(/[A-Za-z0-9/_.~%#?=&+-]*)?$`)
	anchorRe  = regexp.MustCompile(`^#[a-z0-9-]+$`)
)

func (r *renderer) link(text, target string, ln int) string {
	inner := r.inline(text, ln)
	switch {
	case hbLinkRe.MatchString(target):
		m := hbLinkRe.FindStringSubmatch(target)
		r.res.links = append(r.res.links, m[1]+m[2])
		return fmt.Sprintf("<a href=\"/handbook/%s%s\">%s</a>", m[1], m[2], inner)
	case appLinkRe.MatchString(target):
		route := appLinkRe.FindStringSubmatch(target)[1]
		r.res.routes = append(r.res.routes, route)
		return fmt.Sprintf("<a class=\"hb-open\" href=\"%s\">%s%s</a>", html.EscapeString(route), inner, iconOpen)
	case anchorRe.MatchString(target):
		r.res.links = append(r.res.links, target)
		return fmt.Sprintf("<a href=\"%s\">%s</a>", target, inner)
	case webLinkRe.MatchString(target):
		return fmt.Sprintf("<a href=\"%s\" target=\"_blank\" rel=\"noopener noreferrer\">%s</a>", html.EscapeString(target), inner)
	default:
		r.errf(ln, "Linkziel %q nicht erlaubt (hb:, app:, #anker, https://)", target)
		return inner
	}
}

var (
	linkStripRe = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	markStripRe = regexp.MustCompile("\\*\\*|`")
)

// plainText strips the inline markup.
func plainText(s string) string {
	s = linkStripRe.ReplaceAllString(s, "$1")
	s = markStripRe.ReplaceAllString(s, "")
	s = strings.Map(func(r rune) rune {
		if r == '*' {
			return -1
		}
		return r
	}, s)
	return strings.TrimFunc(s, unicode.IsSpace)
}
