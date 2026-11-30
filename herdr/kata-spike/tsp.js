// A minimal TSP host: the half of the Tern Surface Protocol that Tern plays. It reads the program's output (TSP messages
// among other bytes), keeps each surface's node tree, acks frames, and encodes events and keys as program input.
// No Herdr or GPUI imports, so it also runs under Bun against a live serve.

const ESC = 0x1b;

// Herdr's script runtime has no TextEncoder or TextDecoder.
/** Encodes text as UTF-8. */
export function utf8(text) {
  const out = [];
  for (const ch of text) {
    const c = ch.codePointAt(0);
    if (c < 0x80) out.push(c);
    else if (c < 0x800) out.push(0xc0 | (c >> 6), 0x80 | (c & 63));
    else if (c < 0x10000) out.push(0xe0 | (c >> 12), 0x80 | ((c >> 6) & 63), 0x80 | (c & 63));
    else out.push(0xf0 | (c >> 18), 0x80 | ((c >> 12) & 63), 0x80 | ((c >> 6) & 63), 0x80 | (c & 63));
  }
  return Uint8Array.from(out);
}

/** Decodes UTF-8 bytes; the caller passes whole messages, so no sequence is cut. */
export function fromUtf8(bytes) {
  let s = "";
  for (let i = 0; i < bytes.length; ) {
    const b = bytes[i];
    let c, n;
    if (b < 0x80) { c = b; n = 1; }
    else if (b < 0xe0) { c = ((b & 31) << 6) | (bytes[i + 1] & 63); n = 2; }
    else if (b < 0xf0) { c = ((b & 15) << 12) | ((bytes[i + 1] & 63) << 6) | (bytes[i + 2] & 63); n = 3; }
    else { c = ((b & 7) << 18) | ((bytes[i + 1] & 63) << 12) | ((bytes[i + 2] & 63) << 6) | (bytes[i + 3] & 63); n = 4; }
    s += String.fromCodePoint(c);
    i += n;
  }
  return s;
}

const OPENER = utf8("\x1b_tsp;");

/** Encodes one TSP message from the terminal side. */
export function message(verb, body) {
  return `\x1b_tsp;${verb};${JSON.stringify(body)}\x1b\\`;
}

/** Splits "verb;k=v;...;body" into its verb, params and body. */
function split(inner) {
  const semi = inner.indexOf(";");
  if (semi < 0) return { verb: inner, params: {}, body: "" };
  const verb = inner.slice(0, semi);
  const params = {};
  let pos = semi + 1;
  for (;;) {
    const n = inner.indexOf(";", pos);
    if (n < 0) break;
    const seg = inner.slice(pos, n);
    const eq = seg.indexOf("=");
    if (eq <= 0 || !/^[A-Za-z0-9_-]+$/.test(seg.slice(0, eq)) || !/^[\x21-\x3a\x3c-\x7e]*$/.test(seg.slice(eq + 1))) break;
    params[seg.slice(0, eq)] = seg.slice(eq + 1);
    pos = n + 1;
  }
  return { verb, params, body: inner.slice(pos) };
}

export class TspHost {
  /**
   * @param {object} o
   * @param {(bytes: string) => void} o.send  writes program input (TSP replies, events, keys)
   * @param {object} o.hello  the hello reply's fields (kinds, features, cols, cell, dark, ver, ...)
   */
  constructor({ send, hello }) {
    this.send = send;
    this.hello = hello;
    this.buf = new Uint8Array(0);
    this.chunks = {};
    this.surfaces = new Map(); // id -> { id, open, nodes: Map, root: node }
    this.sheets = {};
    this.focus = null;
    this.reveals = [];
    this.errors = []; // the last ops the tree could not apply, newest last
    this.everOpened = false; // whether the program opened a surface on this connection
    this.title = null;
  }

