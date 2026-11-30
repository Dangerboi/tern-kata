// kata-spike: tern-kata's Pane drawn natively in Herdr. The Pane runs in `tern-kata serve`; this mod is a TSP host that
// keeps the node tree the Pane sends and draws it with GPUI. Throwaway: it answers whether the bridge holds.

import { View, div } from "gpui-kit";
import { v_flex, h_flex, ScrollHandle, TextView } from "gpui-base";
import { exec, focused, home, nextCommand, props, readTextFile, settings, spaces, theme, checking } from "herdr";
import { WebSocket } from "websocket";
import { TspHost, encodeKey, utf8 } from "./tsp.js";

const CELL = { w: 8, h: 20 };
const GAP = { none: 0, xs: 2, sm: 4, md: 8, lg: 14, xl: 20 };
const enc = { encode: utf8 };
const KINDS = ["input", "editor", "col", "row", "card", "text", "md", "badge", "button", "list", "item", "icon", "spacer", "table", "rule", "section", "empty", "kbd", "overlay"];
const ICONS = { funnel: "⏷", bell: "🔔", branch: "⎇", check: "✓", clock: "◷", copy: "⧉", inbox: "📥", kanban: "▥", key: "⚿", link: "🔗", more: "⋯", pen: "✎", file: "🗎", history: "↺" };

/** A prop as text: a string, a number, or the text of a span list. */
function str(v) {
  if (v == null) return "";
  if (typeof v === "string") return v;
  if (typeof v === "number" || typeof v === "boolean") return String(v);
  if (Array.isArray(v)) return v.map(str).join("");
  if (typeof v === "object") return str(v.t ?? v.text ?? v.label ?? "");
  return "";
}

function endpointPath() {
  return `${home()}/.cache/tern-kata/serve.json`;
}

function serveBin() {
  return props()?.bin ?? `${home()}/checkouts/herdr-spike/dist/tern-kata`;
}

export default class KataSpike extends View {
  init(_props, cx) {
    this.handle = cx.focus_handle();
    this.status = "starting";
    this.host = null;
    this.size = null;
    this.sent = { cols: 0, rows: 0 };
    this.scrolls = new Map();
    this.chain = Promise.resolve();
    if (checking()) return;
    cx.spawn(async (cx) => {
      for (;;) {
        const c = String(await nextCommand());
        if (c === "focus") this.handle.focus();
        // `herdr-app do kata-spike.key-<name>` types a key and `kata-spike.click-<text>` clicks the button whose text starts
        // with <text>, so the spike can be driven without a person at the keyboard.
        const key = c.match(/(?:^|\.)key-(.+)$/)?.[1];
        if (key && this.host) this.write("i", encodeKey(key) ?? key);
        const click = c.match(/(?:^|\.)click-(.+)$/)?.[1];
        if (click && this.host) {
          for (const sf of this.host.surfaces.values()) {
            const button = [...sf.nodes.values()].find((n) => n.k === "button" && str(n.p.text ?? n.p.label).startsWith(click));
            if (button) this.action(button, "click");
          }
        }
      }
    });
    cx.spawn(async (cx) => {
      try {
        await this.connect(cx);
      } catch (e) {
        this.status = `error: ${e?.message ?? e}`;
        cx.notify();
      }
    });
  }

  folder() {
    return props()?.folder ?? focused()?.cwd ?? spaces().find((s) => s.active)?.folder ?? home();
  }

  async endpoint() {
    try {
      return JSON.parse(await readTextFile(endpointPath()));
    } catch {
      return null;
    }
  }

  async sleep(cx, ms) {
    await new Promise((resolve) => cx.timer.after(ms, () => resolve()));
  }

