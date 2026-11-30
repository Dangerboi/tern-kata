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
const PROTOCOL = 2;
const CELL = { w: 8, h: 20 };
const LINE_PX = 20;
const KINDS = ["col", "row", "card", "section", "text", "md", "code", "badge", "button", "icon", "spacer", "rule", "kbd", "input",
  "editor", "field", "list", "item", "table", "overlay", "empty", "select", "switch", "tabs", "toast", "progress", "calendar"];
// What this renderer draws that the Pane would otherwise gate on Tern's version (cmd/tern-kata: clientGates). It draws no
// in-place doc, so tern-kata.doc is not listed and the Pane sends the body as Markdown.
const FEATURES = ["tern-kata.hidden-menu-items", "tern-kata.outside"];
const SERVE_NAME = "tern-kata-serve";
// A connection that ran this long before it dropped reconnects after BACKOFF_MS; a brief drop waits 2 s, the next 4 s, and
// the BRIEF_LIMIT-th waits for a key.
const STEADY_MS = 10000;
const BACKOFF_MS = 1000;
// Serve cuts a Pane that sends nothing for a while (cmd/tern-kata/serve.go serveSilence); the heartbeat says the mod is still
// here. A Herdr reload stops the old build's timers, so the old Pane ends without a close().
const HEARTBEAT_MS = 15000;
// How long connect waits for a serve it started, and how often a start that failed (an old serve still closing its Panes
// holds the hc name and the lock) is tried again.
const START_WAIT_MS = 20000;
const START_RETRY_MS = 1000;
// A connection that drops within STEADY_MS this many times in a row (a serve or Pane that fails the same way each time) is
// left down until a key or a click.
const BRIEF_LIMIT = 3;
// A press this recent opened the overlay that shows now (the More button), so the overlay opens at it.
const FRESH_PRESS_MS = 1000;
// Edits the Pane has not echoed once nothing was typed in the field for this long are taken as echoed: the Pane coalesced
// them into a frame of later text.
const ECHO_MS = 3000;
// Chords a native field keeps for its own editing (copy, paste, select all, undo, redo); every other Ctrl chord, Ctrl+X
// included (the Pane binds it in the step editor), goes to the Pane, as from Tern.
const FIELD_CHORDS = new Set(["c", "v", "a", "z", "y"]);
// The least height a context menu gets, in px, however close to the edge its press was.
const MENU_MIN_ROOM = 120;

// serve's default endpoint file (cmd/tern-kata/serve.go defaultEndpointFile), passed to serve explicitly as well.
function endpointPath() {
  return `${home()}/.cache/tern-kata/serve.json`;
}

/** The tern-kata binary that runs serve: the bin prop, else tern-kata on the PATH. */
function serveBin() {
  return props()?.bin ?? "tern-kata";
}

export default class KataSpike extends View {
  init(_props, cx) {
    this.handle = cx.focus_handle();
    this.status = "starting";
    this.host = null;
    this.sock = null;
    this.size = null;
    this.workspace = null;
    this.reopen = null; // resolves the wait after a quit or a refusal: a key or a click opens the Pane again
    this.sentDark = null;
    this.origin = { x: 0, y: 0 };
    this.lastPress = { x: 0, y: 0 }; // in window px, from the view's origin
    this.lastPressAt = 0;
    this.heartbeat = null; // the timer task of the open socket's heartbeat
    this.renderer = new Renderer(this);
    this.fields = new Map();
    this.resetSession();
    if (checking()) return;
    cx.spawn(async (cx) => {
      for (;;) {
        const c = String(await nextCommand());
        if (c === "focus") this.handle.focus();
        // `herdr-app do kata-spike.key-<name>` types a key and `kata-spike.click-<text>` clicks the button whose text starts
        // with <text>, so the Pane can be driven without a person at the keyboard.
        const key = c.match(/(?:^|\.)key-(.+)$/)?.[1];
        if (key && this.reopen) this.reopen(); // as a typed key does while the Pane is closed
        else if (key && this.host) {
          // A chord such as ctrl+d: the modifiers before the last +, the key after it.
          const parts = key.length > 1 ? key.split("+") : [key];
          const name = parts.pop() || "+";
          const mods = { control: parts.includes("ctrl"), alt: parts.includes("alt"), shift: parts.includes("shift"), platform: parts.includes("cmd") };
          this.write("i", encodeKey(name, mods) ?? name);
        }
        const click = c.match(/(?:^|\.)click-(.+)$/)?.[1];
        if (click && this.host) {
          const button = this.host.nodes().find((n) => n.k === "button" && str(n.p.text ?? n.p.label ?? n.p.title).startsWith(click));
          if (button) this.renderer.action(button, button.p.actions?.click);
        }
      }
    });
    cx.spawn(async (cx) => this.run(cx));
  }

