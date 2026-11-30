// Draws the TSP node tree with GPUI. Each kind maps its documented props (tern-sdk's ui package) to elements and its
// pointer actions to TSP events; `v` is the view, which owns the connection and the state that outlives a render (scroll
// handles, the drag, the open context menu, calendar months).

import { div, svg } from "gpui-kit";
import { v_flex, h_flex, TextView, Popup, HoverCard } from "gpui-base";
import { settings } from "herdr";

const GAP = { none: 0, xs: 2, sm: 4, md: 8, lg: 14, xl: 20 };
const CH = 7.8; // a mono character at text size 13
const LINE = 20;
// A list item's least height, in px.
const ITEM_PX = 24;
const ICON_DIR = "mods/kata-spike/icons";
const ICONS = new Set(["bell", "branch", "check", "clock", "columns", "copy", "cpu", "file", "file-plus", "folder-go", "folder-plus",
  "funnel", "gauge", "history", "inbox", "kanban", "key", "key-round", "link", "more", "pen", "play", "plus", "repeat", "search",
  "send", "server", "tag", "timer", "trash", "undo", "user", "users", "x", "chev", "chev-r", "chev-up", "arrow-left", "arrow-right",
  "info", "help", "lock", "minus", "doc", "folder", "grip", "x-circle"]);
const GLYPHS = { warn: "⚠", "slash-circle": "⊘", dot: "•" };

const MONTHS = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];
// An anchored overlay's width when its size gives none, a context menu's least width, and their gap from the press that
// opened them, in px.
const MENU_WIDTH = 420;
export const CONTEXT_MENU_WIDTH = 200;
const PRESS_GAP = 6;
// The least height a panel opened at a press gets, in px, however close to the edge the press was.
const MIN_ROOM = 120;
// The height of a capped list's empty text (Loading…, Nothing matches), in px.
const EMPTY_PX = 36;

/**
 * Where a panel opens at a press (window px, from the view's origin) in a view of size (window px): on the side of the press
 * with more room. An "end" panel (a card's More menu, w px wide) ends at the press. A "start" panel (a context menu, at least
 * w px wide) opens toward the wider side of the press, starting or ending there, moved in so its least width fits; it stays
 * inside the view while it is no wider than that side. spot is the absolute box to put the panel in; room is the height the
 * panel may take there.
 */
export function pressSpot(at, size, w, edge) {
  const zoom = settings().zoom || 1;
  const x = at.x / zoom;
  const y = at.y / zoom;
  const width = (size?.width ?? 0) / zoom;
  const height = (size?.height ?? 0) / zoom;
  let spot = div().absolute();
  if (edge === "end") spot = spot.left(Math.max(0, x - w));
  else if (width - x >= x) spot = spot.left(Math.max(0, Math.min(x, width - w)));
  else spot = spot.right(Math.max(0, Math.min(width - x, width - w)));
  const below = height - y >= y;
  return {
    spot: below ? spot.top(y + PRESS_GAP) : spot.bottom(Math.max(0, height - y + PRESS_GAP)),
    room: Math.max(MIN_ROOM, (below ? height - y : y) - PRESS_GAP),
  };
}

// Issue list cell boxes, in characters (internal/view/stripes.go cellBoxCSS and view.go): the gap before a cell and the widths
// of the fixed columns. The id, owner and date widths come in the row's role.
const CELL_GAP = 2;
const PRIO_W = 8;
const STATUS_W = 6;
const KIDS_W = 8;
const UPDATED_W = 8;

/** A prop as text: a string, a number, or the text of a span list. */
export function str(v) {
  if (v == null) return "";
  if (typeof v === "string") return v;
  if (typeof v === "number" || typeof v === "boolean") return String(v);
  if (Array.isArray(v)) return v.map(str).join("");
  if (typeof v === "object") return str(v.t ?? v.text ?? v.label ?? "");
  return "";
}

/** The theme color of a tone, or null for the default text color. */
export function tone(t, name) {
  switch (name) {
    case "accent": return t.accent;
    case "muted": return t.muted;
    case "dim": return t.dim;
    case "success": return t.ansi2;
    case "warning": return t.ansi3;
    case "error": case "bad": return t.ansi1;
    case "info": return t.ansi4;
    case "user": return t.ansi5;
    case "pending": return t.working;
    default: return null;
  }
}

function roles(p) {
  return (p.role ?? "").split(" ").filter(Boolean);
}

/** A length prop ("10ch", "3lines", a fraction) in pixels, or a percentage string for a fraction. */
function extent(v) {
  if (typeof v === "number") return v >= 1 ? "100%" : `${Math.round(v * 100)}%`;
  if (typeof v !== "string") return null;
  const n = parseFloat(v);
  if (v.endsWith("ch")) return n * CH;
  if (v.endsWith("lines")) return n * LINE;
  if (v.endsWith("px")) return n;
  return null;
}

export class Renderer {
  constructor(v) {
    this.v = v;
    // inert draws without pointer handlers: the view sets it while it draws the regions under a modal overlay.
    this.inert = false;
  }

  get host() {
    return this.v.host;
  }

  send(ev) {
    this.host.event({ sf: this.host.surfaceID(), ...ev });
  }

  action(node, act, extra = {}) {
    if (typeof act !== "string" || !act) return false;
    this.send({ ev: "action", id: node.id, act, ...extra });
    return true;
  }