  async connect(cx) {
    let ep = await this.endpoint();
    let sock = null;
    if (ep) {
      try { sock = await this.open(ep); } catch { sock = null; }
    }
    if (!sock) {
      this.status = "starting tern-kata serve";
      cx.notify();
      await exec("hc", ["run", "--bg", "--no-parent", "--label", "tern-kata=serve", "--", serveBin(), "serve", "--endpoint-file", endpointPath()]);
      for (let i = 0; i < 50 && !sock; i++) {
        await this.sleep(cx, 200);
        ep = await this.endpoint();
        if (ep) {
          try { sock = await this.open(ep); } catch { sock = null; }
        }
      }
      if (!sock) throw new Error("tern-kata serve did not start");
    }
    this.sock = sock;
    const { cols, rows } = this.grid();
    this.sent = { cols, rows };
    this.host = new TspHost({
      send: (s) => this.write("i", s),
      hello: { term: "herdr", ver: "", kinds: KINDS, features: [], cols, cell: CELL, dark: !!settings().dark },
    });
    this.write("r", String(rows));
    this.status = "connected";
    cx.notify();
    for (;;) {
      let m;
      try {
        m = await sock.read();
      } catch (e) {
        this.status = `disconnected: ${e?.message ?? e}`;
        cx.notify();
        return;
      }
      if (this.host.feed(typeof m === "string" ? enc.encode(m) : m)) {
        this.reveal();
        cx.notify();
      }
    }
  }

  open(ep) {
    return WebSocket.connect(`${ep.url}?token=${ep.token}&cwd=${encodeURIComponent(this.folder())}`);
  }

  write(tag, text) {
    const body = enc.encode(text);
    const frame = new Uint8Array(body.length + 1);
    frame[0] = tag.charCodeAt(0);
    frame.set(body, 1);
    this.chain = this.chain.then(() => this.sock?.write(frame)).catch(() => {});
  }

  grid() {
    const zoom = settings().zoom || 1;
    const w = (this.size?.width ?? 960) / zoom;
    const h = (this.size?.height ?? 800) / zoom;
    return { cols: Math.max(20, Math.floor(w / CELL.w)), rows: Math.max(5, Math.floor(h / CELL.h)) };
  }

  resized() {
    if (!this.host) return;
    const { cols, rows } = this.grid();
    const sf = this.host.surfaceID();
    if (cols !== this.sent.cols && sf) this.host.event({ ev: "resize", sf, cols, cell: CELL, visible: true });
    if (rows !== this.sent.rows) this.write("r", String(rows));
    this.sent = { cols, rows };
  }

  /** Keeps each list's selected item in view: Tern does this itself; the Pane sends no reveal for a plain selection. */
  reveal() {
    for (const sf of this.host.surfaces.values()) {
      for (const list of sf.nodes.values()) {
        if (list.k !== "list") continue;
        let handle = this.scrolls.get(list.id);
        if (!handle) {
          handle = ScrollHandle.new();
          this.scrolls.set(list.id, handle);
        }
        const at = list.c.findIndex((c) => c.id === list.p.selected);
        if (at >= 0) handle.scroll_to_item(at);
      }
    }
    this.host.reveals = [];
  }

  findNode(id) {
    for (const sf of this.host.surfaces.values()) {
      const n = sf.nodes.get(id) ?? sf.roots[id];
      if (n) return n;
    }
    return null;
  }

  key(e) {
    const m = e.modifiers ?? {};
    let bytes = null;
    if (e.key_char && !m.control && !m.alt && !m.platform && e.key !== "enter" && e.key !== "tab") bytes = e.key_char;
    else bytes = encodeKey(e.key, m);
    if (bytes) this.write("i", bytes);
  }

  action(node, kind) {
    const act = node.p.actions?.[kind];
    if (typeof act !== "string") return false;
    this.host.event({ ev: "action", sf: this.host.surfaceID(), id: node.id, act });
    return true;
  }

  render(cx) {
    const t = theme();
    const root = v_flex()
      .id("kata-root")
      .track_focus(this.handle)
      .on_key_down((e, cx) => this.key(e))
      .on_mouse_down("left", () => this.handle.focus())
      .on_size_change((size, cx) => { this.size = size; this.resized(); cx.notify(); })
      .size_full()
      .min_h(0)
      .bg(t.background)
      .text_color(t.foreground)
      .text_size(13)
      .p(10)
      .gap(8);
    if (!this.host || this.host.surfaces.size === 0) {
      return root.child(div().text_color(t.muted).child(`tern-kata: ${this.status}`));
    }
    const main = this.host.region("main");
    const dock = this.host.region("dock");
    const layer = this.host.region("layer");
    root.child(v_flex().flex_1().min_h(0).gap(8).when(!!main, (el) => el.children(main.c.map((n) => this.node(n, t)))));
    if (dock) root.child(v_flex().flex_none().gap(4).pt(6).border_t_1().border_color(t.border).children(dock.c.map((n) => this.node(n, t))));
    if (layer && layer.c.length) {
      root.child(
        div().absolute().top(0).left(0).size_full().flex().items_center().justify_center().bg(t.canvas + "cc")
          .child(v_flex().w("70%").max_w(760).h("80%").min_h(0).p(14).gap(8).rounded(10).border_1().border_color(t.border).bg(t.popover)
            .children(layer.c.map((n) => this.node(n, t)))),
      );
    }
    return root.relative();
  }