  async close() {
    for (const f of this.fields.values()) f.state.release();
    this.fields.clear();
    await this.closeSocket();
  }

  /** Forgets what belonged to the last Pane: a new connection is a new Pane, whose node ids and toast keys start over. */
  resetSession() {
    if (this.fieldKeyboard) this.handle.focus(); // the field that had the keyboard is released below
    for (const f of this.fields.values()) f.state.release();
    this.fields.clear(); // node id -> { state, multi, paneText, pending, lastEditAt } for natively edited fields
    this.fieldKeyboard = null; // the native field that has the keyboard
    this.scrolls = new Map();
    this.selected = new Map(); // list id -> the selected item last scrolled to
    this.collapsed = new Map();
    this.months = new Map();
    this.toastGone = new Set();
    this.toastsTimed = new Set();
    this.overlayAt = new Map(); // anchored overlay id -> where it opens, null for centred
    this.pressedInside = new Set();
    this.drag = null;
    this.dragAt = null;
    this.dragMoved = false;
    this.dropOver = null;
    this.dropClaimed = false;
    this.menu = null;
    this.sent = { cols: 0, rows: 0 };
    this.chain = Promise.resolve(); // a write stuck on the old socket does not hold up the new one's
  }

  closeSocket() {
    const sock = this.sock;
    this.sock = null;
    this.heartbeat?.cancel();
    this.heartbeat = null;
    return sock ? sock.close().catch(() => {}) : Promise.resolve();
  }

  // Connection: find or start serve and connect. A dropped connection (serve stopped or gone) reconnects on its own; a Pane
  // that quit or failed, a serve that does not start, a connection that keeps dropping soon after it opens, and a serve of
  // another protocol wait for a key or a click.

  async run(cx) {
    let brief = 0;
    for (;;) {
      let ended;
      let began = 0;
      try {
        const sock = await this.connect(cx);
        began = Date.now();
        ended = sock ? await this.serve(cx, sock) : "refused";
      } catch (e) {
        this.status = `${e?.message ?? e}`;
        ended = e?.unstarted ? "unstarted" : "dropped";
      }
      const ran = began ? Date.now() - began : 0;
      brief = ended === "dropped" && ran <= STEADY_MS ? brief + 1 : 0;
      await this.closeSocket();
      this.host = null;
      this.resetSession();
      if (ended === "dropped" && brief < BRIEF_LIMIT) {
        cx.notify();
        await this.sleep(cx, BACKOFF_MS * 2 ** brief);
        this.status = `reconnecting (${this.status})`;
        cx.notify();
        continue;
      }
      if (ended === "quit") this.status = "tern-kata quit";
      else if (ended === "failed") this.status = `tern-kata's Pane failed: ${this.status}`;
      else if (ended === "dropped") this.status = `the connection to tern-kata serve dropped ${brief} times in a row soon after it opened (${this.status})`;
      this.status = `${this.status.replace(/[.\s]+$/, "")}. Press a key or click to open it again.`;
      cx.notify();
      await new Promise((resolve) => { this.reopen = resolve; });
      this.reopen = null;
      brief = 0;
    }
  }