  icon(name, t, size = 14, color = null) {
    if (!name) return null;
    if (ICONS.has(name)) {
      let el = svg(`${ICON_DIR}/${name}.svg`).flex_none().size(size);
      return color ? el.text_color(color) : el;
    }
    const el = div().flex_none().text_size(size - 1).child(GLYPHS[name] ?? "•");
    return color ? el.text_color(color) : el;
  }

  /** One span. o.box is a minimum width in characters; o.wrap lets the text wrap; o.plain drops its colors (a selected row's). */
  span(s, t, o = {}) {
    if (typeof s === "string") s = { t: s };
    const styles = (s.s ?? "").split(" ");
    let el = o.wrap ? div().flex_shrink_1().min_w(0).child(str(s.t)) : div().flex_none().whitespace_nowrap().child(str(s.t));
    if (o.box != null) el = el.min_w(o.box * CH);
    for (const st of styles) {
      const c = tone(t, st);
      if (c && !o.plain) el = el.text_color(c);
      if (st === "strong" || st === "title" || st === "bold") el = el.font_semibold();
      if (st === "title") el = el.text_size(15);
      if (st === "mono" || st === "num" || st === "path") el = el.font_family(settings().font_family).text_size(12.5);
      if (st === "code") el = el.font_family(settings().font_family).text_size(12).px(4).rounded(4).bg(t.raised).border_1().border_color(t.border);
      if (st === "link" && !o.plain) el = el.text_color(t.accent).underline();
      if (st === "strike") el = el.line_through();
    }
    return el;
  }

  /** Rich text: a string or a span list. o.boxes gives each span a minimum width in characters, by index; see span. */
  spans(rich, t, o = {}) {
    if (rich == null || rich === "") return [];
    if (!Array.isArray(rich)) return [this.span({ t: str(rich) }, t, o)];
    return rich.map((s, i) => this.span(s, t, { ...o, box: o.boxes?.[i] ?? null }));
  }

  children(n, t, skip = null) {
    return n.c.filter((c) => !c.p.hidden && !(skip && skip.has(c.id))).map((c) => this.node(c, t));
  }

  /** The node a slot prop names (a card's head, end or foot): the child whose id the prop holds. */
  slot(n, name) {
    const id = n.p[name];
    if (typeof id !== "string") return null;
    return n.c.find((c) => c.id === id) ?? null;
  }

  /** Flex and size props every node takes. */
  box(el, p) {
    if (p.grow) el = el.flex_grow(p.grow).min_w(0);
    if (typeof p.basis === "number") el = el.flex_basis(`${Math.round(p.basis * 100)}%`);
    if (p.shrink === 0) el = el.flex_shrink_0();
    const minW = extent(p.min?.w); const minH = extent(p.min?.h);
    const maxW = extent(p.max?.w); const maxH = typeof p.max === "object" ? extent(p.max?.h) : null;
    if (minW != null) el = el.min_w(minW);
    if (minH != null) el = el.min_h(minH);
    if (maxW != null && maxW !== "100%") el = el.max_w(maxW);
    if (maxH != null && maxH !== "100%") el = el.max_h(maxH).overflow_hidden();
    if (p.mark) el = el.bg(this.v.theme.selection ?? this.v.theme.selected);
    return el;
  }

  flex(el, p) {
    el = this.box(el, p);
    if (p.gap) el = el.gap(GAP[p.gap] ?? 4);
    if (p.align === "center") el = el.items_center();
    if (p.align === "start") el = el.items_start();
    if (p.align === "end") el = el.items_end();
    if (p.align === "stretch") el = el.items_stretch();
    if (p.justify === "between") el = el.justify_between();
    if (p.justify === "end") el = el.justify_end();
    if (p.justify === "center") el = el.justify_center();
    if (p.wrap === true) el = el.flex_wrap();
    return el;
  }

  /**
   * Pointer actions: click and double click, the context menu, presses that count as inside for an outside action, the
   * tooltip and the hovercard.
   */
  pointer(el, n, t) {
    if (this.inert) return el;
    const a = n.p.actions;
    if (a?.click || a?.dblclick) {
      el = el.cursor_pointer().on_click((e, cx) => {
        if (this.v.dragMoved) return;
        if (e.click_count >= 2 && this.action(n, a.dblclick)) return;
        this.action(n, a.click);
      });
    }
    if (Array.isArray(a?.menu) && a.menu.length) {
      el = el.on_mouse_down("right", (e, cx) => {
        this.v.openMenu(n, a.menu, e);
        cx.notify();
        cx.stop_propagation();
      });
    }
    if (a?.outside) el = el.on_mouse_down("left", () => this.v.pressedInside.add(n.id));
    if (typeof n.p.title === "string" && n.p.title) el = el.tooltip(n.p.title);
    if (n.p.hovercard) {
      return HoverCard.new(`${n.id}.hc`).open_delay(400).trigger(el)
        .content(v_flex().p(10).gap(4).rounded(8).border_1().border_color(t.border).bg(t.popover).max_w(420).child(this.node(this.loose(n.p.hovercard, `${n.id}.hc`), t)));
    }
    return el;
  }

  /** A hovercard tree: nodes without ids ({k, p, c}), given ids under owner so elements stay distinct. */
  loose(tree, owner) {
    const n = { id: owner, k: tree.k, p: tree.p ?? {}, c: [], parent: null };
    n.c = (tree.c ?? []).map((c, i) => ({ ...this.loose(c, `${owner}.${i}`), parent: n }));
    return n;
  }

