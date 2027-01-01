import { afterAll, expect, test } from "bun:test";
import { cpSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

// The plugin is loaded as Install lays it out: the hooks module beside the omp extension's rules.
const dir = mkdtempSync(join(tmpdir(), "claude-plugin-"));
cpSync(join(import.meta.dir, "plugin", "hooks"), dir, { recursive: true });
cpSync(join(import.meta.dir, "..", "ompext", "follow.ts"), join(dir, "follow.ts"));
const { register } = await import(join(dir, "register.ts"));
afterAll(() => rmSync(dir, { recursive: true, force: true }));

type Hook = ($: unknown, e: unknown, next: (e: unknown) => Promise<unknown>) => unknown;

const ADDRESS = "dana/cc-31";

async function settle(): Promise<void> {
  for (let i = 0; i < 200; i++) await Promise.resolve();
}

test("a refused message is held, said so, and given after a later turn; a question and a refusal are recorded", async () => {
  const hooks = new Map<string, Hook>();
  register((event: string, ...rest: unknown[]) => hooks.set(event, rest.at(-1) as Hook), {});

  const shown: string[] = [];
  let refusing = true;
  let state: Record<string, unknown> = {};
  const files: Record<string, string> = {};
  const env: Record<string, string> = { KATA_INBOX_USER: ADDRESS, KATA_REF: "demo#ab12", TERN_KATA_CLAUDE_STATE: "/state/s1.claude" };
  const inbox = JSON.stringify({ requests: [{ ref: "ab12", from: "dana", message: "hello" }] });
  const $ = {
    env: { get: async (name: string) => env[name] },
    fs: {
      read: async () => "",
      write: async (path: string, text: string) => {
        files[path] = text;
        if (path.endsWith(".claude")) state = JSON.parse(text);
      },
    },
    session: { cwd: async () => "/work" },
    clock: { now: async () => 0, after: () => ({ cancel() {} }) },
    process: {
      run: async (argv: string[]) => ({ exitCode: 0, stdout: argv[1] === "inbox" ? inbox : "{}" }),
      spawn: () => ({ [Symbol.asyncIterator]: () => ({ next: () => new Promise(() => {}), return: async () => ({ done: true }) }) }),
    },
    prompt: {
      submit: async ({ text }: { text: string }) => {
        if (refusing) return { drop: "the session was stopped and nobody has sent input since" };
        shown.push(text);
        return { text };
      },
    },
  };
  const fire = async (event: string, e: unknown) => {
    await hooks.get(event)!($, e, async () => ({}));
    await settle();
  };

  await fire("session.start", {});
  expect(shown).toEqual([]);
  expect(state.held).toBe(1);

  refusing = false;
  await fire("turn.complete", {});
  expect(shown).toHaveLength(1);
  expect(shown[0]).toContain("hello");
  expect(state.held).toBeUndefined();

  // A second permission stays beside the first, and another call that finishes closes neither.
  await fire("classic.PermissionRequest", { tool_name: "Bash", tool_input: { command: "rm x" } });
  await fire("classic.PermissionRequest", { tool_name: "Write", tool_input: { file_path: "/a" } });
  await fire("classic.PostToolUse", { tool_name: "Read", tool_input: { file_path: "/b" } });
  expect(state.question).toBe("Bash: rm x\nWrite: /a");
  expect(state.ask).toBe("waiting for approval: Bash");
  await fire("classic.PostToolUse", { tool_name: "Bash", tool_input: { command: "rm x" } });
  expect(state.question).toBe("Write: /a");
  expect(state.ask).toBe("waiting for approval: Write");
  await fire("turn.complete", {});
  expect(state.question).toBeUndefined();
  expect(state.ask).toBeUndefined();

  await fire("classic.SessionStart", { session_id: "after-clear", transcript_path: "/t.jsonl" });
  expect(JSON.parse(files["/state/s1.claude.session"]!)).toEqual({ session: "after-clear", transcript: "/t.jsonl" });

  await fire("classic.StopFailure", { error: "rate_limit", last_assistant_message: "You've hit your limit" });
  expect(state.error).toEqual({ status: 429, message: "You've hit your limit" });
  await fire("turn.start", {});
  expect(state.error).toBeUndefined();
  // A turn says Claude Code has its task.
  expect(files["/state/s1.sent"]).toBe("");
});

/** The plugin over a stand-in engine; each call loads its own copy, whose module state is one session's. */
async function session(name: string, inbox: () => unknown[]) {
  const copy = mkdtempSync(join(dir, name));
  cpSync(join(dir, "register.ts"), join(copy, "register.ts"));
  cpSync(join(dir, "follow.ts"), join(copy, "follow.ts"));
  const { register } = await import(join(copy, "register.ts"));
  const hooks = new Map<string, Hook>();
  register((event: string, ...rest: unknown[]) => hooks.set(event, rest.at(-1) as Hook), {});
  const submitted: string[] = [];
  const timers: Array<() => void> = [];
  // removed: the Pane removed the prompt file.
  const session = {
    submitted,
    state: {} as Record<string, unknown>,
    files: {} as Record<string, string>,
    refusing: false,
    removed: false,
    // Set by a test to hold one submit open.
    gate: undefined as Promise<void> | undefined,
    spawns: 0,
    fire,
    fireTimers,
  };
  const env: Record<string, string> = { KATA_INBOX_USER: ADDRESS, KATA_REF: "demo#ab12", TERN_KATA_CLAUDE_STATE: "/state/s.claude" };
  const $ = {
    env: { get: async (key: string) => env[key] },
    fs: {
      read: async () => {
        if (session.removed) throw new Error("ENOENT");
        return "";
      },
      write: async (path: string, text: string) => {
        session.files[path] = text;
        if (path.endsWith(".claude")) session.state = JSON.parse(text);
      },
    },
    // Slow, so that two starts can be under way at once.
    session: { cwd: async () => (await Bun.sleep(2), "/work") },
    clock: {
      now: async () => 0,
      after: (_: number, fn: () => void) => {
        timers.push(fn);
        return { cancel() {} };
      },
    },
    process: {
      spawn: () => {
        session.spawns++;
        return (async function* () {
          await new Promise(() => {});
        })();
      },
      run: async (argv: string[]) => ({
        exitCode: 0,
        stdout: JSON.stringify(argv[1] === "inbox" ? { requests: inbox() } : { reset_required: true }),
      }),
    },
    prompt: {
      submit: async ({ text }: { text: string }) => {
        if (session.refusing) return { drop: "stopped" };
        submitted.push(text);
        await session.gate;
        return { text };
      },
    },
  };
  async function fire(event: string, e: unknown) {
    await hooks.get(event)!($, e, async () => ({}));
    // A start reads the working directory before it follows.
    if (event === "session.start") await Bun.sleep(10);
    await settle();
  }
  async function fireTimers() {
    for (const fn of timers.splice(0)) fn();
    await settle();
  }
  return session;
}

const slot = { ref: "ab12", from: "dana", message: "hello" };
const row = (text: string) => ({ message: { type: "attachment", content: [{ type: "text", text: `while you were working:\n${text}\n` }] } });

test("a message accepted and never shown goes again after the turn, once; one a row carried does not", async () => {
  const s = await session("unseen-", () => [slot]);
  await s.fire("session.start", {});
  expect(s.submitted).toHaveLength(1);
  await s.fire("turn.complete", {});
  await s.fireTimers();
  expect(s.submitted).toHaveLength(2);
  await s.fire("turn.complete", {});
  await s.fireTimers();
  expect(s.submitted).toHaveLength(2);

  const shown = await session("shown-", () => [slot]);
  await shown.fire("session.start", {});
  await shown.fire("session.append", row(shown.submitted[0]!));
  await shown.fire("turn.complete", {});
  await shown.fireTimers();
  expect(shown.submitted).toHaveLength(1);
});

test("a message queued behind a turn is not sent again while the turn it starts runs", async () => {
  const s = await session("queued-", () => [slot]);
  await s.fire("session.start", {});
  await s.fire("turn.complete", {});
  await s.fire("turn.start", {});
  await s.fireTimers();
  expect(s.submitted).toHaveLength(1);
});

test("/clear keeps the follower and what it holds, so a held message arrives once", async () => {
  const s = await session("clear-", () => [slot]);
  s.refusing = true;
  await s.fire("session.start", {});
  await s.fire("session.end", { reason: "clear" });
  await s.fire("session.start", {});
  s.refusing = false;
  await s.fire("turn.complete", {});
  expect(s.submitted).toHaveLength(1);
  expect(s.spawns).toBe(1);
});

test("two session starts at once make one follower", async () => {
  const s = await session("twice-", () => []);
  await Promise.all([s.fire("session.start", {}), s.fire("session.start", {})]);
  expect(s.spawns).toBe(1);
});

test("a tool that runs beside an open question leaves it; the allowed call closes its own", async () => {
  const s = await session("questions-", () => []);
  await s.fire("session.start", {});
  await s.fire("classic.PermissionRequest", { tool_name: "Bash", tool_input: { command: "rm x" } });
  await s.fire("tool.run", { tool: "Read", file_path: "b.go" });
  expect(s.state.question).toBe("Bash: rm x");
  await s.fire("tool.run", { tool: "Bash", command: "rm x" });
  expect(s.state.question).toBeUndefined();
});

test("a Crunch lead reports its named subagents' activity and errors, and gets the run's state after a compaction", async () => {
  const hooks = new Map<string, Hook>();
  register((event: string, ...rest: unknown[]) => hooks.set(event, rest.at(-1) as Hook), {});
  const calls: string[][] = [];
  const shown: string[] = [];
  const env: Record<string, string> = { TERN_KATA_CRUNCH: "R1", TERN_KATA_BIN: "/bin/tk", TERN_KATA_CLAUDE_STATE: "/state/s2.json" };
  const $ = {
    env: { get: async (name: string) => env[name] },
    fs: { write: async () => {} },
    session: { cwd: async () => "/work" },
    clock: { now: async () => 0, after: () => ({ cancel() {} }) },
    process: {
      run: async (argv: string[]) => {
        calls.push(argv);
        return { exitCode: 0, stdout: "The run on demo#r1 is running." };
      },
    },
    prompt: {
      submit: async ({ text }: { text: string }) => {
        shown.push(text);
        return { text };
      },
    },
  };
  const fire = async (event: string, e: unknown) => {
    await hooks.get(event)!($, e, async () => ({}));
    await settle();
  };
  await fire("session.start", {});

  await fire("turn.start", { agentId: "a1", text: "- Give every `kata` command that writes `--teammate Crunch-ab12`." });
  await fire("tool.run", { agentId: "a1", tool: "Bash", tool_use_id: "t1" });
  await fire("tool.run", { agentId: "explorer", tool: "Bash", tool_use_id: "t2" });
  expect(calls).toEqual([["/bin/tk", "crunch-lead", "activity", "--agent", "Crunch-ab12"]]);

  await fire("classic.StopFailure", { agent_id: "a1", error: "rate_limit", last_assistant_message: "You have hit your limit" });
  expect(calls.at(-1)).toEqual(["/bin/tk", "crunch-lead", "provider-error", "--status", "429", "--message", "You have hit your limit", "--agent", "Crunch-ab12"]);

  await fire("classic.StopFailure", { error: "model_not_found", last_assistant_message: "There's an issue with the selected model" });
  expect(calls.at(-1)?.slice(2, 5)).toEqual(["provider-error", "--status", "404"]);

  await fire("classic.SessionStart", { source: "compact", session_id: "s", transcript_path: "/t" });
  expect(calls.at(-1)).toEqual(["/bin/tk", "crunch-lead", "state"]);
  expect(shown.at(-1)).toContain("The run on demo#r1 is running.");
  await fire("session.end", { reason: "exit" });
});

const other = { ref: "cd34", from: "dana", message: "second" };
const bodies = (submitted: string[]) => submitted.map((text) => text.split("\n\n")[1]);

test("the resend timer firing while another message is being submitted loses neither and repeats none", async () => {
  let inbox: unknown[] = [slot];
  const s = await session("race-", () => inbox);
  await s.fire("session.start", {});
  await s.fire("turn.complete", {});
  // The first was accepted and never shown; the second's submit is under way when the timer fires.
  const gate = Promise.withResolvers<void>();
  s.gate = gate.promise;
  inbox = [slot, other];
  await s.fire("session.end", { reason: "other" });
  await s.fire("session.start", {});
  expect(bodies(s.submitted)).toEqual(["hello", "second"]);
  await s.fireTimers();
  s.gate = undefined;
  gate.resolve();
  await settle();
  expect(bodies(s.submitted)).toEqual(["hello", "second", "hello"]);
});

test("a message accepted after the turn ended is not sent again by that turn's timer", async () => {
  let inbox: unknown[] = [slot];
  const s = await session("late-", () => inbox);
  await s.fire("session.start", {});
  await s.fire("turn.complete", {});
  inbox = [slot, other];
  await s.fire("session.end", { reason: "other" });
  await s.fire("session.start", {});
  await s.fireTimers();
  expect(bodies(s.submitted)).toEqual(["hello", "second", "hello"]);
});

test("a compaction holding a queued turn back does not make its message go again", async () => {
  const s = await session("compact-", () => [slot]);
  await s.fire("session.start", {});
  await s.fire("turn.complete", {});
  await s.fire("classic.PreCompact", {});
  await s.fireTimers();
  expect(s.submitted).toHaveLength(1);
});

test("a denied permission closes with its call's result, and two of the same stay two", async () => {
  const s = await session("denied-", () => []);
  await s.fire("session.start", {});
  const use = (id: string) => ({ type: "tool_use", id, name: "Bash", input: { command: "rm x" } });
  await s.fire("session.append", { message: { type: "assistant", content: [use("a"), use("b")] } });
  await s.fire("classic.PermissionRequest", { tool_name: "Bash", tool_input: { command: "rm x" } });
  await s.fire("classic.PermissionRequest", { tool_name: "Bash", tool_input: { command: "rm x" } });
  await s.fire("tool.run", { tool: "Bash", command: "rm x", tool_use_id: "a" });
  await s.fire("classic.PostToolUse", { tool_name: "Bash", tool_input: { command: "rm x" }, tool_use_id: "a" });
  expect(s.state.question).toBe("Bash: rm x");
  await s.fire("session.append", { message: { type: "user", content: [{ type: "tool_result", tool_use_id: "b" }] } });
  expect(s.state.question).toBeUndefined();
});

test("the session record is left as it is until another session is heard of, and a removed agent's files stay away", async () => {
  const s = await session("record-", () => []);
  await s.fire("session.start", {});
  expect(s.files["/state/s.claude.session"]).toBeUndefined();
  s.removed = true;
  s.files = {};
  await s.fire("classic.SessionStart", { session_id: "one", transcript_path: "/t.jsonl" });
  await s.fire("turn.start", {});
  await s.fire("classic.PermissionRequest", { tool_name: "Bash", tool_input: { command: "rm x" } });
  expect(s.files).toEqual({});
});

test("a message set to go again whose row arrives late is not sent again", async () => {
  let inbox: unknown[] = [slot];
  const s = await session("late-row-", () => inbox);
  await s.fire("session.start", {});
  await s.fire("turn.complete", {});
  const gate = Promise.withResolvers<void>();
  s.gate = gate.promise;
  inbox = [slot, other];
  await s.fire("session.end", { reason: "other" });
  await s.fire("session.start", {});
  await s.fireTimers();
  await s.fire("session.append", row(s.submitted[0]!));
  s.gate = undefined;
  gate.resolve();
  await settle();
  expect(bodies(s.submitted)).toEqual(["hello", "second"]);
});

test("a call whose run names no id closes one of two same permission requests, not both", async () => {
  const s = await session("unnamed-", () => []);
  await s.fire("session.start", {});
  const asks = { tool_name: "Bash", tool_input: { command: "rm x" } };
  await s.fire("classic.PermissionRequest", asks);
  await s.fire("classic.PermissionRequest", asks);
  await s.fire("tool.run", { tool: "Bash", command: "rm x" });
  await s.fire("classic.PostToolUse", { ...asks, tool_use_id: "a" });
  expect(s.state.question).toBe("Bash: rm x");
  await s.fire("tool.run", { tool: "Bash", command: "rm x" });
  await s.fire("classic.PostToolUse", { ...asks, tool_use_id: "b" });
  expect(s.state.question).toBeUndefined();
});

async function crunchSession(worker: string) {
  const copy = mkdtempSync(join(tmpdir(), "claude-crunch-"));
  cpSync(join(dir, "register.ts"), join(copy, "register.ts"));
  cpSync(join(dir, "follow.ts"), join(copy, "follow.ts"));
  const { register } = await import(join(copy, "register.ts"));
  const hooks = new Map<string, (...args: unknown[]) => unknown>();
  register((event: string, ...rest: unknown[]) => hooks.set(event, rest.at(-1) as (...args: unknown[]) => unknown), {});
  const env: Record<string, string> = {
    TERN_KATA_BIN: "/bin/tk",
    ...(worker === "" ? { TERN_KATA_CRUNCH: "r1" } : { TERN_KATA_CRUNCH_WORKER: `r1:${worker}` }),
  };
  const calls: string[] = [];
  const timers: Array<() => void> = [];
  const $ = {
    env: { get: async (name: string) => env[name] },
    session: { cwd: async () => "/work" },
    clock: { now: async () => 0, after: (_ms: number, fn: () => void) => (timers.push(fn), { cancel() {} }) },
    process: {
      run: async (argv: string[]) => {
        calls.push(argv.slice(2).join(" "));
        return { exitCode: 0, stdout: "" };
      },
    },
  };
  const fire = async (event: string, e: unknown) => {
    const hook = hooks.get(event);
    if (!hook) throw new Error(`no hook ${event}`);
    await hook($, e, async () => ({}));
    await settle();
  };
  // A call that runs until `running` resolves.
  const hold = async (event: string, e: unknown, running: Promise<void>) => {
    await hooks.get(event)!($, e, async () => running.then(() => ({})));
    await settle();
  };
  await fire("session.start", {});
  return { calls, fire, hold, timers };
}

test("a Crunch lead says when its turn is held by the question form or a subagent it waits for", async () => {
  const s = await crunchSession("");
  await s.fire("tool.run", { tool: "Agent", tool_use_id: "a", run_in_background: true });
  await s.fire("tool.run", { tool: "AskUserQuestion", tool_use_id: "q", questions: [] });
  await s.fire("tool.run", { tool: "Agent", tool_use_id: "b" });
  expect(s.calls.filter((c) => c.startsWith("waiting"))).toEqual(["waiting --form", "waiting --over", "waiting", "waiting --over"]);
});

// The run drops a wait it hears nothing of, so the lead's program says it again each minute, until the wait is over.
test("a Crunch lead says each minute that its turn is still held", async () => {
  const s = await crunchSession("");
  const running = Promise.withResolvers<void>();
  const held = s.hold("tool.run", { tool: "Agent", tool_use_id: "b" }, running.promise);
  await settle();
  for (let minute = 0; minute < 2; minute++) {
    for (const tick of s.timers.splice(0)) tick();
    await settle();
  }
  running.resolve();
  await held;
  for (const tick of s.timers.splice(0)) tick();
  await settle();
  expect(s.calls.filter((c) => c.startsWith("waiting"))).toEqual(["waiting", "waiting", "waiting", "waiting --over"]);
});

// A stuck agent ends the excuse of a wait for subagents, not of a form the person has yet to answer.
test("a Crunch lead says when a question form is among the calls that hold its turn", async () => {
  const s = await crunchSession("");
  const agent = Promise.withResolvers<void>();
  const form = Promise.withResolvers<void>();
  const held = s.hold("tool.run", { tool: "Agent", tool_use_id: "a" }, agent.promise);
  const asked = s.hold("tool.run", { tool: "AskUserQuestion", tool_use_id: "q", questions: [] }, form.promise);
  await settle();
  form.resolve();
  await asked;
  agent.resolve();
  await held;
  expect(s.calls.filter((c) => c.startsWith("waiting"))).toEqual(["waiting", "waiting --form", "waiting", "waiting --over"]);
});

// Claude Code runs the tool only once the form is answered; a form the person dismisses is never run at all.
for (const answer of ["answered", "dismissed", "cleared away"]) {
  test(`a Crunch lead's turn is held from the moment its question form opens until it is ${answer}`, async () => {
    const s = await crunchSession("");
    const waits = () => s.calls.filter((c) => c.startsWith("waiting"));
    const call = { tool: "AskUserQuestion", tool_use_id: "q", questions: [] };
    await s.fire("classic.PreToolUse", call);
    for (const tick of s.timers.splice(0)) tick();
    await settle();
    expect(waits()).toEqual(["waiting --form", "waiting --form"]);
    if (answer === "answered") await s.fire("tool.run", call);
    if (answer === "cleared away") await s.fire("session.end", { reason: "clear" });
    else await s.fire("session.append", { message: { type: "user", content: [{ type: "tool_result", tool_use_id: "q" }] } });
    expect(waits()).toEqual(["waiting --form", "waiting --form", "waiting --over"]);
  });
}

for (const answer of ["answered", "dismissed"]) {
  test(`a Crunch lead's question form that opens without a call id is let go once ${answer}`, async () => {
    const s = await crunchSession("");
    const waits = () => s.calls.filter((c) => c.startsWith("waiting"));
    await s.fire("session.append", { message: { type: "assistant", content: [{ type: "tool_use", id: "q", name: "AskUserQuestion", input: {} }] } });
    await s.fire("classic.PreToolUse", { tool: "AskUserQuestion", questions: [] });
    if (answer === "answered") await s.fire("tool.run", { tool: "AskUserQuestion", tool_use_id: "q", questions: [] });
    else await s.fire("session.append", { message: { type: "user", content: [{ type: "tool_result", tool_use_id: "q" }] } });
    expect(waits()).toEqual(["waiting --form", "waiting --over"]);
  });
}

test("a subagent's question form lets go of no form the lead holds without a call id", async () => {
  const s = await crunchSession("");
  await s.fire("classic.PreToolUse", { tool: "AskUserQuestion", questions: [] });
  await s.fire("tool.run", { agentId: "a1", tool: "AskUserQuestion", tool_use_id: "s", questions: [] });
  await s.fire("session.append", { agentId: "a1", message: { type: "assistant", content: [{ type: "tool_use", id: "s2", name: "AskUserQuestion", input: {} }] } });
  await s.fire("session.append", { agentId: "a1", message: { type: "user", content: [{ type: "tool_result", tool_use_id: "s2" }] } });
  expect(s.calls.filter((c) => c.startsWith("waiting"))).toEqual(["waiting --form"]);
});

test("a Crunch agent that ends its turn for a background command stays at work", async () => {
  const real = Date.now;
  let now = real();
  Date.now = () => now;
  try {
    const s = await crunchSession("Crunch-ab12");
    await s.fire("turn.start", {});
    await s.fire("classic.Stop", { background_tasks: [{ id: "b1", type: "shell", status: "running" }] });
    await s.fire("turn.complete", {});
    s.calls.length = 0;
    now += 120_000;
    for (const tick of s.timers.splice(0)) tick();
    await settle();
    expect(s.calls).toContain("activity --agent Crunch-ab12 --running");
  } finally {
    Date.now = real;
  }
});
