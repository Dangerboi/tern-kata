package view

import "strings"

// MonoRole marks an Issue-id badge (priority and date badges are sans); MonoCSS draws it in the mono
// face, as the `mono` span token does for a span, since a badge takes no span styles.
const MonoRole = "tern-kata.mono"

// MonoCSS draws a badge with MonoRole in the surface's mono face, scaled to the badge's 11px sans text as Tern scales mono
// spans (12.5px) to its 14px sans text, so a mono badge reads no larger than the sans badges beside it.
const MonoCSS = `.sf-badge[data-role~='` + MonoRole + `'] { font-family: var(--mono); font-size: 10px; }`

// SpanMonoCSS restores the mono face for the spans and table columns tern-kata sends as mono. Tern 0.9.38 dropped it: it
// keeps only `code` spans in the mono face and sets `mono` and `num` to tabular figures in the sans face, and `.mono` table
// columns inherit the sans face, while Tern's SDK, typings and design notes still say `mono`, `num`, `path` and Column.Mono
// stay mono. The sizes are the ones 0.9.37 gave them. The selector has no `.sf-sans` prefix: with it the rule did not apply in a
// plugin style sheet. Drop this rule if Tern draws these in the mono face again.
const SpanMonoCSS = `:is(.sf-t-mono, .sf-t-num, .sf-t-path, .sf-tbl-c.mono) { font-family: var(--tv-font, var(--mono)); font-size: 12.5px; letter-spacing: 0; }`

func mono(style string) string { return strings.TrimSpace(style + " mono") }