  node(n, t) {
    try {
      return this.kind(n, t);
    } catch (e) {
      return div().text_size(11).text_color(t.ansi1).child(`[${n.k} ${n.id}: ${e?.message ?? e}]`);
    }
  }

  kind(n, t) {
    const p = n.p;
    switch (n.k) {
      case "col":
      case "row": {
        let el = this.flex(n.k === "col" ? v_flex() : h_flex(), p).id(n.id || "anon").min_h(0);
        if (roles(p).includes("tern-kata.column")) el = el.overflow_hidden();
        if (roles(p).includes("tern-kata.lane")) el = this.lane(el, n, t);
        if (roles(p).includes("tern-kata.stripe")) el = el.bg(this.v.shade(0.05));
        const c = tone(t, p.tone);
        if (c && p.actions) el = el.text_color(c);
        return this.pointer(el.children(this.children(n, t)), n, t);
      }
      case "text": {
        let el = this.box(h_flex().id(n.id || "anon").min_w(0), p);
        if (p.wrap === "none") el = el.overflow_hidden().whitespace_nowrap();
        else el = el.flex_wrap();
        if (p.lines) el = el.max_h(p.lines * LINE).overflow_hidden();
        const c = tone(t, p.tone);
        if (c) el = el.text_color(c);
        const wrap = p.wrap !== "none";
        el = el.children(p.spans ? this.spans(p.spans, t, { wrap }) : [this.span({ t: str(p.text) }, t, { wrap })]);
        return this.pointer(el, n, t);
      }
      case "md":
        return TextView.markdown(n.id || "md", p.text ?? "").selectable(true);
      case "code":
        return div().id(n.id).p(8).rounded(6).bg(t.raised).font_family(settings().font_family).text_size(12).child(str(p.text));
      case "badge":
        return this.pointer(this.box(h_flex().id(n.id || "anon").flex_none().gap(3).px(6).h(18).items_center().rounded(9)
          .text_size(roles(p).includes("tern-kata.mono") ? 10.5 : 11)
          .when(roles(p).includes("tern-kata.mono"), (el) => el.font_family(settings().font_family))
          .bg(this.v.shade(0.08)).text_color(tone(t, p.tone) ?? t.foreground), p)
          .when(!!p.icon, (el) => el.child(this.icon(p.icon, t, 11)))
          .child(str(p.text ?? p.label)), n, t);
      case "button":
        return this.button(n, t);
      case "icon":
        return this.icon(p.name, t, 14, tone(t, p.tone)) ?? div();
      case "spacer":
        return div().flex_none().h(GAP[p.size] ?? 6);
      case "rule":
        // A labelled rule heads a section (a menu's Pages, Actions).
        if (p.label) return h_flex().flex_none().h(ITEM_PX).items_end().px(6).pb(2).text_size(11).text_color(t.dim).child(str(p.label));
        return div().flex_none().h(1).bg(tone(t, p.tone) ?? t.border).opacity(p.tone ? 0.6 : 1);
      case "kbd":
        return div().px(4).rounded(4).bg(t.raised).border_1().border_color(t.border).text_size(11).child(str(p.text));
      case "input":
      case "editor":
        return this.v.field(n, t);
      case "field":
        return this.formField(n, t);
      case "list":
        return this.list(n, t);
      case "item":
        return this.item(n, t, false, null);
      case "table":
        return this.table(n, t);
      case "card":
        return this.card(n, t);
      case "section":
        return v_flex().id(n.id).gap(6)
          .when(!!p.title, (el) => el.child(div().font_semibold().text_color(t.muted).child(str(p.title))))
          .children(this.children(n, t));
      case "overlay":
        return this.overlay(n, t);
      case "empty":
        return v_flex().id(n.id).p(12).gap(4).items_center().text_color(t.muted)
          .when(p.icon !== "", (el) => el.child(this.icon(p.icon || "inbox", t, 20) ?? div()))
          .when(!!p.title, (el) => el.child(h_flex().font_semibold().children(this.spans(p.title, t))))
          .when(!!p.text, (el) => el.child(h_flex().text_size(12).children(this.spans(p.text, t))))
          .children(this.children(n, t));
      case "select":
        return this.select(n, t);
      case "switch":
        return this.switchControl(n, t);
      case "tabs":
        return this.tabs(n, t);
      case "toast":
        return this.toast(n, t);
      case "progress":
        return this.progress(n, t);
      case "calendar":
        return this.calendar(n, t);
      default:
        return v_flex().id(n.id || "anon").child(div().text_size(11).text_color(t.dim).child(`[${n.k}]`)).children(this.children(n, t));
    }
  }

  button(n, t) {
    const p = n.p;
    const disabled = !!p.disabled;
    const variant = p.variant ?? "default";
    const quiet = variant === "quiet" || variant === "ghost";
    let el = h_flex().id(n.id).flex_none().gap(5).items_center().rounded(6)
      .px(p.size === "sm" || (!p.text && p.icon) ? 5 : 10).h(p.size === "sm" ? 22 : 26);
    if (variant === "primary") el = el.bg(t.solid).text_color(t.solid_foreground);
    else if (variant === "danger") el = el.bg(t.ansi1).text_color(t.background);
    else if (quiet) el = el.text_color(t.muted).hover((s) => s.bg(t.hover).text_color(t.foreground));
    else el = el.border_1().border_color(t.border).bg(t.raised).hover((s) => s.bg(t.hover));
    if (disabled) el = el.opacity(0.5);
    el = el.when(!!p.icon, (e) => e.child(this.icon(p.icon, t, 14)))
      .when(!!p.text, (e) => e.child(str(p.text)))
      .when(Array.isArray(p.keys) && p.keys.length > 0, (e) => e.child(div().text_size(10.5).text_color(t.dim).child(p.keys.join("+"))));
    return disabled ? el : this.pointer(el, n, t);
  }

