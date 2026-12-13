"""Mark geometry and text-to-outline helpers for build.py (fontTools)."""
import math
from fontTools.ttLib import TTFont
from fontTools.pens.svgPathPen import SVGPathPen
from fontTools.pens.transformPen import TransformPen

import os
ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), '..', '..', '..'))
FS = os.path.join(ROOT, 'web/node_modules/@fontsource/')
FONTS = {
 'inter600': FS+'inter/files/inter-latin-600-normal.woff2',
 'inter500': FS+'inter/files/inter-latin-500-normal.woff2',
 'inter400': FS+'inter/files/inter-latin-400-normal.woff2',
 'mono500': FS+'jetbrains-mono/files/jetbrains-mono-latin-500-normal.woff2',
 'mono400': FS+'jetbrains-mono/files/jetbrains-mono-latin-400-normal.woff2',
 'geo500': FS+'noto-sans-georgian/files/noto-sans-georgian-georgian-500-normal.woff2',
 'geo400': FS+'noto-sans-georgian/files/noto-sans-georgian-georgian-400-normal.woff2',
 'geoTTF': '/usr/share/fonts/noto/NotoSansGeorgian-Regular.ttf',
 'geoTTFm': '/usr/share/fonts/noto/NotoSansGeorgian-Medium.ttf',
}
_cache = {}
def font(k):
    if k not in _cache: _cache[k] = TTFont(FONTS[k])
    return _cache[k]

def r(v): 
    s = f"{v:.1f}"
    s = s.rstrip('0').rstrip('.') if '.' in s else s
    return '0' if s == '-0' else s

class RoundPen(SVGPathPen):
    def __init__(self, gs): super().__init__(gs, ntos=r)

def text(fontkey, s, size, x, y, track=0.0, anchor='start'):
    """Outline a string. fontkey may be a tuple (per-character fallback). track in em.
    Returns (path_d, width)."""
    keys = fontkey if isinstance(fontkey, tuple) else (fontkey,)
    runs = []
    for ch in s:
        for k in keys:
            f = font(k)
            if ord(ch) in f.getBestCmap():
                n = f.getBestCmap()[ord(ch)]
                sc = size / f['head'].unitsPerEm
                runs.append((f, n, sc, f['hmtx'][n][0] * sc))
                break
        else:
            raise SystemExit(f'missing glyph {ch!r} in {keys}')
    w = sum(a for *_, a in runs) + track * size * (len(runs) - 1)
    cx = x - (w if anchor == 'end' else w / 2 if anchor == 'middle' else 0)
    out = []
    for f, n, sc, adv in runs:
        gs = f.getGlyphSet()
        pen = RoundPen(gs)
        gs[n].draw(TransformPen(pen, (sc, 0, 0, -sc, cx, y)))
        out.append(pen.getCommands())
        cx += adv + track * size
    return ''.join(out), w

def P(cx, cy, rad, deg):
    a = math.radians(deg)
    return cx + rad*math.cos(a), cy - rad*math.sin(a)

def arc(cx, cy, rad, a0, a1):
    """clockwise on screen from a0 down to a1 (degrees, math orientation, a0 > a1)."""
    x0,y0 = P(cx,cy,rad,a0); x1,y1 = P(cx,cy,rad,a1)
    large = 1 if (a0-a1) > 180 else 0
    return f"M{r(x0)} {r(y0)}A{r(rad)} {r(rad)} 0 {large} 1 {r(x1)} {r(y1)}"

def mark_paths(sw=3.0):
    """Geometric lari sign on a 32 grid. Returns dict of path d strings."""
    cx, cy, R = 16, 17.5, 7.5
    main = arc(cx, cy, R, 270, 52)          # bottom -> left -> top -> upper right
    safe = arc(cx, cy, R, 52, -4)           # the 'safe to spend' tail
    base = f"M7.5 {r(cy+R)}H24.5"          # base bar, tangent to bowl bottom
    stems = "M13 6.5V14M19 6.5V14"
    return dict(main=main, safe=safe, base=base, stems=stems, sw=sw)

# ── glyph reuse: each glyph is outlined once (1em = 100 units) and placed with <use>
GLYPHS = {}   # (fontkey, glyphname) -> id

def _glyph_id(fk, f, n):
    key = (fk, n)
    if key not in GLYPHS:
        GLYPHS[key] = f'g{len(GLYPHS)}'
    return GLYPHS[key]

def glyph_defs():
    out = []
    for (fk, n), gid in GLYPHS.items():
        f = font(fk); gs = f.getGlyphSet(); sc = 100 / f['head'].unitsPerEm
        pen = RoundPen(gs)
        gs[n].draw(TransformPen(pen, (sc, 0, 0, -sc, 0, 0)))
        d = pen.getCommands()
        if d:
            out.append(f'<path id="{gid}" d="{d}"/>')
    return '<defs>' + ''.join(out) + '</defs>'

def text_use(fontkey, s, size, x, y, track=0.0, fill='#000'):
    keys = fontkey if isinstance(fontkey, tuple) else (fontkey,)
    placed, cx = [], x
    for ch in s:
        for k in keys:
            f = font(k); cm = f.getBestCmap()
            if ord(ch) in cm:
                n = cm[ord(ch)]; sc = size / f['head'].unitsPerEm
                adv = f['hmtx'][n][0] * sc
                if ch != ' ':
                    placed.append((_glyph_id(k, f, n), cx))
                cx += adv + track * size
                break
        else:
            raise SystemExit(f'missing glyph {ch!r} in {keys}')
    w = cx - x - (track * size if s else 0)
    s100 = size / 100
    uses = ''.join(f'<use href="#{g}" x="{r(px / s100)}"/>' for g, px in placed)
    # one group per run: scale once, glyph x positions in scaled units
    return f'<g fill="{fill}" transform="translate(0 {r(y)}) scale({s100:.4g})">{uses}</g>', w
