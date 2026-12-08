#!/usr/bin/env python3
"""Generate the CON10ER logo set as SVG files.

Text is converted to outlines, so the SVGs need no installed fonts.

Usage:
    python3 scripts/brand/generate.py --montserrat-800 PATH --inter-500 PATH --out DIR

Font files: Montserrat ExtraBold and Inter Medium (SIL OFL), e.g. from the
npm packages @fontsource/montserrat and @fontsource/inter (files/*-latin-800-normal.woff).
Requires: pip install fonttools
"""
import argparse
import os

from fontTools.pens.svgPathPen import SVGPathPen
from fontTools.pens.transformPen import TransformPen
from fontTools.ttLib import TTFont

ANTHRACITE = "#101828"
BLUE = "#1F4B99"
CYAN = "#22C1F1"
WHITE = "#FFFFFF"
BLACK = "#000000"

# ---------------------------------------------------------------------------
# Bildmarke: drei Container (oben einer, unten zwei; unten rechts als Akzent)
# Koordinatensystem 208 x 120.
# ---------------------------------------------------------------------------
CW, CH, CR = 100, 56, 7          # container size, corner radius
SLOTS, SW, SG = 5, 8, 9          # slot count, slot width, slot gap
SLOT_TOP, SLOT_H = 12, 32
MARK_W, MARK_H = 208, 120
POSITIONS = [(54, 0), (0, 64), (108, 64)]  # top, bottom-left, bottom-right (accent)


def rrect(x, y, w, h, r):
    return (f"M{x + r},{y}H{x + w - r}A{r},{r} 0 0 1 {x + w},{y + r}V{y + h - r}"
            f"A{r},{r} 0 0 1 {x + w - r},{y + h}H{x + r}A{r},{r} 0 0 1 {x},{y + h - r}"
            f"V{y + r}A{r},{r} 0 0 1 {x + r},{y}Z")


def container_path(x, y):
    d = rrect(x, y, CW, CH, CR)
    span = SLOTS * SW + (SLOTS - 1) * SG
    sx = x + (CW - span) / 2
    for i in range(SLOTS):
        d += rrect(sx + i * (SW + SG), y + SLOT_TOP, SW, SLOT_H, 2)
    return d


def mark_group(base, accent, tx=0, ty=0, scale=1.0):
    parts = []
    for i, (x, y) in enumerate(POSITIONS):
        color = accent if i == 2 else base
        parts.append(f'<path fill="{color}" fill-rule="evenodd" d="{container_path(x, y)}"/>')
    return f'<g transform="translate({fmt(tx)} {fmt(ty)}) scale({fmt(scale)})">' + "".join(parts) + "</g>"


def fmt(v):
    return f"{v:.3f}".rstrip("0").rstrip(".")


# ---------------------------------------------------------------------------
# Text -> outlines
# ---------------------------------------------------------------------------
class Font:
    def __init__(self, path):
        self.f = TTFont(path)
        self.gs = self.f.getGlyphSet()
        self.cmap = self.f.getBestCmap()
        self.upm = self.f["head"].unitsPerEm
        hhea = self.f["hhea"]
        self.cap = getattr(self.f["OS/2"], "sCapHeight", 0) or hhea.ascent * 0.7

    def run(self, text, size, x, y, tracking=0.0):
        """Return (svg path d, advance width) for text with baseline at y."""
        s = size / self.upm
        out = []
        for ch in text:
            g = self.cmap[ord(ch)]
            pen = SVGPathPen(self.gs, ntos=lambda v: f"{v:.2f}".rstrip("0").rstrip("."))
            tpen = TransformPen(pen, (s, 0, 0, -s, x, y))
            self.gs[g].draw(tpen)
            out.append(pen.getCommands())
            x += self.gs[g].width * s + tracking * size
        return " ".join(out), x


def wordmark(font, base, accent, x, baseline, size):
    """CON10ER with '10' in accent color. Returns (svg, end_x)."""
    tr = -0.01
    d1, x1 = font.run("CON", size, x, baseline, tr)
    d2, x2 = font.run("10", size, x1, baseline, tr)
    d3, x3 = font.run("ER", size, x2, baseline, tr)
    # remove trailing tracking
    x3 -= tr * size
    svg = (f'<path fill="{base}" d="{d1}"/><path fill="{accent}" d="{d2}"/>'
           f'<path fill="{base}" d="{d3}"/>')
    return svg, x3