  formField(n, t) {
    const p = n.p;
    const problem = p.error ?? p.warning;
    const row = p.variant === "row" || p.variant === "grid";
    const label = h_flex().gap(2).text_size(12).text_color(t.muted)
      .when(row && p.variant === "grid", (el) => el.w((extent(p.labelWidth) ?? 12 * CH)))
      .children(this.spans(p.label, t))
      .when(!!p.required, (el) => el.child(div().text_color(t.ansi1).child("*")));
    const controls = (row ? h_flex().flex_1().min_w(0).gap(6) : v_flex().gap(4)).children(this.children(n, t));
    let el = (row ? h_flex().gap(8).items_center() : v_flex().gap(4)).id(n.id);
    el = el.when(!!p.label, (e) => e.child(label)).child(controls);
    if (problem) el = el.child(h_flex().text_size(11.5).text_color(p.error ? t.ansi1 : t.ansi3).children(this.spans(problem.text ?? problem, t)));
    else if (p.hint) el = el.child(h_flex().text_size(11.5).text_color(t.dim).children(this.spans(p.hint, t)));
    return this.box(el, p);
  }

  card(n, t) {
    const p = n.p;
    const head = this.slot(n, "head");
    const end = this.slot(n, "end");
    const foot = this.slot(n, "foot");
    const skip = new Set([head?.id, end?.id, foot?.id].filter(Boolean));
    const ring = p.selected ? t.accent : tone(t, p.tone) ?? t.border;
    const bare = p.variant === "bare";
    const collapsed = !!p.collapsible && (this.v.collapsed.get(n.id) ?? !!p.collapsed);
    let el = v_flex().id(n.id).gap(6);
    if (!bare) el = el.p(p.inset ? 0 : 10).rounded(8).border_1().border_color(ring).bg(t.surface);
    if (p.selected) el = el.border_2();
    const headText = typeof p.head === "string" && !head ? p.head : Array.isArray(p.head) ? p.head : null;
    if (head || headText || end || p.icon || p.meta || p.status) {
      let h = h_flex().id(`${n.id}.h`).gap(6).items_center()
        .when(!!p.icon, (e) => e.child(this.icon(p.icon, t, 14)))
        .child(h_flex().flex_1().min_w(0).gap(6).items_center()
          .when(!!head, (e) => e.child(this.node(head, t)))
          .when(!!headText, (e) => e.child(h_flex().font_semibold().children(this.spans(headText, t))))
          .when(!!p.meta, (e) => e.child(h_flex().text_color(t.muted).children(this.spans(p.meta, t)))))
        .when(!!p.status, (e) => e.child(div().px(6).rounded(8).text_size(11).bg(this.v.shade(0.08)).child(str(p.status))))
        .when(!!end, (e) => e.child(this.node(end, t)));
      if (p.collapsible && !this.inert) {
        h = h.cursor_pointer().on_click((_e, cx) => {
          this.v.collapsed.set(n.id, !collapsed);
          this.send({ ev: "toggle", id: n.id, collapsed: !collapsed });
          cx.notify();
        });
      }
      el = el.child(h);
    }
    if (!collapsed) el = el.children(this.children(n, t, skip));
    if (foot) el = el.child(this.node(foot, t));
    el = this.box(el, p);
    if (p.drop || n.parent?.p?.drag) el = this.dragTarget(el, n, t);
    if (this.v.drag?.id === n.id && this.v.dragMoved) el = el.opacity(0.4);
    if (n.parent?.p?.drag) el = this.dragSource(el, n, n.parent);
    return this.pointer(el, n, t);
  }

  // Drag and drop (the drag and drop props). A press on a child of a drag container arms a drag; moving past a few pixels
  // starts it. While it moves, the innermost target under the pointer (a child of a drag container, or a node with drop) is
  // dropOver; the release (the view's finishDrag) reorders within the container or sends the drop target's act.
  dragSource(el, n, list) {
    if (this.inert) return el;
    // The press point within the node and its width, so the drag preview (main.js dragPreview) sits where the press took it.
    return el.when(this.v.dragMoved && this.v.drag?.id === n.id, (e) => e.opacity(0.4)).on_mouse_down("left", (e, cx) => {
      const dx = e.local_position?.x ?? 0;
      const dy = e.local_position?.y ?? 0;
      this.v.drag = { id: n.id, list: list.id, x: e.position.x, y: e.position.y, dx, dy, w: e.bounds?.width ?? 0 };
      this.v.dragMoved = false;
    });
  }

  dragTarget(el, n, t) {
    if (this.inert) return el;
    const over = this.v.dragMoved && this.v.dropOver?.id === n.id;
    return el.on_mouse_move((e, cx) => {
      if (!this.v.drag || this.v.dropClaimed) return;
      this.v.dropClaimed = true; // mouse moves reach the innermost element first
      const after = e.local_position && e.bounds ? e.local_position.y > e.bounds.height / 2 : true;
      const was = this.v.dropOver;
      this.v.dropOver = { id: n.id, after };
      if (was?.id !== n.id || was?.after !== after) cx.notify();
    }).when(over, (e) => (n.k === "card" ? (this.v.dropOver.after ? e.border_b_2() : e.border_t_2()).border_color(t.accent) : e.border_color(t.accent)));
  }

