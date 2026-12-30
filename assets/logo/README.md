# valise-cli brand assets

Palette: NIGHT `#0B1220`, SNOW `#F9FAFB`, AMBER `#F59E0B`, TEAL `#0F766E` (light logo and the bar of the social preview), INK `#111827`.

| File | Use |
|---|---|
| `svg/valise-logo.svg`, `svg/valise-logo-dark.svg` | Horizontal logo for light and dark backgrounds (README) |
| `svg/valise-icon.svg`, `svg/valise-icon-dark.svg` | Icon without background |
| `png/avatar-512.png` | GitHub organization avatar |
| `png/social-preview.png` | Repository social preview (1280x640), upload in Settings |
| `favicon.ico`, `svg/favicon.svg`, `png/apple-touch-icon-180.png` | Website |

`build.py` regenerates the SVG sources into `svg/`. PNG and ICO are exported with `rsvg-convert` and ImageMagick.
