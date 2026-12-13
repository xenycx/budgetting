#!/usr/bin/env python3
"""Builds the brand SVGs in docs/assets from one geometry + one NAME.

Re-run after changing NAME / copy:
    python3 docs/assets/src/build.py                      (needs fontTools + brotli, web/node_modules)
    rsvg-convert docs/assets/social-preview.svg -o docs/assets/social-preview.png
    rsvg-convert docs/assets/banner-dark.svg -o docs/assets/banner.png
    rsvg-convert -w 512 -h 512 docs/assets/logo-mark.svg -o docs/assets/logo-mark-512.png
Text is outlined with fontTools from the project's own @fontsource files
(Inter, JetBrains Mono) and the system Noto Sans Georgian (/usr/share/fonts/noto),
so the SVGs need no web fonts. Keep the mark in sync with web/src/design/brand/Logo.tsx.
"""
import sys
import os
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from geom import ROOT, text, text_use, glyph_defs, mark_paths, r, GLYPHS

NAME = 'Qisa'
NAME_KA = 'ქისა'   # Georgian for 'purse'
OUT = os.path.join(ROOT, 'docs/assets/')
FAV = os.path.join(ROOT, 'web/public/favicon.svg')

# tokens.css
BG, TEXT, MUTED, DIM = '#08090C', '#FAFAFA', '#A1A1AA', '#8A8F98'
ACCENT, GOOD = '#E4E4E7', '#7FD1A8'
CATS = ['#338ced', '#e76624', '#00a888', '#d28e05', '#e24d8b', '#0aac23']
THEMES = ['#E4E4E7', '#F2A65A', '#E7728F', '#4FC1C9', '#A8D07A']
GEO = ('geoTTF', 'inter400')
LARI = ('geoTTFm',)

TICKET = 'M4 7h16v3a2 2 0 000 4v3H4v-3a2 2 0 000-4V7zM14.5 7v10'
SPARK = 'M12 3v4M12 17v4M3 12h4M17 12h4M6 6l2.5 2.5M15.5 15.5L18 18M6 18l2.5-2.5M15.5 8.5L18 6'
CAL = 'M5 5h14a2 2 0 012 2v12a2 2 0 01-2 2H5a2 2 0 01-2-2V7a2 2 0 012-2zM3 10h18M8 3v4M16 3v4'


def mark_body(safe=GOOD, ink=TEXT, gid='mt'):
    m = mark_paths()
    return (f'<rect width="32" height="32" rx="8" fill="url(#{gid})"/>'
            '<rect x=".5" y=".5" width="31" height="31" rx="7.5" fill="none" stroke="#FFF" stroke-opacity=".12"/>'
            '<g fill="none" stroke-width="3" stroke-linecap="round">'
            f'<path d="{m["safe"]}" stroke="{safe}"/>'
            f'<path d="{m["main"]}{m["base"]}{m["stems"]}" stroke="{ink}"/></g>')


def mark_grad(gid='mt'):
    return (f'<linearGradient id="{gid}" x1="0" y1="0" x2="0" y2="1">'
            '<stop offset="0" stop-color="#1C1E24"/><stop offset="1" stop-color="#0B0C10"/></linearGradient>')


def mark_at(x, y, size, gid='mt'):
    s = size / 32
    return f'<g transform="translate({r(x)} {r(y)}) scale({s:.4g})">{mark_body(gid=gid)}</g>'


def logo_mark_svg():
    return ('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32" width="32" height="32">'
            f'<title>{NAME}</title><defs>{mark_grad()}</defs>{mark_body()}</svg>\n')


def logo_svg():
    size = 17
    d, w = text('inter600', NAME, size, 42, 22.2, track=-0.02)
    W = 42 + w + 1
    # Wordmark ink follows the viewer's colour scheme; the mark is self-contained.
    return (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {r(W)} 32" width="{round(W * 2)}" height="64">'
            f'<title>{NAME}</title>'
            '<style>.w{fill:#08090C}@media (prefers-color-scheme:dark){.w{fill:#FAFAFA}}</style>'
            f'<defs>{mark_grad()}</defs>{mark_body()}<path class="w" d="{d}"/></svg>\n')


def runs(x, y, parts, anchor='start'):
    """parts: list of (fontkey, string, size, fill, track). Lays out left to right."""
    widths = [text_use(f, s, z, 0, 0, track=t)[1] for f, s, z, c, t in parts]
    total = sum(widths)
    cx = x - (total if anchor == 'end' else 0)
    out = []
    for (f, s, z, c, t), w in zip(parts, widths):
        g, _ = text_use(f, s, z, cx, y, track=t, fill=c)
        out.append(g)
        cx += w
    return ''.join(out), total