  lane(el, n, t) {
    if (!n.p.drop) return el;
    return this.dragTarget(el.rounded(8).p(4).border_1().border_color(t.canvas ?? t.background), n, t);
  }

  list(n, t) {
    const p = n.p;
    const handle = this.v.scrolls.get(n.id);
    const cards = n.c.some((c) => c.k === "card");
    let el = this.box(v_flex().id(n.id).min_h(0).overflow_y_scrollbar(), { ...p, max: undefined });
    // A list capped at some rows (max.lines, one per item) gets that height outright: a scroll area that sizes to its
    // content lays out at zero. An empty one keeps room for its empty text. A number in max is a fraction of the window
    // (MaxFrac), which only lists that fill use.
    const rows = p.max?.lines;
    if (p.grow || roles(p).includes("tern-kata.fill")) el = el.flex_1();
    else if (rows > 1 && !cards) {
      const tall = n.c.reduce((h, c) => h + (c.p.hidden ? 0 : c.k === "rule" && !c.p.label ? 1 : ITEM_PX), 0);
      if (tall > 0 || p.empty) el = el.h(tall > 0 ? Math.min(tall, rows * ITEM_PX) : EMPTY_PX);
    }
    if (handle) el = el.track_scroll(handle);
    if (cards) el = el.gap(6);
    const shown = n.c.filter((c) => !c.p.hidden);
    if (shown.length === 0 && p.empty) return el.child(h_flex().p(6).text_color(t.muted).children(this.spans(p.empty, t)));
    return el.children(shown.map((c) => (c.k === "item" ? this.item(c, t, c.id === p.selected, n) : this.node(c, t))));
  }

  /** The minimum widths of an Issue list row's cells, from its role (tern-kata.row, id<N>, ow<N>, dt<N>, no*). */
  rowBoxes(p) {
    const r = roles(p);
    if (!r.includes("tern-kata.row")) return null;
    const num = (prefix) => {
      const tok = r.find((x) => x.startsWith(prefix) && /^\d+$/.test(x.slice(prefix.length)));
      return tok ? Number(tok.slice(prefix.length)) : null;
    };
    const id = num("tern-kata.id") ?? 4;
    const ow = num("tern-kata.ow");
    const dt = num("tern-kata.dt");
    const label = [id, r.includes("tern-kata.nopr") ? 0 : CELL_GAP + PRIO_W, r.includes("tern-kata.nost") ? 0 : CELL_GAP + STATUS_W];
    const value = [dt != null ? CELL_GAP + dt : 0, r.includes("tern-kata.nokd") ? 0 : KIDS_W, ow != null ? CELL_GAP + ow : 0, CELL_GAP + UPDATED_W];
    return { label, value };
  }

  item(n, t, selected, list) {
    const p = n.p;
    const boxes = this.rowBoxes(p);
    const rowStyle = !!boxes;
    let el = h_flex().id(n.id).flex_none().min_h(ITEM_PX).px(6).gap(10).rounded(5).items_center().overflow_hidden();
    if (selected) el = el.bg(rowStyle ? t.accent : t.selected).when(rowStyle, (e) => e.text_color(t.accent_foreground));
    else {
      if (roles(p).includes("tern-kata.stripe")) el = el.bg(this.v.shade(0.05));
      el = el.hover((s) => s.bg(this.v.shade(0.12)));
    }
    if (p.disabled) el = el.opacity(0.5);
    const plain = selected && rowStyle;
    const muted = plain ? t.accent_foreground : t.muted;
    el = el.when(!!p.icon, (e) => e.child(this.icon(p.icon, t, 14)))
      .child(h_flex().flex_1().min_w(0).overflow_hidden().whitespace_nowrap().children(this.spans(p.label, t, { boxes: boxes?.label, plain }))
        .when(!!p.detail && str(p.detail).trim() !== "", (e) => e.child(h_flex().pl(8).text_color(muted).children(this.spans(p.detail, t, { plain })))));
    if (p.value) el = el.child(h_flex().flex_none().whitespace_nowrap().text_color(muted).children(this.spans(p.value, t, { boxes: boxes?.value, plain })));
    if (Array.isArray(p.hint)) el = el.children(p.hint.map((k) => div().px(4).rounded(4).text_size(10.5).bg(t.raised).child(k)));
    if (selected && rowStyle) el = el.text_color(t.accent_foreground);
    if (list && !p.disabled && !this.inert) {
      el = el.cursor_pointer().on_click((e, cx) => {
        if (e.click_count >= 2) {
          if (this.action(n, p.actions?.dblclick)) return;
          this.send({ ev: "activate", id: list.id, item: n.id });
          return;
        }
        this.send({ ev: "select", id: list.id, item: n.id });
        this.action(n, p.actions?.click);
      });
      if (Array.isArray(p.actions?.menu) && p.actions.menu.length) {
        el = el.on_mouse_down("right", (e, cx) => {
          this.send({ ev: "select", id: list.id, item: n.id });
          this.v.openMenu(n, p.actions.menu, e);
          cx.notify();
          cx.stop_propagation();
        });
      }
      if (list.p.drag) el = this.dragSource(el, n, list);
      if (p.drop || list.p.drag) el = this.dragTarget(el, n, t);
      if (typeof p.title === "string" && p.title) el = el.tooltip(p.title);
      return el;
    }
    return this.pointer(el, n, t);
  }

