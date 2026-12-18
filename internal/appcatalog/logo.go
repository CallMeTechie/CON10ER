package appcatalog

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// MaxLogo bounds a logo file of a template.
const MaxLogo = 32 << 10

const (
	svgNS   = "http://www.w3.org/2000/svg"
	xlinkNS = "http://www.w3.org/1999/xlink"
)

// svgElements are the elements a logo may use: shapes, groups, gradients,
// clip paths and masks. No scripts, styles, text, images, links,
// foreignObject, animation or filters.
var svgElements = map[string]bool{
	"svg": true, "g": true, "defs": true, "symbol": true, "use": true, "title": true, "desc": true,
	"path": true, "rect": true, "circle": true, "ellipse": true, "line": true, "polyline": true, "polygon": true,
	"linearGradient": true, "radialGradient": true, "stop": true, "clipPath": true, "mask": true,
}

// svgAttrs are the attributes a logo may use: geometry and presentation
// attributes. No event handlers (on…), no style or class (the page's CSP
// allows no inline styles and a logo must not depend on them).
var svgAttrs = map[string]bool{
	"id": true, "version": true, "viewBox": true, "preserveAspectRatio": true, "width": true, "height": true,
	"x": true, "y": true, "x1": true, "y1": true, "x2": true, "y2": true, "cx": true, "cy": true, "r": true,
	"rx": true, "ry": true, "fx": true, "fy": true, "fr": true, "d": true, "points": true, "pathLength": true,
	"transform": true, "fill": true, "fill-rule": true, "fill-opacity": true, "stroke": true, "stroke-width": true,
	"stroke-linecap": true, "stroke-linejoin": true, "stroke-miterlimit": true, "stroke-dasharray": true,
	"stroke-dashoffset": true, "stroke-opacity": true, "opacity": true, "clip-path": true, "clip-rule": true,
	"mask": true, "color": true, "display": true, "visibility": true, "overflow": true, "shape-rendering": true,
	"vector-effect": true, "paint-order": true, "gradientUnits": true, "gradientTransform": true,
	"spreadMethod": true, "offset": true, "stop-color": true, "stop-opacity": true, "clipPathUnits": true,
	"maskUnits": true, "maskContentUnits": true, "href": true,
}

var (
	svgRefRe    = regexp.MustCompile(`^#[A-Za-z0-9_.:-]{1,64}$`)
	svgURLRe    = regexp.MustCompile(`^url\(#[A-Za-z0-9_.:-]{1,64}\)$`)
	svgValueRe  = regexp.MustCompile(`^[A-Za-z0-9#%., ()+\-_]*$`)
	svgFuncRe   = regexp.MustCompile(`([A-Za-z-]+)\(`)
	svgAllowedF = map[string]bool{"matrix": true, "translate": true, "scale": true, "rotate": true, "skewX": true, "skewY": true,
		"rgb": true, "rgba": true, "hsl": true, "hsla": true}
)

// CheckSVG checks a logo against an allowlist: the root is an svg element
// with a viewBox, only shapes, groups, gradients, clip paths and masks,
// only geometry and presentation attributes, references only to ids of
// the same file. Everything else (scripts, event handlers, styles,
// external references, entities) is refused. The interface additionally
// shows logos only as <img>, where an SVG runs no script and loads nothing.
func CheckSVG(b []byte) error {
	if len(b) == 0 {
		return errors.New("logo is empty")
	}
	if len(b) > MaxLogo {
		return fmt.Errorf("logo is larger than %d KiB", MaxLogo>>10)
	}
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.Strict = true
	depth, roots := 0, 0
	var stack []string
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("logo: %w", err)
		}
		switch tk := tok.(type) {
		case xml.ProcInst:
			if tk.Target != "xml" || depth > 0 {
				return errors.New("logo: processing instructions are not allowed")
			}
		case xml.Directive:
			return errors.New("logo: DOCTYPE and entities are not allowed")
		case xml.Comment:
		case xml.CharData:
			if len(bytes.TrimSpace(tk)) > 0 {
				if n := len(stack); n == 0 || (stack[n-1] != "title" && stack[n-1] != "desc") {
					return errors.New("logo: text is only allowed in title and desc")
				}
			}
		case xml.StartElement:
			if tk.Name.Space != svgNS || !svgElements[tk.Name.Local] {
				return fmt.Errorf("logo: element %s is not allowed", tk.Name.Local)
			}
			if depth == 0 {
				roots++
				if tk.Name.Local != "svg" || roots > 1 {
					return errors.New("logo: the root must be one svg element")
				}
				if !hasAttr(tk.Attr, "viewBox") {
					return errors.New("logo: the svg element needs a viewBox")
				}
			}
			for _, a := range tk.Attr {
				if err := checkSVGAttr(a); err != nil {
					return fmt.Errorf("logo: %s: %w", tk.Name.Local, err)
				}
			}
			stack = append(stack, tk.Name.Local)
			depth++
		case xml.EndElement:
			depth--
			stack = stack[:len(stack)-1]
		}
	}
	if roots != 1 {
		return errors.New("logo: no svg element")
	}
	return nil
}

func hasAttr(as []xml.Attr, name string) bool {
	for _, a := range as {
		if a.Name.Space == "" && a.Name.Local == name {
			return true
		}
	}
	return false
}

func checkSVGAttr(a xml.Attr) error {
	switch {
	case a.Name.Space == "" && a.Name.Local == "xmlns":
		if a.Value != svgNS {
			return errors.New("only the SVG namespace is allowed")
		}
		return nil
	case a.Name.Space == "xmlns":
		if a.Value != xlinkNS {
			return fmt.Errorf("namespace %s is not allowed", a.Name.Local)
		}
		return nil
	case a.Name.Space == xlinkNS && a.Name.Local == "href":
	case a.Name.Space != "":
		return fmt.Errorf("attribute %s:%s is not allowed", a.Name.Space, a.Name.Local)
	case !svgAttrs[a.Name.Local]:
		return fmt.Errorf("attribute %s is not allowed", a.Name.Local)
	}
	v := strings.TrimSpace(a.Value)
	if a.Name.Local == "href" {
		if !svgRefRe.MatchString(v) {
			return errors.New("href may only point into the logo (#id)")
		}
		return nil
	}
	if len(v) > 16<<10 {
		return fmt.Errorf("value of %s is too long", a.Name.Local)
	}
	if strings.Contains(v, "url(") {
		if !svgURLRe.MatchString(v) {
			return fmt.Errorf("%s: only url(#id) is allowed", a.Name.Local)
		}
		return nil
	}
	if !svgValueRe.MatchString(v) {
		return fmt.Errorf("value of %s has characters that are not allowed", a.Name.Local)
	}
	for _, m := range svgFuncRe.FindAllStringSubmatch(v, -1) {
		if !svgAllowedF[m[1]] {
			return fmt.Errorf("%s: function %s is not allowed", a.Name.Local, m[1])
		}
	}
	return nil
}