def chart(x0, y0, w, h):
    """Cumulative spend (solid) vs even budget pace (dashed), forecast dashed."""
    days, today = 30, 17
    spend = [0, 2, 9, 11, 13, 21, 23, 24, 31, 33, 35, 36, 44, 46, 47, 52, 54, 55]
    budget = 100
    sx = lambda i: x0 + w * i / days
    sy = lambda v: y0 + h - h * v / budget
    pts = [(sx(i), sy(v)) for i, v in enumerate(spend)]
    # smooth line through points (Catmull-Rom → cubic Bézier)
    d = f'M{r(pts[0][0])} {r(pts[0][1])}'
    for i in range(len(pts) - 1):
        p0 = pts[i - 1] if i else pts[i]
        p1, p2 = pts[i], pts[i + 1]
        p3 = pts[i + 2] if i + 2 < len(pts) else p2
        c1 = (p1[0] + (p2[0] - p0[0]) / 6, p1[1] + (p2[1] - p0[1]) / 6)
        c2 = (p2[0] - (p3[0] - p1[0]) / 6, p2[1] - (p3[1] - p1[1]) / 6)
        d += f'C{r(c1[0])} {r(c1[1])} {r(c2[0])} {r(c2[1])} {r(p2[0])} {r(p2[1])}'
    lx, ly = pts[-1]
    area = d + f'L{r(lx)} {r(y0 + h)}L{r(x0)} {r(y0 + h)}Z'
    fx, fy = sx(days), sy(spend[-1] * days / today)
    grid = ''.join(f'M{r(x0)} {r(y0 + h * k / 3)}H{r(x0 + w)}' for k in range(4))
    return (f'<path d="{grid}" stroke="#FFF" stroke-opacity=".05"/>'
            f'<path d="M{r(x0)} {r(y0 + h)}L{r(x0 + w)} {r(y0)}" stroke="#FFF" stroke-opacity=".28" stroke-width="1.5" stroke-dasharray="4 5" fill="none"/>'
            f'<path d="{area}" fill="url(#ar)"/>'
            f'<path d="{d}" stroke="{ACCENT}" stroke-width="2" fill="none" stroke-linecap="round"/>'
            f'<path d="M{r(lx)} {r(ly)}L{r(fx)} {r(fy)}" stroke="{ACCENT}" stroke-opacity=".45" stroke-width="2" stroke-dasharray="2 5" stroke-linecap="round" fill="none"/>'
            f'<circle cx="{r(lx)}" cy="{r(ly)}" r="7" fill="{ACCENT}" fill-opacity=".14"/>'
            f'<circle cx="{r(lx)}" cy="{r(ly)}" r="3.5" fill="{TEXT}"/>')


def budget_bar(x0, y, w, h=8):
    shares = [.21, .12, .08, .09, .05, .04]
    out, x = [], x0
    for c, s in zip(CATS, shares):
        sw = w * s
        out.append(f'<rect x="{r(x)}" y="{r(y)}" width="{r(sw - 2)}" height="{h}" rx="2" fill="{c}"/>')
        x += sw
    out.insert(0, f'<rect x="{r(x0)}" y="{r(y)}" width="{r(w)}" height="{h}" rx="3" fill="#FFF" fill-opacity=".06"/>')
    return ''.join(out)


def hero_card(x, y, w, h):
    o = [f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="22" fill="url(#sf)" stroke="#FFF" stroke-opacity=".09"/>',
         f'<path d="M{x + 22} {y + .5}H{x + w - 22}" stroke="#FFF" stroke-opacity=".14"/>']
    p = 26
    o.append(runs(x + p, y + 36, [('inter500', 'Safe to spend', 15, MUTED, 0)])[0])
    # theme swatches (Customize panel), obsidian active
    for i, c in enumerate(reversed(THEMES)):
        cx = x + w - p - 6 - i * 18
        o.append(f'<circle cx="{r(cx)}" cy="{y + 31}" r="5" fill="{c}"/>')
    o.append(f'<circle cx="{r(x + w - p - 6 - 4 * 18)}" cy="{y + 31}" r="8.5" fill="none" stroke="#FFF" stroke-opacity=".5"/>')
    fig, fw = runs(x + p - 2, y + 94, [('mono500', '1,284', 56, TEXT, -0.02), ('mono500', '.60', 30, DIM, 0)])
    o.append(fig)
    o.append(runs(x + p + fw + 6, y + 94, [(LARI, '₾', 32, MUTED, 0)])[0])
    o.append(runs(x + p, y + 124, [('mono400', '91.76', 14, '#D4D4D8', 0), (LARI, ' ₾', 14, '#D4D4D8', 0),
                                   ('inter400', '  a day until payday  ·  14 days', 14, DIM, 0)])[0])
    o.append(budget_bar(x + p, y + 144, w - 2 * p))
    o.append(chart(x + p, y + 174, w - 2 * p, h - 174 - 24))
    return ''.join(o)


