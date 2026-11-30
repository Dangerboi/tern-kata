// kata-spike: tern-kata's Pane drawn natively in Herdr. The Pane runs in `tern-kata serve`; this mod is a TSP host that
// keeps the node tree the Pane sends and draws it with GPUI (render.js).

import { View, div } from "gpui-kit";
import { v_flex, h_flex, ScrollHandle, InputState, Input, TextareaState, Textarea } from "gpui-base";
import { exec, focused, home, nextCommand, props, readTextFile, settings, spaces, theme, checking } from "herdr";
import { WebSocket } from "websocket";
import { TspHost, encodeKey, utf8 } from "./tsp.js";
import { Renderer, str, tone } from "./render.js";
import { dropEvent } from "./logic.js";

// PROTOCOL is the serve protocol this mod speaks: the endpoint file and the connection carry serve's, and a mismatch stops
// here with a message instead of a Pane drawn wrong. Keep it equal to serveProtocol in cmd/tern-kata/serve.go.
const PROTOCOL = 1;
const CELL = { w: 8, h: 20 };
const LINE_PX = 20;
const KINDS = ["col", "row", "card", "section", "text", "md", "code", "badge", "button", "icon", "spacer", "rule", "kbd", "input",
  "editor", "field", "list", "item", "table", "overlay", "empty", "select", "switch", "tabs", "toast", "progress", "calendar"];