  folder() {
    this.workspace ??= props()?.folder ?? focused()?.cwd ?? spaces().find((s) => s.active)?.folder ?? home();
    return this.workspace;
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

  /** Whether process pid still runs. */
  async alive(pid) {
    if (!pid) return false;
    try {
      return (await exec("kill", ["-0", String(pid)])).code === 0;
    } catch {
      return false;
    }
  }

  /** A socket to serve, or null when a running serve speaks another protocol (the status says why). */
  async connect(cx) {
    let started = null;
    let nextStart = 0;
    for (const until = Date.now() + START_WAIT_MS; Date.now() < until; ) {
      const ep = await this.endpoint();
      if (ep) {
        if (ep.protocol !== PROTOCOL) {
          if (await this.alive(ep.pid)) {
            this.status = `A tern-kata serve ${ep.version ?? ""} speaking protocol ${ep.protocol ?? "0"} still runs (process ${ep.pid}); this mod speaks ${PROTOCOL}. Stop it with \`hc kill ${SERVE_NAME}\`, or install the mod and tern-kata from the same release.`;
            return null;
          }
          // A serve that is gone left its file behind; the one started below takes the lock and writes its own.
        } else {
          try {
            return await this.open(ep);
          } catch {
            // A stale endpoint: serve is gone. Start it below.
          }
        }
      }
      if ((!started || started.error) && Date.now() >= nextStart) {
        this.status = "starting tern-kata serve";
        cx.notify();
        // hc keeps live terminal names unique, so a second start while one serve runs fails here instead of racing it; --rm
        // frees the name once serve exits.
        started = await exec("hc", ["run", "--name", SERVE_NAME, "--bg", "--rm", "--no-parent", "--", serveBin(), "serve", "--endpoint-file", endpointPath()])
          .then((r) => ({ error: r.code === 0 ? null : (r.stderr || r.stdout).trim() }), (e) => ({ error: `${e?.message ?? e}` }));
        nextStart = Date.now() + START_RETRY_MS;
      }
      await this.sleep(cx, 200);
    }
    const err = new Error(`tern-kata serve did not start${started?.error ? `: ${started.error}` : ""}`);
    err.unstarted = true;
    throw err;
  }

  open(ep) {
    return WebSocket.connect(`${ep.url}?token=${ep.token}&protocol=${PROTOCOL}&cwd=${encodeURIComponent(this.folder())}`);
  }

  /**
   * Runs one Pane on sock and says how it ended: "quit" (it closed its surface), "failed" (serve sent why) or "dropped" (a
   * cut with neither: serve stopped or is gone). cmd/tern-kata/serve.go servePane ends the connection these ways.
   */
  async serve(cx, sock) {
    this.sock = sock;
    const { cols, rows } = this.grid();
    this.sent = { cols, rows };
    this.sentDark = !!settings().dark;
    this.host = new TspHost({
      send: (s) => this.write("i", s),
      hello: { term: "herdr", ver: "", kinds: KINDS, features: FEATURES, cols, cell: CELL, dark: this.sentDark },
    });
    this.write("r", String(rows));
    this.heartbeat = cx.timer.every(HEARTBEAT_MS, () => this.write("p", ""));
    this.status = "connected";
    cx.notify();
    let failure = null;
    for (;;) {
      let m;
      try {
        m = await sock.read();
      } catch (e) {
        if (failure) {
          this.status = failure;
          return "failed";
        }
        this.status = `${e?.message ?? e}`;
        return this.host.everOpened && this.host.surfaces.size === 0 ? "quit" : "dropped";
      }
      // serve's output is binary; its one text message names why the Pane failed.
      if (typeof m === "string") {
        failure = m;
        continue;
      }
      if (this.host.feed(m)) {
        this.afterFrame(cx);
        cx.notify();
      }
    }
  }

  /** Queues a message to the socket open now; one queued for an earlier socket goes nowhere. */
  write(tag, text) {
    const sock = this.sock;
    if (!sock) return;
    const body = utf8(text);
    const frame = new Uint8Array(body.length + 1);
    frame[0] = tag.charCodeAt(0);
    frame.set(body, 1);
    this.chain = this.chain.then(() => sock.write(frame)).catch(() => {});
  }

  grid() {
    const zoom = settings().zoom || 1;
    const w = (this.size?.width ?? 960) / zoom;
    const h = (this.size?.height ?? 800) / zoom;
    return { cols: Math.max(20, Math.floor(w / CELL.w)), rows: Math.max(5, Math.floor(h / CELL.h)) };
  }

  /** Sends the rows first, then the width, so the Pane reads the new rows when it lays out for the new width. */
  resized() {
    if (!this.host) return;
    const { cols, rows } = this.grid();
    if (rows !== this.sent.rows) {
      this.write("r", String(rows));
      this.sent.rows = rows;
    }
    const sf = this.host.surfaceID();
    if (cols !== this.sent.cols && sf) {
      this.host.event({ ev: "resize", sf, cols, cell: CELL, visible: true });
      this.sent.cols = cols;
    }
  }

  /** State that host calls create, made outside render: scroll handles, native fields, toast timers. */
  afterFrame(cx) {
    this.resized(); // a width change while the surface was opening goes out now
    const live = new Set();
    const overlays = new Set();
    for (const n of this.host.nodes()) {
      if (n.k === "list") {
        let handle = this.scrolls.get(n.id);
        if (!handle) {
          handle = ScrollHandle.new();
          this.scrolls.set(n.id, handle);
        }
        // Only a new selection scrolls: a refresh leaves where the person scrolled to.
        if (n.p.selected && this.selected.get(n.id) !== n.p.selected) {
          this.selected.set(n.id, n.p.selected);
          const at = n.c.filter((c) => !c.p.hidden).findIndex((c) => c.id === n.p.selected);
          if (at >= 0) handle.scroll_to_item(at);
        }
      }
      if ((n.k === "input" || n.k === "editor") && this.native(n)) {
        live.add(n.id);
        this.syncField(n);
      }
      if (n.k === "toast" && n.p.ttl && !this.toastsTimed.has(n.id)) {
        this.toastsTimed.add(n.id);
        const gone = this.toastGone; // this Pane's: a later Pane's toast of the same key is another toast
        cx.timer.after(n.p.ttl, (cx) => {
          gone.add(n.id);
          cx.notify();
        });
      }
      if (n.k === "overlay") {
        overlays.add(n.id);
        if (!this.overlayAt.has(n.id)) {
          // An anchored overlay opens at the press that opened it, when one just did (the More button); else centred.
          const fresh = Date.now() - this.lastPressAt < FRESH_PRESS_MS;
          this.overlayAt.set(n.id, fresh ? { ...this.lastPress } : null);
        }
      }
    }
    // An overlay that closed opens again where its next press is: every card's menu has the same id.
    for (const id of this.overlayAt.keys()) if (!overlays.has(id)) this.overlayAt.delete(id);
    let lostKeyboard = false;
    for (const [id, f] of this.fields) {
      if (!live.has(id)) {
        f.state.release();
        this.fields.delete(id);
        if (this.fieldKeyboard === id) {
          this.fieldKeyboard = null;
          lostKeyboard = true;
        }
      }
    }
    // Move the keyboard between the Pane and its focused field only while this view has it: a frame never takes the keyboard
    // from another pane. A field under a modal overlay is drawn, not edited, so the view takes the keyboard meanwhile.
    if (this.handle.is_focused() || this.fieldKeyboard || lostKeyboard) {
      const f = this.host.focus && this.editable(this.host.focus) && this.fields.get(this.host.focus);
      if (f && this.fieldKeyboard !== this.host.focus) f.state.focus();
      else if (!f && (this.fieldKeyboard || lostKeyboard)) this.handle.focus();
    }
  }

  /** Whether the field with this id takes edits now: one on an overlay only while that overlay is on top; any other unless a modal overlay shows. */
  editable(id) {
    const on = (n) => n.id === id || (n.c ?? []).some(on);
    const layer = this.host.region("layer");
    const top = this.topOverlay();
    if (layer && on(layer)) return !top || on(top); // a field on an overlay under the top one is drawn, not edited
    return !this.modalShown();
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
      f = { state, multi, paneText: text, pending: [], lastEditAt: 0 };
      this.fields.set(n.id, f);
      this.place(f, n);
      state.on("change", () => this.fieldChanged(n.id));
      state.on("focus", () => {
        this.fieldKeyboard = n.id;
        if (this.host?.focus !== n.id) this.renderer.send({ ev: "focus", id: n.id });
      });
      state.on("blur", () => {
        if (this.fieldKeyboard === n.id) this.fieldKeyboard = null;
      });
      return;
    }
    // Only a change of the Pane's text counts: a frame that changes something else repeats the last text, which may be older
    // than what was typed since.
    if (text === f.paneText) return;
    f.paneText = text;
    // The Pane echoes each edit back as the field's text, in order: an echo of a value already typed past is not applied, or
    // it would undo the keys typed since.
    if (Date.now() - f.lastEditAt >= ECHO_MS) f.pending = [];
    const echo = f.pending.indexOf(text);
    if (echo >= 0) {
      f.pending.splice(0, echo + 1);
      return;
    }
    f.pending = [];
    if (text === f.state.value()) return;
    f.applying = true;
    f.state.set_value(text); // the Pane changed the text itself (a clear, an undo)
    this.place(f, n);
    f.applying = false;
  }