  table(n, t) {
    const p = n.p;
    const cols = p.cols ?? [];
    const rows = p.rows ?? [];
    const cellText = (v) => {
      if (v == null) return { text: "" };
      if (typeof v === "string" || Array.isArray(v)) return { text: v };
      return v;
    };
    const cell = (c, v, head) => {
      const cv = head ? { text: v } : cellText(v);
      let el = h_flex().gap(4).items_center().px(4).overflow_hidden().whitespace_nowrap();
      el = c.grow ? el.flex_1().min_w(0) : el.flex_none().min_w(c.mono ? 60 : 90);
      if (c.align === "end") el = el.justify_end();
      if (c.mono && !head) el = el.font_family(settings().font_family).text_size(12.5);
      if (cv.dot) el = el.child(div().size(7).rounded(4).bg(tone(t, cv.dot) ?? t.muted));
      if (cv.icon) el = el.child(this.icon(cv.icon, t, 13, tone(t, cv.tone)));
      return el.children(this.spans(cv.text, t));
    };
    if (rows.length === 0 && p.empty) return h_flex().p(6).text_color(t.muted).children(this.spans(p.empty, t));
    return v_flex().id(n.id).gap(1)
      .child(h_flex().h(22).items_center().text_size(12).text_color(t.muted).children(cols.map((c) => cell(c, c.head ?? "", true))))
      .children(rows.map((r, i) => {
        let row = h_flex().id(`${n.id}.r.${r.id ?? i}`).h(24).items_center().rounded(4)
          .children(cols.map((c) => cell(c, r.cells?.[c.id])));
        if (r.id === p.selected) row = row.bg(t.selected);
        else row = row.hover((s) => s.bg(this.v.shade(0.12)));
        if (r.disabled) return row.opacity(0.5);
        if (this.inert) return row;
        row = row.cursor_pointer().on_click((e, cx) => {
          this.send({ ev: e.click_count >= 2 ? "activate" : "select", id: n.id, item: r.id ?? String(i) });
        });
        if (Array.isArray(r.menu) && r.menu.length) {
          row = row.on_mouse_down("right", (e, cx) => {
            this.v.openMenu(n, r.menu, e, r.id);
            cx.notify();
            cx.stop_propagation();
          });
        }
        return typeof r.title === "string" && r.title ? row.tooltip(r.title) : row;
      }));
  }

  overlay(n, t) {
    const p = n.p;
    const end = this.slot(n, "end");
    const foot = this.slot(n, "foot");
    const skip = new Set([end?.id, foot?.id].filter(Boolean));
    const width = p.size === "sm" ? 420 : p.size === "lg" ? 900 : p.size === "full" ? "96%" : 680;
    // A panel holding a list that fills (a picker) takes a fixed height its list grows into; any other sizes to its content,
    // since a scroll area in an auto-height panel lays out at zero height.
    const fills = (m) => m.c.some((c) => (c.k === "list" && (c.p.grow || roles(c.p).includes("tern-kata.fill"))) || fills(c));
    const fixed = fills(n);
    let panel = v_flex().id(n.id).w(width).max_w("96%").when(fixed, (e) => e.h("80%")).when(!fixed, (e) => e.max_h("90%"))
      .min_h(0).p(14).gap(10).rounded(10).overflow_hidden()
      .border_1().border_color(tone(t, p.tone) ?? t.border).bg(t.popover)
      .on_mouse_down("left", () => this.v.pressedInside.add(n.id));
    if (p.head || p.icon || end) {
      panel = panel.child(h_flex().gap(8).items_center()
        .when(!!p.icon, (e) => e.child(this.icon(p.icon, t, 15)))
        .child(h_flex().flex_1().min_w(0).gap(6).font_semibold().children(this.spans(p.head, t))
          .when(!!p.meta, (e) => e.child(h_flex().font_normal().text_color(t.muted).children(this.spans(p.meta, t)))))
        .when(!!end, (e) => e.child(this.node(end, t))));
    }
    const body = v_flex().min_h(0).gap(8).children(this.children(n, t, skip));
    panel = panel.child(fixed ? body.flex_1() : body);
    if (foot) panel = panel.child(h_flex().pt(8).border_t_1().border_color(t.border).child(this.node(foot, t)));
    // An overlay anchored at a node (a card's More menu) opens at the press that opened it, on the side of it with more room
    // (the view records that press when the overlay first shows); else it is centred. The layer still covers the Pane, so a
    // press outside the panel is the outside press.
    const at = !p.side && typeof p.anchor === "object" && p.anchor?.node ? this.v.overlayAt.get(n.id) : null;
    let layer = div().absolute().top(0).left(0).size_full().flex();
    if (at) {
      // The layer has no height for a percentage to resolve against, so the panel gets the room on its side in px.
      const { spot, room } = pressSpot(at, this.v.size, typeof width === "number" ? width : MENU_WIDTH, "end");
      layer = layer.child(spot.child(panel.max_h(room)));
    } else {
      if (p.side === "right") layer = layer.justify_end();
      else if (p.side === "left") layer = layer.justify_start();
      else if (p.side === "bottom") layer = layer.flex_col().justify_end();
      else layer = layer.items_center().justify_center();
      layer = layer.child(panel);
    }
    if (p.modal) layer = layer.bg(this.v.backdrop());
    return layer.id(`${n.id}.layer`).on_mouse_down("left", (e, cx) => {
      // A press that no node inside took is on the backdrop.
      if (!this.v.pressedInside.has(n.id)) this.action(n, p.actions?.outside);
    });
  }

