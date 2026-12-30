#!/usr/bin/env python3
"""Generates the valise-cli logo kit (SVG sources). PNG/ICO export is done with rsvg-convert."""
import os

OUT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "svg")
os.makedirs(OUT, exist_ok=True)

# Palette
TEAL = "#0F766E"
AMBER = "#F59E0B"        # accent on dark / on teal
AMBER_ON_LIGHT = "#D97706"  # slightly deeper for contrast on light backgrounds
INK = "#111827"
SNOW = "#F9FAFB"
NIGHT = "#0B1220"
MUTED = "#9CA3AF"
SOFT = "#E5E7EB"


def mark(body, accent, sw=22):
    """Suitcase with a terminal prompt, drawn in a 512x512 box (content centre y=272)."""
    return (
        f'<g fill="none" stroke-linecap="round" stroke-linejoin="round" stroke-width="{sw}">'
        f'<rect x="96" y="184" width="320" height="232" rx="40" stroke="{body}"/>'
        f'<path d="M192 184V152Q192 128 216 128H296Q320 128 320 152V184" stroke="{body}"/>'
        f'<path d="M200 262L244 298L200 334" stroke="{accent}"/>'
        f'<path d="M272 338H324" stroke="{accent}"/>'
        f'</g>'
    )


# Hand-drawn monospace letters, cell width 44, baseline y=0 (stroke-based, round caps)
GLYPHS = {
    "[": ("b", "M32 -66H20V14H32"),
    "]": ("b", "M12 -66H24V14H12"),
    "v": ("l", "M5 -44L22 0L39 -44"),
    "a": ("l", "M37 -22A17 17 0 1 0 3 -22A17 17 0 1 0 37 -22M37 -44V0"),
    "l": ("l", "M12 -66H24V-5Q24 0 29 0H35"),
    "i": ("l", "M11 -44H22V-5Q22 0 27 0H33"),
    "s": ("l", "M35 -38C30 -45 10 -46 9 -33C8 -22 35 -25 35 -10C35 3 13 2 7 -5"),
    "e": ("l", "M5 -22H39A17 17 0 1 0 34 -10"),
}


def wordmark(letters, brackets, sw=5.2):
    parts = [f'<g fill="none" stroke-linecap="round" stroke-linejoin="round" stroke-width="{sw}">']
    for i, ch in enumerate("[valise]"):
        kind, d = GLYPHS[ch]
        color = brackets if kind == "b" else letters
        parts.append(f'<path transform="translate({i * 44} 0)" d="{d}" stroke="{color}"/>')
    # dot of the i (index 4)
    parts.append(f'<circle cx="{4 * 44 + 22}" cy="-62" r="4.2" fill="{letters}" stroke="none"/>')
    parts.append("</g>")
    return "".join(parts)


# Horizontal logo geometry (derived so the optical gap icon -> wordmark is constant)
S_ICON = 0.55
ICON_LEFT = 20
ICON_TX = ICON_LEFT - 85 * S_ICON           # content x-min of mark is 85 (with stroke)
CY = 130
ICON_TY = CY - 272 * S_ICON
S_WORD = 2.4
WORD_BASE_Y = CY + 26 * S_WORD               # bracket vertical centre is -26 units
ICON_RIGHT = 427 * S_ICON + ICON_TX
WORD_X = ICON_RIGHT + 40 - 17.4 * S_WORD     # left bracket edge = icon right + 40px
LOGO_W = round(WORD_X + (7 * 44 + 26.6) * S_WORD + 20)
LOGO_H = 260


def logo_group(body, accent, letters):
    return (
        f'<g transform="translate({ICON_TX:.2f} {ICON_TY:.2f}) scale({S_ICON})">{mark(body, accent)}</g>'
        f'<g transform="translate({WORD_X:.2f} {WORD_BASE_Y:.2f}) scale({S_WORD})">{wordmark(letters, accent)}</g>'
    )


def write(name, content):
    with open(os.path.join(OUT, name), "w", encoding="utf-8") as f:
        f.write(content)


def svg(w, h, inner, title, bg=None):
    bgrect = f'<rect width="{w}" height="{h}" fill="{bg}"/>' if bg else ""
    return (
        f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {w} {h}" width="{w}" height="{h}" '
        f'role="img" aria-label="{title}"><title>{title}</title>{bgrect}{inner}</svg>\n'
    )


# 1) Icons (square, transparent)
write("valise-icon.svg", svg(512, 512, f'<g transform="translate(0 -16)">{mark(TEAL, AMBER_ON_LIGHT)}</g>', "valise-cli icon"))
write("valise-icon-dark.svg", svg(512, 512, f'<g transform="translate(0 -16)">{mark(SNOW, AMBER)}</g>', "valise-cli icon (dark)"))

# 2) Tile icons (avatar / favicon)
tile_mark = f'<g transform="translate(256 256) scale(0.9) translate(-256 -272)">{mark(SNOW, AMBER)}</g>'
# Tiles use the social-preview palette (NIGHT background, SNOW body, AMBER prompt)
write("valise-icon-tile.svg", svg(512, 512, f'<rect width="512" height="512" rx="112" fill="{NIGHT}"/>{tile_mark}', "valise-cli icon tile"))
write("avatar.svg", svg(512, 512, f'<rect width="512" height="512" fill="{NIGHT}"/>{tile_mark}', "valise-cli avatar"))
write("favicon.svg", svg(512, 512, f'<rect width="512" height="512" rx="96" fill="{NIGHT}"/>'
      f'<g transform="translate(256 256) scale(1.2) translate(-256 -272)">{mark(SNOW, AMBER, 30)}</g>', "valise-cli favicon"))

# 3) Horizontal logo, light and dark
write("valise-logo.svg", svg(LOGO_W, LOGO_H, logo_group(TEAL, AMBER_ON_LIGHT, INK), "valise-cli"))
write("valise-logo-dark.svg", svg(LOGO_W, LOGO_H, logo_group(SNOW, AMBER, SNOW), "valise-cli (dark)"))

# 4) Social preview 1280x640
s = 0.95
lw, lh = LOGO_W * s, LOGO_H * s
lx, ly = (1280 - lw) / 2, 150
font = "Inter, 'Helvetica Neue', Arial, sans-serif"
social = (
    f'<g transform="translate({lx:.1f} {ly}) scale({s})">{logo_group(SNOW, AMBER, SNOW)}</g>'
    f'<text x="640" y="{ly + lh + 80:.0f}" text-anchor="middle" font-family="{font}" font-size="36" font-weight="500" fill="{SOFT}">'
    f'Pack your dev environment. Unpack it anywhere.</text>'
    f'<text x="640" y="{ly + lh + 134:.0f}" text-anchor="middle" font-family="{font}" font-size="24" fill="{MUTED}">'
    f'Interactive environment setup CLI  ·  Open source  ·  MIT</text>'
    f'<rect x="0" y="628" width="1280" height="12" fill="{TEAL}"/>'
)
write("social-preview.svg", svg(1280, 640, social, "valise-cli social preview", bg=NIGHT))

print("logo size", LOGO_W, LOGO_H)