  /** Puts the field's caret and selection where the Pane says. */
  place(f, n) {
    const end = (n.p.text ?? "").length;
    const cursor = Math.min(n.p.cursor ?? end, end);
    const anchor = Math.min(n.p.anchor ?? cursor, end);
    f.state.set_selected_range({ start: Math.min(cursor, anchor), end: Math.max(cursor, anchor) });
  }

  fieldChanged(id) {
    const f = this.fields.get(id);
    if (!f || !this.host || f.applying) return;
    const now = f.state.value();
    const old = f.pending.length ? f.pending[f.pending.length - 1] : f.paneText;
    if (now === old) return;
    let from = 0;
    while (from < old.length && from < now.length && old[from] === now[from]) from++;
    let tail = 0;
    while (tail < old.length - from && tail < now.length - from && old[old.length - 1 - tail] === now[now.length - 1 - tail]) tail++;
    // Never cut a surrogate pair: the Pane refuses an edit whose ends fall inside one.
    if (from > 0 && isHigh(old.charCodeAt(from - 1))) from--;
    if (tail > 0 && isLow(old.charCodeAt(old.length - tail))) tail--;
    const cursor = f.state.selected_range().end;
    this.renderer.send({ ev: "edit", id, from, to: old.length - tail, text: now.slice(from, now.length - tail), cursor, len: old.length });
    f.pending.push(now);
    f.lastEditAt = Date.now();
  }