  select(n, t) {
    const p = n.p;
    const options = (p.options ?? []).filter((o) => o.value != null);
    const current = options.find((o) => o.value === p.value);
    const disabled = !!p.disabled;
    let trigger = h_flex().id(`${n.id}.trigger`).gap(6).items_center().h(p.size === "sm" ? 22 : 26).px(8).rounded(6)
      .border_1().border_color(p.open ? t.accent : t.border).bg(t.raised)
      .when(!!p.label, (e) => e.child(div().text_color(t.muted).child(p.label)))
      .when(!!current?.icon, (e) => e.child(this.icon(current.icon, t, 13)))
      .child(div().flex_1().min_w(0).truncate().text_color(current ? t.foreground : t.dim).child(current?.label ?? current?.value ?? p.placeholder ?? "Select…"))
      .child(this.icon("chev", t, 12, t.muted));
    if (disabled) return trigger.opacity(0.5);
    if (this.inert) return trigger;
    trigger = trigger.cursor_pointer().on_click(() => this.send({ ev: "toggle", id: n.id, open: !p.open }));
    let groups = [];
    let last = null;
    for (const o of options) {
      if (o.group && o.group !== last) groups.push(div().px(8).pt(4).text_size(11).text_color(t.dim).child(o.group));
      last = o.group;
      const active = (p.active ?? p.value) === o.value;
      let row = h_flex().id(`${n.id}.o.${o.value}`).gap(6).items_center().h(24).px(8).rounded(5)
        .when(active, (e) => e.bg(t.selected)).when(!active, (e) => e.hover((s) => s.bg(t.hover)))
        .when(!!o.icon, (e) => e.child(this.icon(o.icon, t, 13)))
        .child(div().flex_1().min_w(0).truncate().child(o.label ?? o.value))
        .when(!!o.detail, (e) => e.child(div().font_family(settings().font_family).text_size(11).text_color(t.muted).child(o.detail)));
      if (o.disabled) row = row.opacity(0.45);
      else row = row.cursor_pointer().on_click(() => this.send({ ev: "change", id: n.id, value: o.value }));
      groups.push(row);
    }
    const menu = v_flex().id(`${n.id}.menu`).min_w(200).max_h(320).overflow_y_scrollbar().p(4).gap(1).rounded(8)
      .border_1().border_color(t.border).bg(t.popover)
      .when(!!p.search, (e) => e.child(h_flex().h(24).px(8).text_color(p.query ? t.foreground : t.dim).child(p.query || p.placeholder || "Search…")))
      .children(groups.length ? groups : [div().px(8).py(4).text_color(t.muted).child(p.empty ?? (p.query ? "No matches" : "No options"))]);
    return this.box(Popup.new(`${n.id}.popup`, trigger).anchor("bottom_left").when(!!p.open, (e) => e.content(menu)), p);
  }

  // Interactive nodes decide at draw time whether they take presses (this.inert is reset before any press arrives): under a
  // modal overlay they get no handler and no pointer.

  switchControl(n, t) {
    const p = n.p;
    const live = !p.disabled && !this.inert;
    const flip = () => this.send({ ev: "change", id: n.id, value: !p.on });
    if (p.variant === "segment") {
      const labels = p.labels ?? ["Off", "On"];
      return h_flex().id(n.id).rounded(6).border_1().border_color(t.border).p(1).gap(1)
        .children(labels.map((label, i) => {
          const on = (i === 1) === !!p.on;
          return div().id(`${n.id}.${i}`).px(8).h(22).flex().items_center().rounded(5)
            .when(on, (e) => e.bg(t.selected).text_color(t.foreground)).when(!on, (e) => e.text_color(t.muted))
            .when(!on && live, (e) => e.cursor_pointer().on_click(flip)).child(label);
        }));
    }
    const knob = div().size(14).rounded(7).bg(t.foreground);
    const track = h_flex().w(30).h(18).p(2).rounded(9).bg(p.on ? t.accent : t.border).when(!!p.on, (e) => e.justify_end()).child(knob);
    return h_flex().id(n.id).gap(8).items_center().when(live, (e) => e.cursor_pointer().on_click(flip))
      .when(!!p.label, (e) => e.child(v_flex().flex_1().child(p.label).when(!!p.hint, (x) => x.child(div().text_size(11.5).text_color(t.muted).child(p.hint)))))
      .child(track);
  }

  tabs(n, t) {
    const p = n.p;
    const segmented = p.variant === "segmented";
    return h_flex().id(n.id).gap(segmented ? 1 : 12).when(segmented, (e) => e.p(1).rounded(6).border_1().border_color(t.border))
      .children((p.items ?? []).map((tab) => {
        const on = tab.id === p.active;
        let el = h_flex().id(`${n.id}.${tab.id}`).gap(4).items_center().h(24).px(segmented ? 8 : 2)
          .children(this.spans(tab.label ?? tab.id, t))
          .when(tab.count != null, (e) => e.child(div().text_size(11).text_color(t.muted).child(String(tab.count))))
          .when(!on && !this.inert, (e) => e.cursor_pointer().on_click(() => this.send({ ev: "change", id: n.id, value: tab.id })));
        if (segmented) el = el.rounded(5).when(on, (e) => e.bg(t.selected)).when(!on, (e) => e.text_color(t.muted));
        else el = el.when(on, (e) => e.border_b_2().border_color(t.accent)).when(!on, (e) => e.text_color(t.muted));
        return el;
      }));
  }

