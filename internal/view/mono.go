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
// stay mono. The size is 0.9.37's 12.5px at the surface's 13px text, as a share of the size around the span (0.96em), so a
// span in smaller or larger text keeps its proportion; a mono span inside a mono column is not scaled twice. Tern puts a
// plugin sheet inside its surface (it reaches no other pane or Tern's chrome), and the surface's root is the `.sf-sans`
// element itself, not a parent of the spans, so a `.sf-sans` prefix has nothing to match as an ancestor and the rule would
// not apply: the selector has none. Drop this rule if Tern draws these in the mono face again.
const SpanMonoCSS = `:is(.sf-t-mono, .sf-t-num, .sf-t-path, .sf-tbl-c.mono) { font-family: var(--tv-font, var(--mono)); font-size: 0.96em; letter-spacing: 0; }
:is(.sf-t-mono, .sf-t-num, .sf-t-path, .sf-tbl-c.mono) :is(.sf-t-mono, .sf-t-num, .sf-t-path) { font-size: inherit; }`

func mono(style string) string { return strings.TrimSpace(style + " mono") }