def agent_card(x, y, w, h):
    o = [f'<g filter="url(#sh)"><rect x="{x}" y="{y}" width="{w}" height="{h}" rx="18" fill="#16181D" fill-opacity=".96"/></g>',
         f'<rect x="{x + .5}" y="{y + .5}" width="{w - 1}" height="{h - 1}" rx="17.5" fill="none" stroke="#FFF" stroke-opacity=".11"/>',
         f'<path d="M{x + 18} {y + .5}H{x + w - 18}" stroke="#FFF" stroke-opacity=".16"/>']
    p = 18
    o.append(f'<path transform="translate({x + p} {y + 16}) scale(.625)" d="{SPARK}" stroke="{TEXT}" stroke-width="2.4" stroke-linecap="round" fill="none"/>')
    o.append(runs(x + p + 22, y + 29, [('inter500', 'From a ticket photo', 13, MUTED, 0)])[0])
    # row 1: expense
    by = y + 62
    o.append(f'<circle cx="{x + p + 14}" cy="{by}" r="14" fill="{CATS[4]}" fill-opacity=".14"/>')
    o.append(f'<path transform="translate({x + p + 6} {by - 8}) scale(.667)" d="{TICKET}" stroke="{CATS[4]}" stroke-width="2.4" stroke-linejoin="round" fill="none"/>')
    o.append(runs(x + p + 38, by + 5, [('inter500', 'Concert · TKT.ge', 15, TEXT, 0)])[0])
    o.append(runs(x + w - p, by + 5, [('mono500', '−90.00', 15, TEXT, 0), (LARI, ' ₾', 15, MUTED, 0)], anchor='end')[0])
    # row 2: linked calendar event
    cy = y + 102
    o.append(f'<circle cx="{x + p + 14}" cy="{cy}" r="14" fill="#FFF" fill-opacity=".07"/>')
    o.append(f'<path transform="translate({x + p + 6} {cy - 8}) scale(.667)" d="{CAL}" stroke="{TEXT}" stroke-width="2.4" stroke-linecap="round" fill="none"/>')
    o.append(runs(x + p + 38, cy + 5, [('inter400', 'Calendar · Sat 20:00', 14, MUTED, 0)])[0])
    # confirm button
    bw, bh = 86, 30
    bx, byy = x + w - p - bw, cy - bh / 2
    o.append(f'<rect x="{r(bx)}" y="{r(byy)}" width="{bw}" height="{bh}" rx="9" fill="#F4F4F5"/>')
    o.append(runs(bx + bw / 2 - text_use('inter600', 'Confirm', 13, 0, 0)[1] / 2, byy + 20, [('inter600', 'Confirm', 13, BG, 0)])[0])
    return ''.join(o)


def copy_block(x, y, ink, muted, dim, wordmark):
    o = [mark_at(x, y, 44)]
    base = y + 22 + 0.727 * 28 / 2
    wm, ww = runs(x + 58, base, [('inter600', NAME, 28, wordmark, -0.02)])
    o.append(wm)
    o.append(runs(x + 58 + ww + 12, base, [(GEO, NAME_KA, 22, dim, 0)])[0])
    o.append(runs(x, y + 118, [('inter600', 'Know what’s safe to spend,', 40, ink, -0.025)])[0])
    o.append(runs(x, y + 166, [('inter600', 'every day until payday.', 40, muted, -0.025)])[0])
    o.append(runs(x, y + 214, [('inter400', 'Bilingual household budgeting with envelopes, paydays,', 18, muted, 0)])[0])
    o.append(runs(x, y + 242, [('inter400', 'live NBG rates and an AI that reads your receipts.', 18, muted, 0)])[0])
    o.append(runs(x, y + 280, [(GEO, 'იცოდე, რამდენის დახარჯვა შეგიძლია ხელფასამდე.', 17, dim, 0)])[0])
    return ''.join(o)