  toast(n, t) {
    const p = n.p;
    if (this.v.toastGone.has(n.id)) return div();
    return div().absolute().bottom(16).right(16).child(
      h_flex().id(n.id).gap(8).items_center().px(12).py(8).rounded(8).border_1().border_color(tone(t, p.tone) ?? t.border).bg(t.popover)
        .child(div().child(str(p.text)))
        .when(!!p.sub, (e) => e.child(div().font_family(settings().font_family).text_size(11.5).text_color(t.muted).child(p.sub)))
        .when(!!p.action, (e) => e.child(div().id(`${n.id}.act`).px(8).rounded(5).border_1().border_color(t.border)
          .when(!this.inert, (x) => x.cursor_pointer().on_click((_e, cx) => { this.v.toastGone.add(n.id); this.action(n, p.action); cx.notify(); }))
          .child(p.label ?? p.action.split("=")[0]))));
  }

  progress(n, t) {
    const p = n.p;
    const frac = typeof p.value === "number" ? Math.max(0, Math.min(1, p.value)) : null;
    const bar = div().h(6).rounded(3).bg(t.accent);
    return h_flex().id(n.id).gap(8).items_center()
      .child(div().flex_1().h(6).rounded(3).bg(t.border).child(frac == null ? bar.w("30%").loop("opacity", { from: 0.4, to: 1, period: 1200 }) : bar.w(`${Math.round(frac * 100)}%`)))
      .when(!!p.label, (e) => e.child(h_flex().text_color(t.muted).children(this.spans(p.label, t))));
  }

  calendar(n, t) {
    const p = n.p;
    const value = Array.isArray(p.value) ? p.value : p.value ? [p.value] : [];
    const today = p.today ?? isoDay(new Date());
    const month = this.v.months.get(n.id) ?? (p.month ?? (p.cursor ?? value[0] ?? today).slice(0, 7));
    const [y, m] = month.split("-").map(Number);
    const first = new Date(Date.UTC(y, m - 1, 1));
    const startDay = p.weekStart === "sun" ? 0 : 1;
    const lead = (first.getUTCDay() - startDay + 7) % 7;
    const days = new Date(Date.UTC(y, m, 0)).getUTCDate();
    const marks = new Map((p.marks ?? []).map((mk) => [mk.date, mk.tone]));
    const shift = (d, cx) => {
      const nm = new Date(Date.UTC(y, m - 1 + d, 1));
      this.v.months.set(n.id, `${nm.getUTCFullYear()}-${String(nm.getUTCMonth() + 1).padStart(2, "0")}`);
      cx.notify();
    };
    const names = startDay === 1 ? ["Mo", "Tu", "We", "Th", "Fr", "Sa", "Su"] : ["Su", "Mo", "Tu", "We", "Th", "Fr", "Sa"];
    const cells = [];
    for (let i = 0; i < lead; i++) cells.push(div().w(30).h(26));
    for (let d = 1; d <= days; d++) {
      const iso = `${month}-${String(d).padStart(2, "0")}`;
      const picked = value.length === 2 ? iso >= value[0] && iso <= value[1] : value.includes(iso);
      const out = (p.min && iso < p.min) || (p.max && iso > p.max);
      let cell = v_flex().id(`${n.id}.${iso}`).w(30).h(26).items_center().justify_center().rounded(5)
        .child(div().text_size(12).child(String(d)))
        .when(marks.has(iso), (e) => e.child(div().size(4).rounded(2).bg(tone(t, marks.get(iso)) ?? t.accent)));
      if (picked) cell = cell.bg(t.accent).text_color(t.accent_foreground);
      else if (iso === p.cursor) cell = cell.border_1().border_color(t.accent);
      else if (iso === today) cell = cell.border_1().border_color(t.border);
      if (out) cell = cell.opacity(0.35);
      else if (!this.inert) cell = cell.cursor_pointer().hover((s) => s.bg(t.hover)).on_click(() => this.send({ ev: "change", id: n.id, value: iso }));
      cells.push(cell);
    }
    const weeks = [];
    for (let i = 0; i < cells.length; i += 7) weeks.push(h_flex().gap(2).children(cells.slice(i, i + 7)));
    // Herdr's script runtime ignores toLocaleString's options, so the month is named here.
    const label = `${MONTHS[m - 1]} ${y}`;
    return v_flex().id(n.id).gap(4).p(6)
      .child(h_flex().items_center().gap(6)
        .child(div().id(`${n.id}.prev`).px(6).cursor_pointer().on_click((_e, cx) => shift(-1, cx)).child("‹"))
        .child(div().flex_1().font_semibold().child(label))
        .child(div().id(`${n.id}.next`).px(6).cursor_pointer().on_click((_e, cx) => shift(1, cx)).child("›")))
      .child(h_flex().gap(2).children(names.map((d) => div().w(30).text_size(11).text_color(t.dim).child(d))))
      .children(weeks)
      .when(!!p.note, (e) => e.child(div().text_size(11.5).text_color(t.muted).child(p.note)));
  }
}

function isoDay(d) {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}