  field(n, t) {
    const p = n.p;
    const focusedHere = this.host.focus === n.id;
    const f = this.fields.get(n.id);
    const ring = focusedHere ? t.accent : tone(t, p.tone) ?? t.border;
    if (f && !this.renderer.inert) {
      const el = f.multi ? Textarea.new(f.state).min_h(LINE_PX * 3).py(4) : Input.new(f.state).h(26);
      return el.id(n.id).w_full().flex_none().px(8).rounded(6).border_1().border_color(ring).bg(t.raised).text_color(t.foreground);
    }
    // Drawn, with the caret and selection where the Pane says.
    const text = str(p.text);
    const cursor = p.cursor ?? text.length;
    const anchor = p.anchor ?? cursor;
    const [a, b] = [Math.min(cursor, anchor), Math.max(cursor, anchor)];
    const caret = () => div().w(1).h(16).bg(t.accent);
    let line = h_flex().flex_1().min_w(0).overflow_hidden().whitespace_nowrap().items_center()
      .when(!!p.mono, (e) => e.font_family(settings().font_family));
    if (!text) {
      line = line.when(focusedHere, (e) => e.child(caret())).child(h_flex().text_color(t.dim).children(this.renderer.spans(p.placeholder, t)));
    } else {
      line = line.child(div().child(text.slice(0, a)))
        .when(focusedHere && cursor === a, (e) => e.child(caret()))
        .when(b > a, (e) => e.child(div().bg(t.selection ?? t.selected).child(text.slice(a, b))))
        .when(focusedHere && cursor === b && b > a, (e) => e.child(caret()))
        .child(div().child(text.slice(b)))
        .when(!!p.ghost, (e) => e.child(div().text_color(t.dim).child(p.ghost)));
    }
    let el = h_flex().id(n.id).flex_none().gap(6).px(8).rounded(6).border_1().border_color(ring).bg(t.raised).items_center()
      .when(n.k === "editor", (e) => e.min_h(26 * 2).items_start().py(4)).when(n.k !== "editor", (e) => e.h(26))
      .when(!!p.icon, (e) => e.child(this.renderer.icon(p.icon, t, 13, t.muted)))
      .when(!!p.prefix, (e) => e.child(div().font_family(settings().font_family).text_color(t.muted).child(p.prefix)))
      .when(Array.isArray(p.prompt), (e) => e.children(this.renderer.spans(p.prompt, t)))
      .child(line)
      .when(!!p.unit || !!p.suffix, (e) => e.child(div().font_family(settings().font_family).text_color(t.muted).child(p.unit || p.suffix)));
    if (this.renderer.inert) return el;
    el = el.when(!!p.clear && !!text, (e) => e.child(div().id(`${n.id}.clear`).cursor_pointer().text_color(t.muted)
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

  // Keys go to the Pane as pty input, as Tern sends them. While a native field has the keyboard it edits the text itself and
  // keeps its editing chords (FIELD_CHORDS); the keys the Pane acts on around a field (Escape, Tab, other Ctrl and platform
  // chords, Enter in a one-line field) still go to the Pane. Copy, cut and select-all on the platform key stay with Herdr
  // everywhere, and outside a field paste (platform+V, Ctrl+Shift+V) goes to the Pane as a bracketed paste, which is how Tern
  // delivers one.
  key(e, cx) {
    if (this.reopen) {
      this.reopen();
      return;
    }
    const m = e.modifiers ?? {};
    const k = (e.key ?? "").toLowerCase();
    const paste = k === "v" && (m.platform || (m.control && m.shift));
    if (paste) {
      const text = cx.read_from_clipboard();
      if (text && !this.fieldKeyboard) this.write("i", `\x1b[200~${text}\x1b[201~`);
      return;
    }
    if (m.platform && (k === "c" || k === "x" || k === "a")) return;
    const f = this.fieldKeyboard && this.fields.get(this.fieldKeyboard);
    if (f) {
      const editing = (m.control || m.platform) && FIELD_CHORDS.has(k);
      const pass = !editing && (e.key === "escape" || e.key === "tab" || m.control || m.platform || (e.key === "enter" && !f.multi));
      if (!pass) return;
    }
    // A character typed with Alt (Option, AltGr) is text, not an Alt chord: the key's own letter would be the chord.
    const typed = e.key_char && !m.control && !m.platform && e.key !== "enter" && e.key !== "tab" && (!m.alt || e.key_char !== e.key);
    const bytes = typed ? e.key_char : encodeKey(e.key, m);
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
    // Like an anchored overlay (render.js overlay): on the side of the press with more room, at most that tall (a scroll area
    // here would size to nothing, as an auto-height one does).
    const zoom = settings().zoom || 1; // the press is in window px
    const x = menu.x / zoom;
    const y = menu.y / zoom;
    const height = (this.size?.height ?? 0) / zoom;
    const below = height - y >= y;
    const spot = div().absolute().left(x);
    return (below ? spot.top(y) : spot.bottom(Math.max(0, height - y))).child(
      v_flex().id("menu").min_w(200).max_h(Math.max(MENU_MIN_ROOM, below ? height - y : y)).overflow_hidden()
        .p(4).gap(1).rounded(8).border_1().border_color(t.border).bg(t.popover).text_size(12.5)
        .on_mouse_down("left", () => this.pressedInside.add("menu"))
        .children(rows));
  }

  // Drag: the root follows the pointer across the window once a drag is armed (render.js dragSource), and the release
  // reorders within the drag container or sends the drop target's act.

  finishDrag() {
    const ev = this.dragMoved ? dropEvent((id) => this.host?.findNode(id), this.drag, this.dropOver) : null;
    this.drag = null;
    this.dragAt = null;
    this.dropOver = null;
    if (ev) this.renderer.send(ev);
  }

  /** Sends the outside act of every node a left press landed outside of, then forgets which nodes were pressed. */
  pressedOutside() {
    if (this.menu && !this.pressedInside.has("menu")) this.menu = null;
    for (const n of this.host?.nodes() ?? []) {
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
    const dark = !!settings().dark;
    const sf = this.host?.surfaceID();
    if (sf && dark !== this.sentDark) {
      this.host.event({ ev: "theme", sf, dark });
      this.sentDark = dark;
    }
    const root = v_flex()
      .id("kata-root")
      .track_focus(this.handle)
      .on_key_down((e, cx) => this.key(e, cx))
      .on_mouse_down("left", (e, cx) => {
        if (this.reopen) {
          this.reopen();
          return;
        }
        this.origin = { x: e.position.x - (e.local_position?.x ?? 0), y: e.position.y - (e.local_position?.y ?? 0) };
        this.lastPress = { x: e.position.x - this.origin.x, y: e.position.y - this.origin.y };
        this.lastPressAt = Date.now();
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
      .on_hover((hovered, cx) => {
        // A release outside the view drops nothing: the target under the pointer is forgotten when it leaves.
        if (!hovered && this.dropOver) {
          this.dropOver = null;
          cx.notify();
        }
      })
      .on_window_mouse_move((e, cx) => {
        if (!this.drag) return;
        if (e.pressed_button !== "left") {
          this.drag = null;
          this.dragAt = null;
          this.dragMoved = false;
          cx.notify();
          return;
        }
        if (!this.dragMoved && Math.hypot(e.position.x - this.drag.x, e.position.y - this.drag.y) > 5) this.dragMoved = true;
        if (this.dragMoved) {
          this.dragAt = { x: e.position.x - this.origin.x, y: e.position.y - this.origin.y };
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
    // GPUI hands a press to every element under the pointer, so while a modal overlay shows, the regions under it take none.
    r.inert = this.modalShown();
    root.child(v_flex().flex_1().min_h(0).gap(8).when(!!main, (el) => el.children(r.children(main, t))));
    if (dock) root.child(v_flex().flex_none().gap(4).pt(6).border_t_1().border_color(t.border).children(r.children(dock, t)));
    r.inert = false;
    if (layer && layer.c.length) {
      // An overlay under the top one (the card under its calendar) takes no press: a press there is outside the top one, and
      // the field under the pointer must not take the keyboard and move the Pane's focus.
      const top = this.topOverlay();
      root.children(layer.c.filter((n) => !n.p.hidden).map((n) => {
        r.inert = n.k === "overlay" && n !== top;
        return r.node(n, t);
      }));
      r.inert = false;
    }
    if (this.drag && this.dragMoved && this.dragAt) root.child(this.dragPreview(t));
    if (this.menu) root.child(this.menuView(t));
    return root;
  }

  /** Whether a modal overlay shows: the regions under it take no press and no edit. */
  modalShown() {
    return !!this.host?.region("layer")?.c.some((n) => !n.p.hidden && n.p.modal);
  }

  /** The overlay drawn on top, or null: the one that takes presses while others show. */
  topOverlay() {
    const shown = this.host?.region("layer")?.c.filter((n) => n.k === "overlay" && !n.p.hidden) ?? [];
    return shown[shown.length - 1] ?? null;
  }

  /** The dragged node drawn under the pointer, where the press took it, inert. */
  dragPreview(t) {
    const n = this.host.findNode(this.drag.id);
    if (!n) return div();
    const zoom = settings().zoom || 1; // pointer and bounds are in window px
    const r = this.renderer;
    r.inert = true;
    const el = r.node(n, t);
    r.inert = false;
    return div().absolute().left((this.dragAt.x - this.drag.dx) / zoom).top((this.dragAt.y - this.drag.dy) / zoom)
      .when(this.drag.w > 0, (e) => e.w(this.drag.w / zoom)).opacity(0.85).child(el);
  }
}

function isHigh(code) {
  return code >= 0xd800 && code <= 0xdbff;
}

function isLow(code) {
  return code >= 0xdc00 && code <= 0xdfff;
}