  /** Feeds program output; returns true when a tree changed. */
  feed(bytes) {
    const joined = new Uint8Array(this.buf.length + bytes.length);
    joined.set(this.buf);
    joined.set(bytes, this.buf.length);
    this.buf = joined;
    let changed = false;
    let start = 0;
    for (;;) {
      const at = this.indexOf(this.buf, OPENER, start);
      if (at < 0) {
        // Keep a possible partial opener at the tail.
        const keep = Math.min(OPENER.length - 1, this.buf.length - start);
        let tail = 0;
        for (let n = keep; n > 0; n--) {
          if (this.startsWith(this.buf, this.buf.length - n, OPENER.subarray(0, n))) { tail = n; break; }
        }
        this.buf = this.buf.slice(this.buf.length - tail);
        return changed;
      }
      let end = -1;
      for (let i = at + OPENER.length; i + 1 < this.buf.length; i++) {
        if (this.buf[i] === ESC && this.buf[i + 1] === 0x5c) { end = i; break; }
      }
      if (end < 0) {
        this.buf = this.buf.slice(at);
        return changed;
      }
      const inner = fromUtf8(this.buf.subarray(at + OPENER.length, end));
      start = end + 2;
      if (this.handle(inner)) changed = true;
    }
  }

  indexOf(hay, needle, from) {
    outer: for (let i = from; i + needle.length <= hay.length; i++) {
      for (let j = 0; j < needle.length; j++) if (hay[i + j] !== needle[j]) continue outer;
      return i;
    }
    return -1;
  }

  startsWith(hay, at, prefix) {
    for (let j = 0; j < prefix.length; j++) if (hay[at + j] !== prefix[j]) return false;
    return true;
  }

  handle(inner) {
    let { verb, params, body } = split(inner);
    if (params.c !== undefined) {
      this.chunks[params.c] = (this.chunks[params.c] ?? { verb, params, body: "" });
      const c = this.chunks[params.c];
      if (c !== undefined && body) c.body += body;
      if (params.m === "1") return false;
      delete this.chunks[params.c];
      ({ verb, params, body } = c);
    }
    let msg;
    try { msg = body ? JSON.parse(body) : {}; } catch { return false; }
    switch (verb) {
      case "q":
        if (msg.q === "hello") this.send(message("r", { r: "hello", v: 1, apc: 1 << 20, credits: 4, ...this.hello }));
        if (msg.q === "blobs") this.send(message("r", { r: "blobs", have: [] }));
        return false;
      case "o":
        this.surfaces.set(msg.id, { id: msg.id, open: msg, nodes: new Map(), roots: {} });
        this.everOpened = true;
        if (msg.title) this.title = msg.title;
        return true;
      case "s":
        if (msg.css == null) delete this.sheets[msg.name]; else this.sheets[msg.name] = msg.css;
        return false;
      case "x":
        this.surfaces.delete(msg.id);
        return true;
      case "f":
        this.frame(msg);
        return true;
    }
    return false;
  }

  frame(f) {
    const sf = this.surfaces.get(f.sf);
    if (!sf) return;
    f.ops.forEach((op, i) => {
      try {
        this.op(sf, op);
      } catch (e) {
        // A tree that missed an op has diverged from the program's; say so where Herdr logs mods.
        const err = `${f.s}/${i} ${op[0]}: ${e.message}`;
        console.log(`kata-spike: ${err}`);
        this.errors.push(err);
        if (this.errors.length > 50) this.errors.shift();
      }
    });
    if (sf.open.listen !== false) this.event({ ev: "ack", sf: sf.id, s: f.s });
  }

  build(sf, wire, parent) {
    const node = { id: wire.id, k: wire.k, p: wire.p ?? {}, c: [], parent };
    sf.nodes.set(node.id, node);
    for (const child of wire.c ?? []) node.c.push(this.build(sf, child, node));
    return node;
  }

  drop(sf, node) {
    sf.nodes.delete(node.id);
    for (const c of node.c) this.drop(sf, c);
  }

  insert(sf, node, parentID, before) {
    if (parentID === sf.id) {
      sf.roots[node.id] = node;
      node.parent = null;
      return;
    }
    const parent = sf.nodes.get(parentID);
    if (!parent) throw new Error(`unknown parent ${parentID}`);
    node.parent = parent;
    const at = before == null ? -1 : parent.c.findIndex((c) => c.id === before);
    if (at < 0) parent.c.push(node); else parent.c.splice(at, 0, node);
  }

  detach(sf, node) {
    if (node.parent) node.parent.c = node.parent.c.filter((c) => c !== node);
    else delete sf.roots[node.id];
  }