  tone(t, tone) {
    switch (tone) {
      case "accent": return t.accent;
      case "muted": return t.muted;
      case "success": return t.done;
      case "warning": return t.blocked;
      case "error": return t.ansi1;
      case "pending": return t.working;
      default: return null;
    }
  }

  span(s, t) {
    const styles = (s.s ?? "").split(" ");
    let el = div().flex_none().child(str(s.t));
    for (const st of styles) {
      const c = this.tone(t, st);
      if (c) el = el.text_color(c);
      if (st === "strong" || st === "title") el = el.font_semibold();
      if (st === "title") el = el.text_size(15);
      if (st === "mono" || st === "code") el = el.font_family(settings().font_family);
      if (st === "code") el = el.px(4).rounded(4).bg(t.raised).text_size(12);
    }
    return el;
  }

  spans(list, t) {
    if (!Array.isArray(list)) return [div().child(str(list))];
    return (list ?? []).map((s) => this.span(s, t));
  }

  flex(el, p) {
    if (p.grow) el = el.flex_grow(p.grow).min_w(0);
    if (typeof p.basis === "number") el = el.flex_basis(`${Math.round(p.basis * 100)}%`);
    if (p.shrink === 0) el = el.flex_shrink_0();
    if (p.gap) el = el.gap(GAP[p.gap] ?? 4);
    if (p.align === "center") el = el.items_center();
    if (p.align === "start") el = el.items_start();
    if (p.align === "end") el = el.items_end();
    if (p.align === "stretch") el = el.items_stretch();
    if (p.justify === "between") el = el.justify_between();
    if (p.wrap === true) el = el.flex_wrap();
    return el;
  }

  clickable(el, node, t) {
    const a = node.p.actions;
    if (!a?.click && !a?.dblclick) return el;
    return el.cursor_pointer().hover((s) => s.bg(t.hover)).on_click((e, cx) => {
      if (e.click_count >= 2 && this.action(node, "dblclick")) return;
      this.action(node, "click");
    });
  }

  node(n, t) {
    try {
      return this.nodeOf(n, t);
    } catch (e) {
      return div().text_size(11).text_color(t.ansi1).child(`[${n.k} ${n.id}: ${e?.message ?? e}]`);
    }
  }

