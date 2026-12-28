# UI Reference

Visual language for the Aztarn web UI. The look is a current take on the classic Aqua desktop style: a window with soft depth, a translucent sidebar, controls with subtle volume, alternating table rows, the operating system font and a single blue accent. It must read as a professional tool, dense but calm, and not as a generic web template.

Avoid: orange accents, monospace fonts outside raw SIP and code, heavy gradients, glossy "gel" buttons split in half, pinstripe backgrounds, emoji, and anything that copies Apple's identity (window traffic-light buttons, Apple marks).

## Tokens

### Color (light theme)

| Token | Value | Use |
| --- | --- | --- |
| `--bg-desktop` | radial gradient `#E8EDF4` to `#D5DCE6` | Page background behind the window |
| `--window` | `rgba(255,255,255,.86)` | Main window surface |
| `--sidebar` | `rgba(232,237,244,.78)` | Sidebar, translucent |
| `--toolbar` | `rgba(250,251,253,.9)` | Window toolbar |
| `--card` | `#FFFFFF` | Cards |
| `--row-alt` | `#F7F9FC` | Alternating table rows |
| `--fill-subtle` | `#EEF1F5` | Search fields, chips |
| `--border` | `rgba(0,0,0,.08)` | Card and window borders (`.12` for the window) |
| `--divider` | `rgba(0,0,0,.05)` | Row separators |
| `--text` | `#1C1F24` | Primary text |
| `--text-secondary` | `#4B5260` | Secondary text |
| `--text-tertiary` | `#5F6673` | Captions, labels |
| `--accent` | `#1769E0` | Single accent (primary buttons, selection, shapes) |
| `--accent-text` | `#145FCC` | Accent as text (links) |
| `--accent-strong` | `#0F4FAE` | Selected text, hover |
| `--accent-tint` | `rgba(23,105,224,.13)` | Selected sidebar item, badges (`#E7EFFC`) |
| `--ok` | `#2BA84A` | Within threshold, node connected |
| `--sev-critical` | `#E0362C` (text `#C4241B`, tint `#FDECEA`) | Critical findings, SIP error codes, mistakes in a form, actions that cannot be undone |
| `--sev-warning` | `#E8A317` (text `#8C5B00`, tint `#FDF3DC`) | Warning findings, values above a warning threshold |
| `--sev-notice` | `#1769E0` (text `#0F4FAE`, tint `#E7EFFC`) | Notice findings |
| `--sev-info` | `#8A94A3` (text `#4B5260`, tint `#EEF1F5`) | Info findings |
| `--leg-b` | `#8A5CF6` | Second leg in call flows (dashed when probable); calls closed without an end in the chart of the live panel |
| `--cancelled` | `#0E8F8A` | Cancelled calls in the chart of the live panel. The others are `--accent`, `--text-secondary` and an outline: none looks like a severity |
| `--track` | `#E9ECF1` | Track of RTP bars and segmented controls |
| `--raw` | `#F4F6F9` | Block of raw SIP and code |
| `--control-top`, `--control` | `#FFFFFF`, `#F3F5F8` | Gradient of a default button; fields |
| `--control-border` | `rgba(0,0,0,.14)` | Border of controls |
| `--primary-top`, `--primary` | `#2872DB`, `#1769E0` | Gradient of the primary button, with white text |

Red, amber and green are reserved for severity, status and quality scales; they are never decorative. A SIP status from 400 to 699 is red wherever it is shown, in the text of a list and in the arrow and label of a ladder, always and whatever its cause: SIP itself calls it an error, so the color repeats a fact and decides nothing. Aztarn informs and does not alarm: every other observed value, such as a loss or a duration, is shown in the color of the text and complete, and no screen highlights or leaves out a value by its own choice. Only a threshold that an operator set or confirmed gives those a color. With a default threshold, a crossed one has an outline and the sign ▲ in the color of the text, and the name of its severity. A finding's color comes from its effective severity once its threshold was set or confirmed, so the same condition looks different under different analysis profiles.

### Color (dark theme)

| Token | Value |
| --- | --- |
| `--bg-desktop` | radial gradient `#1B1F26` to `#121418` |
| `--window` | `rgba(30,34,40,.92)` |
| `--sidebar` | `rgba(40,45,54,.80)` |
| `--toolbar` | `rgba(34,38,45,.92)` |
| `--card` | `#1E2228` |
| `--row-alt` | `#232830` |
| `--fill-subtle` | `#2A3039` |
| `--border` | `rgba(255,255,255,.10)` (`.14` for the window) |
| `--divider` | `rgba(255,255,255,.06)` |
| `--text` | `#E6E9EE` |
| `--text-secondary` | `#B4BAC4` |
| `--text-tertiary` | `#A0A8B4` |
| `--accent` | `#3D8BF2` |
| `--accent-text` | `#7DB3F8` |
| `--accent-strong` | `#A3CAFB` |
| `--accent-tint` | `rgba(61,139,242,.20)` |
| `--ok` | `#3FBF62` |
| `--sev-critical` | `#F0554B` (text `#FF9A92`, tint `#3A2022`) |
| `--sev-warning` | `#E8A317` (text `#F2C05C`, tint `#372B14`) |
| `--sev-notice` | `#3D8BF2` (text `#A3CAFB`, tint `#1C2C45`) |
| `--sev-info` | `#8A94A3` (text `#B4BAC4`, tint `#2A3039`) |
| `--leg-b` | `#A78BFA` |
| `--cancelled` | `#1F9A93` |
| `--track` | `#343B46` |
| `--raw` | `#171B20` |
| `--control-top`, `--control` | `#363D48`, `#2C323B` |
| `--control-border` | `rgba(255,255,255,.16)` |
| `--primary-top`, `--primary` | `#2872DB`, `#1769E0` |