  op(sf, op) {
    const [name, a, b, c, d] = op;
    switch (name) {
      case "add": {
        const node = this.build(sf, d, null);
        this.insert(sf, node, b, c);
        return;
      }
      case "del": {
        const node = sf.nodes.get(a) ?? sf.roots[a];
        if (!node) throw new Error(`unknown id ${a}`);
        this.detach(sf, node);
        this.drop(sf, node);
        return;
      }
      case "move": {
        const node = sf.nodes.get(a);
        if (!node) throw new Error(`unknown id ${a}`);
        this.detach(sf, node);
        this.insert(sf, node, b, c);
        return;
      }
      case "set": {
        const node = sf.nodes.get(a);
        if (!node) throw new Error(`unknown id ${a}`);
        for (const [k, v] of Object.entries(b)) {
          if (v === null) delete node.p[k]; else node.p[k] = v;
        }
        return;
      }
      case "text": {
        const node = sf.nodes.get(a);
        if (!node) throw new Error(`unknown id ${a}`);
        node.p.text = b === "append" ? (node.p.text ?? "") + c : c;
        return;
      }
      case "splice": {
        const node = sf.nodes.get(a);
        if (!node) throw new Error(`unknown id ${a}`);
        const t = node.p.text ?? "";
        node.p.text = t.slice(0, b) + d + t.slice(b + c); // UTF-16 offsets, as JS strings count
        return;
      }
      case "focus":
        this.focus = a;
        return;
      case "reveal":
        this.reveals.push({ id: a, at: b });
        return;
      case "scroll":
      case "settle":
      case "suspend":
      case "resume":
        return;
      default:
        throw new Error(`unknown op ${name}`);
    }
  }

  /** Sends an event from the terminal side. */
  event(ev) {
    this.send(message("e", ev));
  }

  /** The node tree of region ("main", "dock", "layer") of the first open surface. */
  region(name) {
    for (const sf of this.surfaces.values()) {
      if (sf.roots[name]) return sf.roots[name];
    }
    return null;
  }

  surfaceID() {
    for (const sf of this.surfaces.values()) return sf.id;
    return null;
  }

  /** Every node of every open surface. */
  nodes() {
    const out = [];
    for (const sf of this.surfaces.values()) out.push(...sf.nodes.values());
    return out;
  }

  /** The node with id, a region root included, or null. */
  findNode(id) {
    for (const sf of this.surfaces.values()) {
      const n = sf.nodes.get(id) ?? sf.roots[id];
      if (n) return n;
    }
    return null;
  }
}

/** Kitty CSI u modifier value for a key event's modifiers. */
function mods(m) {
  return 1 + (m.shift ? 1 : 0) + (m.alt ? 2 : 0) + (m.control || m.ctrl ? 4 : 0) + (m.platform || m.meta ? 8 : 0);
}

const NAMED = {
  enter: 13, escape: 27, tab: 9, backspace: 127,
};
const ARROWS = { up: "A", down: "B", right: "C", left: "D", home: "H", end: "F" };
// Keys sent as CSI <code> ~, with the codes tern-sdk's key decoder reads (keys.go tildeKeys).
const TILDE = {
  pageup: 5, pagedown: 6, delete: 3, insert: 2,
  f1: 11, f2: 12, f3: 13, f4: 14, f5: 15, f6: 17, f7: 18, f8: 19, f9: 20, f10: 21, f11: 23, f12: 24,
};

/**
 * Encodes a key as the pty input bytes Tern would send: kitty CSI u for keys with modifiers and named keys, plain text for
 * a printable character without them.
 */
export function encodeKey(key, m = {}) {
  const md = mods(m);
  const k = key.toLowerCase();
  const tilde = TILDE[k.replace("-", "")];
  if (ARROWS[k]) return md === 1 ? `\x1b[${ARROWS[k]}` : `\x1b[1;${md}${ARROWS[k]}`;
  if (tilde) return `\x1b[${tilde}${md === 1 ? "" : ";" + md}~`;
  if (k === "space") return md === 1 ? " " : `\x1b[32;${md}u`;
  if (NAMED[k] !== undefined) return md === 1 && k !== "escape" ? String.fromCharCode(NAMED[k]) : `\x1b[${NAMED[k]};${md}u`;
  if ([...key].length === 1) {
    const ch = key;
    if (md === 1 || md === 2) return ch; // shift is in the character itself
    return `\x1b[${ch.toLowerCase().codePointAt(0)};${md}u`;
  }
  return null;
}
