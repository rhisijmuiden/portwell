# Portwell house style

Portwell is a harbour for files: a safe place where data comes in, is stored
and goes out again. The style is calm, technical and trustworthy, with one
warm accent that gives it character.

## Logo

| File | Use |
| --- | --- |
| `logo/portwell-mark.svg` | App icon, favicon, sidebar, installers |
| `logo/portwell-mark-mono.svg` | Single colour (uses `currentColor`), e.g. on photos or in mail footers |
| `logo/portwell-logo.svg` | Mark + wordmark for README, mails, login screen |

The mark is a **P** (port) above a **wave** (well / water): a rounded
square in a Harbor gradient, a white P and a Beacon-amber wave.

- Keep clear space of at least 25% of the mark's width around it.
- Minimum size: 16 px (favicon), 24 px in UI.
- Do not recolour, rotate, stretch or add effects. Use the mono version when
  the colour version does not fit.
- The wordmark is lowercase **portwell**, Inter semibold, with "well" in
  Harbor 600. In running text write "Portwell".

## Colour

| Role | Token | Light | Dark |
| --- | --- | --- | --- |
| Primary (Harbor) | `--pw-primary` | `#0F7F84` Harbor 600 | `#3CBDBC` Harbor 400 |
| Accent (Beacon) | `--pw-accent` | `#F7B23B` | `#F7B23B` |
| Background | `--pw-bg` | `#F4F7F9` | `#0B1117` |
| Surface (cards) | `--pw-surface` | `#FFFFFF` | `#121A21` |
| Sidebar | `--pw-sidebar` | `#0B1117` | `#070C10` |
| Text | `--pw-fg` | `#121A21` | `#EBF0F3` |
| Muted text | `--pw-fg-muted` | `#647481` | `#8B9AA7` |
| Success / Warning / Danger / Info | `--pw-success` … | `#17A35B` / `#D2730B` / `#E5484D` / `#2F80ED` | |

Full scales (Harbor 50–950, Beacon 50–900, Ink 0–950) are in
[`tokens.json`](tokens.json) and [`tokens.css`](tokens.css).

Rules:
- Harbor is the action colour: primary buttons, links, active menu item,
  focus ring. One primary button per view.
- Beacon is a highlight, never a button colour for normal actions. Use it for
  "new", update available, and the logo wave.
- Status colours are only for status. Always pair them with an icon or text,
  never colour alone (accessibility).
- The admin sidebar is always dark (Ink 950), in both themes, so the
  navigation is recognisable at a glance.
- Text contrast meets WCAG 2.1 AA (4.5:1 body text, 3:1 large text/icons).

## Typography

- **Inter** (variable) for all UI text; **JetBrains Mono** for paths,
  versions, hashes, commands and logs. Both are bundled (no CDN), because
  Portwell often runs on servers without internet access.
- Scale: 12 / 13 / 14 (body) / 16 / 20 / 24 / 30 px. Headings semibold
  (600), letter-spacing −0.01em on 20 px and up.
- Use sentence case for titles, menu items and buttons ("Check for updates",
  not "Check For Updates").

## Shape, space and depth

- Spacing on a 4 px grid; page padding 24–32 px; card padding 20–24 px.
- Radius: 6 px (inputs, small buttons), 10 px (buttons, menu items), 14 px
  (cards, dialogs), 20 px (large panels).
- Borders are 1 px `--pw-border`; shadows are soft and used only for
  floating layers (menus, dialogs, toasts) and the hover state of cards.
- Motion: 120–280 ms with `cubic-bezier(0.2, 0.8, 0.2, 1)`; respect
  `prefers-reduced-motion`.

## Layout

- **Admin panel:** fixed dark sidebar on the left (256 px, collapses to a
  drawer below 1024 px) with grouped menu items and icons; a light top bar
  with page title, language switch, theme switch and the **Info** button.
- **User file browser** (phase 3): same top bar, wide content area for
  drag & drop, presence avatars in the folder header.
- Icons: [Lucide](https://lucide.dev), 1.75 px stroke, 16–20 px.

## Voice

Clear, short and friendly. Say what happens and what the user can do next.
English is the default language; every string also exists in Dutch.

| Do | Don't |
| --- | --- |
| "Update installed. Portwell restarts in a few seconds." | "Operation completed successfully." |
| "Couldn't reach GitHub. Check the server's internet access." | "Error 502." |