def defs(light=False):
    return ('<defs>' + mark_grad() +
            '<linearGradient id="sf" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#1A1C22" stop-opacity=".96"/><stop offset="1" stop-color="#121318" stop-opacity=".96"/></linearGradient>'
            f'<linearGradient id="ar" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="{ACCENT}" stop-opacity=".16"/><stop offset="1" stop-color="{ACCENT}" stop-opacity="0"/></linearGradient>'
            '<radialGradient id="gl" cx=".5" cy="-.2" r=".8" gradientTransform="matrix(1 0 0 .625 0 0)"><stop offset="0" stop-color="#FFF" stop-opacity=".07"/><stop offset="1" stop-color="#FFF" stop-opacity="0"/></radialGradient>'
            f'<radialGradient id="gm" cx=".5" cy=".5" r=".5"><stop offset="0" stop-color="{GOOD}" stop-opacity="{".10" if not light else ".16"}"/><stop offset="1" stop-color="{GOOD}" stop-opacity="0"/></radialGradient>'
            f'<filter id="sh" x="-30%" y="-30%" width="160%" height="180%"><feGaussianBlur stdDeviation="{12 if light else 14}"/><feOffset dy="10"/><feComponentTransfer><feFuncA type="linear" slope="{.35 if light else .7}"/></feComponentTransfer><feMerge><feMergeNode/><feMergeNode in="SourceGraphic"/></feMerge></filter>'
            '</defs>')


def scene(light, W=1280, H=400, dy=0, rounded=True, footer=False):
    if light:
        ink, muted, dim, word = '#08090C', '#52525B', '#71717A', '#08090C'
        bg = ('<linearGradient id="pg" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#FFFFFF"/><stop offset="1" stop-color="#F1F1F3"/></linearGradient>')
        fill = 'url(#pg)'
    else:
        ink, muted, dim, word = TEXT, MUTED, DIM, TEXT
        bg, fill = '', BG
    rx = ' rx="24"' if rounded else ''
    o = [f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {W} {H}" width="{W}" height="{H}">',
         f'<title>{NAME} — know what’s safe to spend, every day until payday</title>',
         defs(light).replace('</defs>', bg + '</defs>'),
         f'<clipPath id="cl"><rect width="{W}" height="{H}"{rx}/></clipPath>' if rounded else '',
         f'<g clip-path="url(#cl)">' if rounded else '<g>',
         f'<rect width="{W}" height="{H}" fill="{fill}"/>']
    if not light:
        o.append(f'<rect width="{W}" height="{H}" fill="url(#gl)"/>')
    o.append(f'<ellipse cx="{960}" cy="{200 + dy}" rx="360" ry="220" fill="url(#gm)"/>')
    o.append(copy_block(72, 52 + dy, ink, muted, dim, word))
    if light:
        o.append(f'<g filter="url(#sh)"><rect x="690" y="{40 + dy}" width="430" height="278" rx="22" fill="#121318"/></g>')
    o.append(hero_card(690, 40 + dy, 430, 278))
    o.append(agent_card(930, 236 + dy, 300, 132))
    if footer:
        o.append(runs(72, H - 56, [('inter500', 'budget.xenyc.ge', 18, TEXT, 0),
                                   ('inter400', '   ·   Go  ·  React  ·  PostgreSQL  ·  Claude  ·  ', 18, DIM, 0), (GEO, 'ქართული', 18, DIM, 0), ('inter400', ' / English', 18, DIM, 0)])[0])
    if rounded:
        border = '#000' if light else '#FFF'
        o.append(f'<rect x=".5" y=".5" width="{W - 1}" height="{H - 1}" rx="23.5" fill="none" stroke="{border}" stroke-opacity="{".08" if light else ".08"}"/>')
    o.append('</g>' + glyph_defs() + '</svg>\n')
    GLYPHS.clear()
    return ''.join(o)


def write(path, s):
    open(path, 'w').write(s)
    print(f'{len(s.encode()):>7} B  {path}')


if __name__ == '__main__':
    write(OUT + 'logo-mark.svg', logo_mark_svg())
    write(FAV, logo_mark_svg())
    write(OUT + 'logo.svg', logo_svg())
    dark = scene(False)
    write(OUT + 'banner-dark.svg', dark)
    write(OUT + 'banner.svg', dark)
    write(OUT + 'banner-light.svg', scene(True))
    write(OUT + 'social-preview.svg', scene(False, H=640, dy=110, rounded=False, footer=True))