def svg_doc(w, h, body, title, pad=0.0):
    return (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="{fmt(-pad)} {fmt(-pad)} {fmt(w + 2 * pad)} {fmt(h + 2 * pad)}" '
            f'width="{fmt(w + 2 * pad)}" height="{fmt(h + 2 * pad)}" role="img" aria-label="{title}">'
            f"<title>{title}</title>{body}</svg>\n")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--montserrat-800", required=True)
    ap.add_argument("--inter-500", required=True)
    ap.add_argument("--out", required=True)
    a = ap.parse_args()
    os.makedirs(a.out, exist_ok=True)
    mont = Font(a.montserrat_800)
    inter = Font(a.inter_500)

    def write(name, content):
        with open(os.path.join(a.out, name), "w") as fh:
            fh.write(content)

    # --- Bildmarke --------------------------------------------------------
    for name, base, accent in [
        ("mark.svg", ANTHRACITE, CYAN),
        ("mark-white.svg", WHITE, CYAN),
        ("mark-mono-black.svg", BLACK, BLACK),
        ("mark-mono-white.svg", WHITE, WHITE),
    ]:
        write(name, svg_doc(MARK_W, MARK_H, mark_group(base, accent), "CON10ER"))

    # --- Wortmarke --------------------------------------------------------
    size = 100
    cap = mont.cap * size / mont.upm
    for name, base, accent in [
        ("wordmark.svg", ANTHRACITE, CYAN),
        ("wordmark-white.svg", WHITE, CYAN),
        ("wordmark-mono-black.svg", BLACK, BLACK),
        ("wordmark-mono-white.svg", WHITE, WHITE),
    ]:
        body, end = wordmark(mont, base, accent, 0, cap, size)
        write(name, svg_doc(end, cap, body, "CON10ER", pad=2))

    # --- Horizontales Logo: Bildmarke | Wortmarke (+ Claim) ---------------
    def lockup(base, accent, divider, tagline, tag_color, bg=None):
        mark_h = 120.0
        cap_px = mark_h * 0.62                 # wordmark cap height
        wsize = cap_px * mont.upm / mont.cap
        gap = mark_h * 0.22
        div_x = MARK_W + gap
        text_x = div_x + 3 + gap
        if tagline:
            tsize = cap_px * 0.38
            tcap = inter.cap * tsize / inter.upm
            tgap = tsize * 0.4
            block = cap_px + tgap + tcap + tsize * 0.22  # incl. descender
            top = (mark_h - block) / 2
            baseline = top + cap_px
        else:
            baseline = (mark_h + cap_px) / 2
        wm, end = wordmark(mont, base, accent, text_x, baseline, wsize)
        body = mark_group(base, accent)
        body += f'<rect x="{fmt(div_x)}" y="4" width="3" height="{fmt(mark_h - 8)}" rx="1.5" fill="{divider}"/>'
        body += wm
        if tagline:
            td, tend = inter.run("Container management, simplified.", tsize, text_x,
                                 baseline + tgap + tcap, 0)
            body += f'<path fill="{tag_color}" d="{td}"/>'
            end = max(end, tend)
        w, h = end, mark_h
        if bg:
            pad = 40
            body = (f'<rect width="{fmt(w + 2 * pad)}" height="{fmt(h + 2 * pad)}" rx="20" fill="{bg}"/>'
                    f'<g transform="translate({pad} {pad})">{body}</g>')
            w, h = w + 2 * pad, h + 2 * pad
        return svg_doc(w, h, body, "CON10ER")

    write("logo.svg", lockup(ANTHRACITE, CYAN, ANTHRACITE, False, None))
    write("logo-tagline.svg", lockup(ANTHRACITE, CYAN, ANTHRACITE, True, "#334155"))
    write("logo-white.svg", lockup(WHITE, CYAN, WHITE, False, None))
    write("logo-white-tagline.svg", lockup(WHITE, CYAN, WHITE, True, "#CBD5E1"))
    write("logo-mono-black.svg", lockup(BLACK, BLACK, BLACK, False, None))
    write("logo-mono-white.svg", lockup(WHITE, WHITE, WHITE, False, None))
    write("logo-on-dark.svg", lockup(WHITE, CYAN, WHITE, False, None, bg=ANTHRACITE))

    # --- App-Icon ---------------------------------------------------------
    S = 512
    grad = ('<defs><linearGradient id="bg" x1="0" y1="0" x2="0" y2="1">'
            f'<stop offset="0" stop-color="#18294A"/><stop offset="1" stop-color="{ANTHRACITE}"/>'
            '</linearGradient></defs>')
    tile = f'<rect width="{S}" height="{S}" rx="112" fill="url(#bg)"/>'

    # Icon mit C10 (App-Icon laut Logo-Set)
    msc = 300 / MARK_W
    mark = mark_group(WHITE, CYAN, (S - 300) / 2, 70, msc)
    csize_cap = 150
    csize = csize_cap * mont.upm / mont.cap
    _, cw = mont.run("C10", csize, 0, 0, -0.01)
    cx = (S - (cw + 0.01 * csize)) / 2
    d1, x1 = mont.run("C", csize, cx, 70 + MARK_H * msc + 40 + csize_cap, -0.01)
    d2, _ = mont.run("10", csize, x1, 70 + MARK_H * msc + 40 + csize_cap, -0.01)
    body = grad + tile + mark + f'<path fill="{WHITE}" d="{d1}"/><path fill="{CYAN}" d="{d2}"/>'
    write("app-icon.svg", svg_doc(S, S, body, "CON10ER"))

    # Icon nur mit Bildmarke (Favicon, sehr kleine Größen)
    msc = 380 / MARK_W
    mark = mark_group(WHITE, CYAN, (S - 380) / 2, (S - MARK_H * msc) / 2, msc)
    write("app-icon-mark.svg", svg_doc(S, S, grad + tile + mark, "CON10ER"))

    # Monogramm C10 (ohne Kachel)
    mcap = 100
    msize = mcap * mont.upm / mont.cap
    d1, x1 = mont.run("C", msize, 0, mcap, -0.01)
    d2, x2 = mont.run("10", msize, x1, mcap, -0.01)
    write("monogram.svg", svg_doc(x2 + 0.01 * msize, mcap,
                                  f'<path fill="{ANTHRACITE}" d="{d1}"/><path fill="{CYAN}" d="{d2}"/>',
                                  "C10", pad=2))
    write("monogram-white.svg", svg_doc(x2 + 0.01 * msize, mcap,
                                        f'<path fill="{WHITE}" d="{d1}"/><path fill="{CYAN}" d="{d2}"/>',
                                        "C10", pad=2))


if __name__ == "__main__":
    main()