// What this renderer draws that the Pane would otherwise gate on Tern's version (cmd/tern-kata: clientGates).
const FEATURES = ["tern-kata.hidden-menu-items", "tern-kata.outside"];
const SERVE_NAME = "tern-kata-serve";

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
    this.fields = new Map(); // node id -> { state, text, multi } for natively edited fields
    this.collapsed = new Map();
    this.months = new Map();
    this.toastGone = new Set();
    this.toastsTimed = new Set();
    this.fieldKeyboard = null; // the native field that has the keyboard
    this.pressedInside = new Set();
    this.drag = null;
    this.dragMoved = false;
    this.dropOver = null;
    this.dropClaimed = false;
    this.menu = null;
    this.origin = { x: 0, y: 0 };
    this.chain = Promise.resolve();
    this.renderer = new Renderer(this);
    if (checking()) return;
    cx.spawn(async (cx) => {
      for (;;) {
        const c = String(await nextCommand());
        if (c === "focus") this.handle.focus();
        // `herdr-app do kata-spike.key-<name>` types a key and `kata-spike.click-<text>` clicks the button whose text starts
        // with <text>, so the Pane can be driven without a person at the keyboard.
        const key = c.match(/(?:^|\.)key-(.+)$/)?.[1];
        if (key && this.host) {
          // A chord such as ctrl+d: the modifiers before the last +, the key after it.
          const parts = key.length > 1 ? key.split("+") : [key];
          const name = parts.pop() || "+";
          const mods = { control: parts.includes("ctrl"), alt: parts.includes("alt"), shift: parts.includes("shift"), platform: parts.includes("cmd") };
          this.write("i", encodeKey(name, mods) ?? name);
        }
        const click = c.match(/(?:^|\.)click-(.+)$/)?.[1];
        if (click && this.host) {
          const button = this.nodes().find((n) => n.k === "button" && str(n.p.text ?? n.p.label ?? n.p.title).startsWith(click));
          if (button) this.renderer.action(button, button.p.actions?.click);
        }
      }
    });
    cx.spawn(async (cx) => this.run(cx));
  }

  async close() {
    for (const f of this.fields.values()) f.state.release();
  }

  // Connection: find or start serve, connect, and reconnect after a drop, starting serve again when it is gone.

  async run(cx) {
    for (let attempt = 0; ; attempt++) {
      try {
        const sock = await this.connect(cx);
        if (!sock) return; // a protocol mismatch: retrying cannot help
        attempt = 0;
        await this.serve(cx, sock);
      } catch (e) {
        this.status = `${e?.message ?? e}`;
      }
      this.host = null;
      this.sock = null;
      cx.notify();
      await this.sleep(cx, Math.min(10000, 1000 * 2 ** Math.min(attempt, 4)));
      this.status = `reconnecting (${this.status})`;
      cx.notify();
    }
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

  /** A socket to serve, or null after a protocol mismatch (the status says why). */
  async connect(cx) {
    for (let i = 0; i < 50; i++) {
      const ep = await this.endpoint();
      if (ep) {
        if (ep.protocol !== PROTOCOL) {
          this.status = `tern-kata serve ${ep.version ?? ""} speaks protocol ${ep.protocol ?? "0"}; this mod speaks ${PROTOCOL}. Install the mod and tern-kata from the same release.`;
          cx.notify();
          return null;
        }
        try {
          return await this.open(ep);
        } catch {
          // A stale endpoint: serve is gone. Fall through to start it.
        }
      }
      if (i === 0) {
        this.status = "starting tern-kata serve";
        cx.notify();
        // hc keeps terminal names unique, so a second start while one serve runs fails here instead of racing it.
        await exec("hc", ["run", "--name", SERVE_NAME, "--bg", "--no-parent", "--", serveBin(), "serve", "--endpoint-file", endpointPath()]).catch(() => {});
      }
      await this.sleep(cx, 200);
    }
    throw new Error("tern-kata serve did not start");
  }

  open(ep) {
    return WebSocket.connect(`${ep.url}?token=${ep.token}&protocol=${PROTOCOL}&cwd=${encodeURIComponent(this.folder())}`);
  }

  async serve(cx, sock) {
    this.sock = sock;
    const { cols, rows } = this.grid();
    this.sent = { cols, rows };
    this.host = new TspHost({
      send: (s) => this.write("i", s),
      hello: { term: "herdr", ver: "", kinds: KINDS, features: FEATURES, cols, cell: CELL, dark: !!settings().dark },
    });
    this.write("r", String(rows));
    this.status = "connected";
    cx.notify();
    for (;;) {
      const m = await sock.read();
      if (this.host.feed(typeof m === "string" ? utf8(m) : m)) {
        this.afterFrame(cx);
        cx.notify();
      }
    }
  }

  write(tag, text) {
    const body = utf8(text);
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

  nodes() {
    const out = [];
    for (const sf of this.host?.surfaces.values() ?? []) out.push(...sf.nodes.values());
    return out;
  }

  findNode(id) {
    for (const sf of this.host?.surfaces.values() ?? []) {
      const n = sf.nodes.get(id) ?? sf.roots[id];
      if (n) return n;
    }
    return null;
  }

  /** State that host calls create, made outside render: scroll handles, native fields, toast timers; and reveals. */
  afterFrame(cx) {
    const live = new Set();
    for (const n of this.nodes()) {
      if (n.k === "list") {
        let handle = this.scrolls.get(n.id);
        if (!handle) {
          handle = ScrollHandle.new();
          this.scrolls.set(n.id, handle);
        }
        const at = n.c.findIndex((c) => c.id === n.p.selected);
        if (at >= 0) handle.scroll_to_item(at);
      }
      if ((n.k === "input" || n.k === "editor") && this.native(n)) {
        live.add(n.id);
        this.syncField(n);
      }
      if (n.k === "toast" && n.p.ttl && !this.toastsTimed.has(n.id)) {
        this.toastsTimed.add(n.id);
        cx.timer.after(n.p.ttl, (cx) => {
          this.toastGone.add(n.id);
          cx.notify();
        });
      }
    }
    for (const [id, f] of this.fields) {
      if (!live.has(id)) {
        f.state.release();
        this.fields.delete(id);
        if (this.fieldKeyboard === id) this.fieldKeyboard = null;
      }
    }
    // Move the keyboard between the Pane and its focused field only while this view has it: a frame never takes the keyboard
    // from another pane.
    if (this.handle.is_focused() || this.fieldKeyboard) {
      const f = this.host.focus && this.fields.get(this.host.focus);
      if (f && this.fieldKeyboard !== this.host.focus) f.state.focus();
      else if (!f && this.fieldKeyboard) this.handle.focus();
    }
    this.host.reveals = [];
  }

  // Native fields. A field without a mode takes Tern's native editing (the Pane announces the edit feature): GPUI edits the
  // text and each change goes to the Pane as an edit event. A field with a mode (every single-line input of tern-kata) is
  // edited by the Pane from keys, so it is drawn, not edited.

  native(n) {
    return !n.p.mode && !n.p.readonly;
  }

  syncField(n) {
    let f = this.fields.get(n.id);
    const text = n.p.text ?? "";
    if (!f) {
      const multi = n.k === "editor";
      const opts = { placeholder: str(n.p.placeholder), value: text };
      const state = multi ? TextareaState.new({ ...opts, rows: Math.min(n.p.maxLines || 8, 8) }) : InputState.new(opts);
      if (multi) state.set_auto_grow(3, n.p.maxLines || 12);
      f = { state, text, multi, pending: [] };
      this.fields.set(n.id, f);
      state.on("change", (_e, cx) => this.fieldChanged(n.id));
      state.on("focus", () => {
        this.fieldKeyboard = n.id;
        if (this.host?.focus !== n.id) this.renderer.send({ ev: "focus", id: n.id });
      });
      state.on("blur", () => {
        if (this.fieldKeyboard === n.id) this.fieldKeyboard = null;
      });
      return;
    }
    // The Pane echoes each edit back as the field's text; an echo of a value already typed past is not applied, or it would
    // undo the keys typed since.
    const echo = f.pending.indexOf(text);
    if (echo >= 0) f.pending.splice(0, echo + 1);
    else if (text !== f.state.value()) {
      f.pending = [];
      f.applying = true;
      f.state.set_value(text); // the Pane changed the text itself (a clear, an undo)
      f.applying = false;
    }
    f.text = f.state.value();
  }

  fieldChanged(id) {
    const f = this.fields.get(id);
    if (!f || !this.host || f.applying) return;
    const now = f.state.value();
    const old = f.text;
    if (now === old) return;
    let from = 0;
    while (from < old.length && from < now.length && old[from] === now[from]) from++;
    let tail = 0;
    while (tail < old.length - from && tail < now.length - from && old[old.length - 1 - tail] === now[now.length - 1 - tail]) tail++;
    const cursor = f.state.selected_range().end;
    this.renderer.send({ ev: "edit", id, from, to: old.length - tail, text: now.slice(from, now.length - tail), cursor, len: old.length });
    f.text = now;
    f.pending.push(now);
  }

  field(n, t) {
    const p = n.p;
    const focusedHere = this.host.focus === n.id;
    const f = this.fields.get(n.id);
    const ring = focusedHere ? t.accent : tone(t, p.tone) ?? t.border;
    if (f) {
      const el = f.multi ? Textarea.new(f.state).min_h(LINE_PX * 3).py(4) : Input.new(f.state).h(26);
      return el.id(n.id).w_full().flex_none().px(8).rounded(6).border_1().border_color(ring).bg(t.raised).text_color(t.foreground);
    }
    // Drawn, with the caret and selection where the Pane says.
    const text = str(p.text);
    const cursor = p.cursor ?? text.length;
    const anchor = p.anchor ?? cursor;
    const [a, b] = [Math.min(cursor, anchor), Math.max(cursor, anchor)];
    const caret = () => div().w(1).h(16).bg(t.accent);
    const mono = p.mono ? (el) => el.font_family(settings().font_family) : (el) => el;
    let line = mono(h_flex().flex_1().min_w(0).overflow_hidden().whitespace_nowrap().items_center());
    if (!text) {
      line = line.when(focusedHere, (e) => e.child(caret())).child(h_flex().text_color(t.dim).children(this.renderer.spans(p.placeholder, t)));
    } else {
      line = line.child(div().child(text.slice(0, a)))
        .when(b > a, (e) => e.child(div().bg(t.selection ?? t.selected).child(text.slice(a, b))))
        .when(focusedHere && cursor === a, (e) => e.child(caret()))
        .when(focusedHere && cursor !== a, (e) => e.child(caret()))
        .child(div().child(text.slice(b)))
        .when(!!p.ghost, (e) => e.child(div().text_color(t.dim).child(p.ghost)));
    }
    let el = h_flex().id(n.id).flex_none().gap(6).px(8).rounded(6).border_1().border_color(ring).bg(t.raised).items_center()
      .when(n.k === "editor", (e) => e.min_h(26 * 2).items_start().py(4)).when(n.k !== "editor", (e) => e.h(26))
      .when(!!p.icon, (e) => e.child(this.renderer.icon(p.icon, t, 13, t.muted)))
      .when(!!p.prefix, (e) => e.child(div().font_family(settings().font_family).text_color(t.muted).child(p.prefix)))
      .when(Array.isArray(p.prompt), (e) => e.children(this.renderer.spans(p.prompt, t)))
      .child(line)
      .when(!!p.unit || !!p.suffix, (e) => e.child(div().font_family(settings().font_family).text_color(t.muted).child(p.unit || p.suffix)))
      .when(!!p.clear && !!text, (e) => e.child(div().id(`${n.id}.clear`).cursor_pointer().text_color(t.muted)
        .on_click(() => this.renderer.send({ ev: "action", id: n.id, act: "clear" })).child("⊗")));
    for (const b of p.buttons ?? []) {
      if (!b.act) continue;
      el = el.child(h_flex().id(`${n.id}.b.${b.act}`).gap(4).px(6).h(20).items_center().rounded(5).border_1().border_color(t.border)
        .when(!!b.disabled, (e) => e.opacity(0.5))
        .when(!b.disabled, (e) => e.cursor_pointer().on_click(() => this.renderer.send({ ev: "action", id: n.id, act: b.act })))
        .when(!!b.icon, (e) => e.child(this.renderer.icon(b.icon, t, 12)))
        .when(!!b.text, (e) => e.child(b.text)));
    }
    return el.cursor_text().on_click(() => {
      if (!focusedHere) this.renderer.send({ ev: "focus", id: n.id });
    });
  }

  // Keys go to the Pane as pty input. While a native field has the keyboard it edits the text itself; the keys the Pane acts on
  // around a field (Escape, Tab, chords, Enter in a one-line field) still go to the Pane.
  key(e) {
    const m = e.modifiers ?? {};
    const f = this.fieldKeyboard && this.fields.get(this.fieldKeyboard);
    if (f) {
      const chord = m.control || m.alt || m.platform;
      const pass = e.key === "escape" || e.key === "tab" || chord || (e.key === "enter" && !f.multi);
      if (!pass) return;
    }
    let bytes;
    if (e.key_char && !m.control && !m.alt && !m.platform && e.key !== "enter" && e.key !== "tab") bytes = e.key_char;
    else bytes = encodeKey(e.key, m);
    if (bytes) this.write("i", bytes);
  }

  // Context menus: a right press on a node with actions.menu opens its entries at the pointer; a choice sends the entry's act.

  openMenu(node, entries, e, item = null) {
    const x = e.position.x - this.origin.x;
    const y = e.position.y - this.origin.y;
    this.menu = { node, entries: entries.filter((en) => !(typeof en === "object" && en?.hidden)), item, x, y };
  }

  menuView(t) {
    const menu = this.menu;
    const rows = [];
    const entry = (en, depth) => {
      if (en === "-" || en?.sep) {
        rows.push(div().h(1).my(3).bg(t.border));
        return;
      }
      if (typeof en === "object" && en?.header) {
        rows.push(div().px(8).pt(4).text_size(11).text_color(t.dim).child(str(en.header)));
        return;
      }
      const item = typeof en === "string" ? { id: en, label: en } : en;
      if (item.hidden) return;
      const disabled = !!item.disabled;
      let row = h_flex().id(`menu.${rows.length}`).gap(8).items_center().h(24).pl(8 + depth * 12).pr(8).rounded(5)
        .when(item.checked != null, (e) => e.child(div().w(12).child(item.checked ? "✓" : "")))
        .when(!!item.icon, (e) => e.child(this.renderer.icon(item.icon, t, 13)))
        .child(div().flex_1().whitespace_nowrap().text_color(item.danger ? t.ansi1 : t.foreground).child(item.label ?? item.id))
        .when(Array.isArray(item.keys) && item.keys.length > 0, (e) => e.child(div().text_size(11).text_color(t.dim).child(item.keys.join(" "))));
      if (disabled || item.items) row = row.opacity(item.items ? 1 : 0.45);
      else {
        row = row.cursor_pointer().hover((s) => s.bg(t.hover)).on_click((_e, cx) => {
          const extra = {};
          if (menu.item) extra.item = menu.item;
          if (item.checked != null) extra.checked = !item.checked;
          this.renderer.action(menu.node, item.id, extra);
          this.menu = null;
          cx.notify();
        });
      }
      rows.push(row);
      for (const sub of item.items ?? []) entry(sub, depth + 1);
    };
    for (const en of menu.entries) entry(en, 0);
    return div().absolute().top(menu.y).left(menu.x).child(
      v_flex().id("menu").min_w(200).p(4).gap(1).rounded(8).border_1().border_color(t.border).bg(t.popover).text_size(12.5)
        .on_mouse_down("left", () => this.pressedInside.add("menu"))
        .children(rows));
  }

  // Drag: the root follows the pointer across the window once a drag is armed (render.js dragSource), and the release
  // reorders within the drag container or sends the drop target's act.

  finishDrag() {
    const ev = this.dragMoved ? dropEvent((id) => this.findNode(id), this.drag, this.dropOver) : null;
    this.drag = null;
    this.dropOver = null;
    if (ev) this.renderer.send(ev);
  }

  /** Sends the outside act of every node a left press landed outside of, then forgets which nodes were pressed. */
  pressedOutside() {
    if (this.menu && !this.pressedInside.has("menu")) this.menu = null;
    for (const n of this.nodes()) {
      const act = n.p.actions?.outside;
      if (act && n.k !== "overlay" && !this.pressedInside.has(n.id)) this.renderer.action(n, act);
    }
    this.pressedInside.clear();
  }

  // Theme helpers render.js uses.

  shade(alpha) {
    return this.fade(this.theme.foreground, alpha);
  }

  backdrop() {
    return this.fade(this.theme.canvas ?? this.theme.background, 0.7);
  }

  fade(color, alpha) {
    if (typeof color === "string" && /^#[0-9a-f]{6}$/i.test(color)) {
      return color + Math.round(alpha * 255).toString(16).padStart(2, "0");
    }
    return color;
  }

  render(cx) {
    const t = theme();
    this.theme = t;
    const root = v_flex()
      .id("kata-root")
      .track_focus(this.handle)
      .on_key_down((e, cx) => this.key(e))
      .on_mouse_down("left", (e, cx) => {
        if (!this.fields.has(this.host?.focus)) this.handle.focus();
        if (!this.drag) this.dragMoved = false;
        this.pressedOutside();
        cx.notify();
      })
      .on_mouse_move((e, cx) => {
        this.origin = { x: e.position.x - (e.local_position?.x ?? 0), y: e.position.y - (e.local_position?.y ?? 0) };
        if (this.drag && !this.dropClaimed && this.dropOver) {
          this.dropOver = null;
          cx.notify();
        }
        this.dropClaimed = false;
      })
      .on_window_mouse_move((e, cx) => {
        if (!this.drag) return;
        if (e.pressed_button !== "left") {
          this.drag = null;
          this.dragMoved = false;
          cx.notify();
          return;
        }
        if (!this.dragMoved && Math.hypot(e.position.x - this.drag.x, e.position.y - this.drag.y) > 5) {
          this.dragMoved = true;
          cx.notify();
        }
      })
      .on_window_mouse_up("left", (e, cx) => {
        if (!this.drag) return;
        this.finishDrag();
        cx.notify();
      })
      .on_size_change((size, cx) => { this.size = size; this.resized(); cx.notify(); })
      .size_full()
      .min_h(0)
      .relative()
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
    const r = this.renderer;
    root.child(v_flex().flex_1().min_h(0).gap(8).when(!!main, (el) => el.children(r.children(main, t))));
    if (dock) root.child(v_flex().flex_none().gap(4).pt(6).border_t_1().border_color(t.border).children(r.children(dock, t)));
    if (layer && layer.c.length) root.children(r.children(layer, t));
    if (this.menu) root.child(this.menuView(t));
    return root;
  }
}