All text and status colors must meet WCAG 2.1 AA contrast in both themes, on every background where they are used (a test computes it); status is never conveyed by color alone (always a word or icon as well).

### Typography

- Font stack: `-apple-system, BlinkMacSystemFont, "Segoe UI Variable Text", "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif`. No web fonts.
- Raw SIP and code: `ui-monospace, "SF Mono", Menlo, Consolas, monospace` at 11.5 px.
- Sizes: page title 20 px / 700; section title 15 px / 650; body 13 px; captions 11.5–12 px; KPI numbers 30 px / 650 with tabular numerals.
- Numbers in tables and counters use `font-variant-numeric: tabular-nums`.

### Shape and depth

- Window: radius 16 px, border `rgba(0,0,0,.12)`, shadow `0 30px 60px rgba(16,24,40,.18), 0 2px 6px rgba(16,24,40,.08)`.
- Cards: radius 14 px, shadow `0 1px 2px rgba(16,24,40,.05), 0 6px 18px rgba(16,24,40,.06)`.
- Controls: radius 8 px. Default button: gradient `#FFFFFF` to `#F3F5F8`, border `rgba(0,0,0,.14)`, inner top highlight. Primary button: gradient `#2872DB` to `#1769E0`, border `#1459C2`, subtle inner highlight.
- Status dots: 10 px circles with a soft inner shadow (`inset 0 -1px 2px rgba(0,0,0,.25), inset 0 1px 1px rgba(255,255,255,.6)`).
- Live indicator: green dot with a pulsing ring; no animation under reduced motion.

## Layout

- A window on the desktop background, with a left sidebar (210–240 px) and the content area. The work screens (live panel, search, call detail, call comparison) use the full width of the browser, with a small margin; the others are centered with a max width of about 1384 px. The sidebar does not move between both.
- Sidebar: app icon and name, navigation (Live, Search, Quality, Nodes and alerts), contextual lists (trunks with status and active count, nodes with clock offset, saved searches, configuration sections), user and "About" at the bottom.
- Wording follows `docs/speckit/terminology.md`: measurements and observations, thresholds next to values, no judgments.
- Toolbar: page title and subtitle (for example "Updated 1 s ago · 7 of 7 nodes"), segmented control for views, search field, actions (default buttons, one primary).
- Content: cards with 18 px gaps.
- Below 1024 px the sidebar collapses; tables scroll horizontally inside their card.

## Components

- **Segmented control**: track `--track`, selected segment `--control-top` with a small shadow.
- **Search field with tokens**: filters render as blue chips inside the field (`to: *8888`, `trunk: carrier-a`), focus ring `0 0 0 3px rgba(23,105,224,.15)`.
- **Tables**: header 11.5 px tertiary text, rows 13 px with alternating `--row-alt`, numeric columns right-aligned.
- **RTP bars**: two thin capsules per call (6 px high), outbound and inbound, track `--track`, fill blue gradient in both directions. The difference in length shows media in one direction; severity colors are added by 006, for a direction with a finding whose threshold was set or confirmed, and always with its name.
- **Quality strip / heatmap**: rounded 4 px cells, within threshold `#BFE3C8`, above warning threshold `#F6D58A`, above critical threshold `#EE7C73`, with a legend. These colors need a threshold that was set or confirmed; until then cells are `--track`, with an outline and ▲ when a default one is crossed. The value is always written in the cell. "No data" is hatched, different from a cell with 0 calls.
- **Concurrency chart**: area for active calls (accent with light fill), line for calls with findings so far (`--text-secondary`; the color of the severity once its threshold was set or confirmed), dashed gray line for the same period last week; annotation of notable moments.
- **Switch**: 36 × 20 px, blue gradient when on.
- **Badges**: count badges in `--accent-tint`; state badges ("firing") in the critical tint.
- **Call flow ladder**: lanes per node with name and IP header row; messages as arrows with the label above; an answer from 400 to 699 in red; leg A solid accent, leg B `--leg-b` dashed when probable; duplicates in gray; time-correction marker "+4 ms" in the label; selected row tinted `rgba(23,105,224,.10)`; rows virtualized.
- **Raw SIP pane**: block in `--raw` with monospace text, wrapped, scrollable.
- **Diagnostics panel**: header with the analysis profile in use and a "Re-evaluate" control; findings list ordered by severity, each with severity dot and its name, rule name, measured value against threshold, evidence links (jump to message, stream or time range), acknowledge and suppress actions; suggestions in a separate collapsible section shown only when the user's assistance level includes them.
- **About dialog**: centered card with the 64 px icon, "Aztarn", version with commit and its date, the Wellington quotation in italics with its attribution, "Made by Benjamín Peker" and the link https://peker.cloud, "Free software · GNU AGPL v3 or later" with a link to the license text, a "Source code" link to the running version, and a Close button. The sidebar footer repeats the "Source code" link. It does not explain the name or the icon.

## Screens

The reference mockups cover: Login, Live panel, Call detail, Search, Nodes and alerts, and About. Their content and behavior are specified in `specs/005-web-ui/spec.md`. Mockups were drawn with Spanish copy; the product's default language is English and every string comes from the message catalogs.

## Brand

- Icon: `assets/brand/aztarn-icon.svg`, a white snail leaving a dotted trail on the blue gradient tile. The sidebar and login use it; small sizes use the favicon.
- Mark without background (single color, uses `currentColor`): `assets/brand/aztarn-mark.svg`.
- Favicon (simplified for 16–32 px, thicker strokes, no trail): `assets/brand/favicon.svg`.
- Wordmark: "aztarn" in lowercase, system font, weight 700, letter spacing -0.03em, next to the icon.