  nodeOf(n, t) {
    const p = n.p;
    switch (n.k) {
      case "col":
      case "row": {
        let el = this.flex(n.k === "col" ? v_flex() : h_flex(), p).id(n.id).min_h(0);
        if (n.k === "col" && p.max?.h === 1) el = el.min_h(0);
        if (p.role?.includes("tern-kata.column")) el = el.min_h(0).overflow_hidden();
        const c = this.tone(t, p.tone);
        if (c && n.k === "row" && p.actions) el = el.text_color(c);
        return this.clickable(el.children(n.c.map((x) => this.node(x, t))), n, t);
      }
      case "text": {
        let el = h_flex().id(n.id).min_w(0);
        if (p.wrap === "none") el = el.overflow_hidden().whitespace_nowrap();
        else el = el.flex_wrap();
        if (p.grow) el = el.flex_grow(1);
        const c = this.tone(t, p.tone);
        if (c) el = el.text_color(c);
        el = el.children(p.spans ? this.spans(p.spans, t) : [div().child(str(p.text))]);
        return this.clickable(el, n, t);
      }
      case "md":
        return TextView.markdown(n.id, p.text ?? "").selectable(true);
      case "badge":
        return div().id(n.id).flex_none().px(6).rounded(8).text_size(11).bg(t.raised).text_color(this.tone(t, p.tone) ?? t.foreground).child(str(p.text));
      case "button":
        return this.clickable(div().id(n.id).flex_none().px(10).py(2).rounded(6).border_1().border_color(t.border).bg(t.raised).child(str(p.text ?? p.label)), n, t);
      case "icon":
        return div().flex_none().text_color(this.tone(t, p.tone) ?? t.foreground).child(ICONS[p.name] ?? "•");
      case "spacer":
        return div().flex_none().h(GAP[p.size] ?? 6);
      case "rule":
        return div().flex_none().h(1).bg(t.border);
      case "input":
      case "editor": {
        // Read-only for now: the Pane edits the text itself from keys and sends it back in text and splice ops.
        const text = str(p.text);
        const focusedHere = this.host.focus === n.id;
        return h_flex().id(n.id).flex_none().h(26).px(8).rounded(6).border_1()
          .border_color(focusedHere ? t.accent : t.border).bg(t.raised)
          .child(div().text_color(text ? t.foreground : t.dim).child(text || str(p.placeholder)))
          .when(focusedHere, (el) => el.child(div().w(1).h(16).bg(t.accent)));
      }
      case "kbd":
        return div().px(4).rounded(4).bg(t.raised).child(str(p.text));
      case "list":
        return this.list(n, t);
      case "item":
        return this.item(n, t, false);
      case "table":
        return this.table(n, t);
      case "card":
      case "section":
        return v_flex().id(n.id).gap(6).p(10).rounded(8).border_1().border_color(t.border).bg(t.surface)
          .when(typeof p.title === "string", (el) => el.child(div().font_semibold().child(p.title)))
          .children(n.c.map((x) => this.node(x, t)));
      case "overlay":
        return v_flex().id(n.id).flex_1().min_h(0).gap(8).children(n.c.map((x) => this.node(x, t)));
      case "empty":
        return v_flex().p(12).items_center().text_color(t.muted).child(str(p.title ?? p.text)).children(n.c.map((x) => this.node(x, t)));
      default:
        return v_flex().id(n.id).child(div().text_size(11).text_color(t.dim).child(`[${n.k}]`)).children(n.c.map((x) => this.node(x, t)));
    }
  }

  list(n, t) {
    const handle = this.scrolls.get(n.id);
    return v_flex().id(n.id).flex_1().min_h(0).overflow_y_scrollbar().when(!!handle, (el) => el.track_scroll(handle))
      .children(n.c.map((c) => (c.k === "item" ? this.item(c, t, c.id === n.p.selected, n) : this.node(c, t))));
  }

  item(n, t, selected, list) {
    const p = n.p;
    let el = h_flex().id(n.id).flex_none().h(24).px(6).gap(10).rounded(5).items_center().overflow_hidden();
    if (selected) el = el.bg(t.selection ?? t.selected);
    else el = el.hover((s) => s.bg(t.hover));
    el = el.child(h_flex().flex_1().min_w(0).overflow_hidden().whitespace_nowrap().children(this.spans(p.label, t)));
    if (p.value) el = el.child(h_flex().flex_none().whitespace_nowrap().text_color(t.muted).children(this.spans(p.value, t)));
    if (list) {
      el = el.cursor_pointer().on_click((e, cx) => {
        if (e.click_count >= 2 && this.action(n, "dblclick")) return;
        this.host.event({ ev: "select", sf: this.host.surfaceID(), id: list.id, item: n.id });
        this.action(n, "click");
      });
    }
    return el;
  }

  table(n, t) {
    const cols = n.p.cols ?? [];
    const rows = n.p.rows ?? [];
    const cell = (c, v) => {
      let el = div().px(4).overflow_hidden().whitespace_nowrap();
      el = c.grow ? el.flex_1().min_w(0) : el.flex_none().w(c.mono ? 70 : 110);
      if (c.mono) el = el.font_family(settings().font_family);
      const text = typeof v === "string" ? v : Array.isArray(v) ? v.map((s) => s.t ?? "").join("") : v?.text ?? (v == null ? "" : String(v));
      return el.child(text);
    };
    return v_flex().id(n.id).gap(2)
      .child(h_flex().text_color(t.muted).children(cols.map((c) => cell(c, c.head ?? ""))))
      .children(rows.map((r, i) =>
        h_flex().id(`${n.id}.r${i}`).rounded(4).hover((s) => s.bg(t.hover)).cursor_pointer()
          .on_click(() => this.host.event({ ev: "select", sf: this.host.surfaceID(), id: n.id, item: r.id ?? String(i) }))
          .children(cols.map((c) => cell(c, r.cells?.[c.id] ?? r[c.id])))));
  }
}
