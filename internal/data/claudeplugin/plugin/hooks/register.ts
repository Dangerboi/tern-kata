// tern-kata's plugin for a Claude Code agent it started: delivers what omp's extension would deliver (follow.ts is that
// extension's own rules, written beside this file) and records in TERN_KATA_CLAUDE_STATE what the agent waits on, for the
// Pane. In a Crunch it also reports to `tern-kata crunch-lead` what omp's extension reports there: the activity and provider
// errors of the run's agents, and to the lead the run's state after a compaction. No hook here answers, blocks or decides
// anything: each passes its event on.

import type { EngineInterface, Register } from "claude-code";
import { createActivity, createFollower, readConfig, type Follower, type Spawned } from "./follow.ts";

const RUN_TIMEOUT_MS = 30000;
// How long after a turn a prompt still queued behind it has to start the next one.
const UNSEEN_MS = 3000;
// A message is submitted at most this often: a session that never shows it must not get it at every turn's end for ever.
const MAX_SUBMITS = 2;

/** What the Pane reads (claudeState in program_claude.go). A state file exists once the session has started. */
interface State {
  /** Every question and permission still open. */
  question?: string;
  /** What an Attention request says of the first: a permission is named by its tool alone. */
  ask?: string;
  /** The session the agent is in and its transcript, which a restart resumes. */
  session?: string;
  transcript?: string;
  error?: { status: number; message: string };
  /** Messages the session refused and this plugin still holds. */
  held?: number;
}

let follower: Follower | undefined;
let statePath: string | undefined;
const state: State = {};
interface Message {
  text: string;
  submits: number;
}
const held: Message[] = [];
// Submitted messages no row of the conversation has carried yet: accepted is not the same as read.
let unseen: Message[] = [];
let turns = 0;
let startedAt = 0;
// One submit at a time keeps the messages in the order they came.
let submitting: Promise<void> = Promise.resolve();
let writing: Promise<void> = Promise.resolve();

function save($: EngineInterface): Promise<void> {
  const path = statePath;
  if (path === undefined) return Promise.resolve();
  state.held = held.length || undefined;
  const text = JSON.stringify(state);
  writing = writing.then(() => $.fs.write(path, text)).catch(() => {});
  return writing;
}

// wait: false puts the message into the running turn after its tool calls, and starts a turn when the session is idle or the
// turn has no step left. asUser: the text reads as omp's user message does, and itself says whose it is.
async function submit($: EngineInterface, text: string): Promise<boolean> {
  try {
    const sent = await $.prompt.submit({ text, asUser: true, wait: false });
    return !("drop" in sent && sent.drop);
  } catch {
    return false;
  }
}

// A refused message (the person stopped a turn and has not typed since) stays held, in order, until a later turn ends.
function deliver($: EngineInterface, text: string): void {
  held.push({ text, submits: 0 });
  flush($);
}

function flush($: EngineInterface): void {
  submitting = submitting
    .then(async () => {
      while (held.length > 0) {
        const message = held[0]!;
        // Listed before the call: its row can be appended before the call resolves.
        unseen.push(message);
        if (!(await submit($, message.text))) {
          unseen = unseen.filter((m) => m !== message);
          break;
        }
        message.submits++;
        held.shift();
      }
      await save($);
    })
    .catch(() => {});
}

// Claude Code accepts a message sent during a final answer and can then drop it. One no row has carried once the turn is over,
// and no queued turn has followed, goes again.
function resendUnseen($: EngineInterface): void {
  if (unseen.length === 0) return;
  const turn = turns;
  $.clock.after(UNSEEN_MS, () => {
    if (turn !== turns) return;
    held.unshift(...unseen.filter((m) => m.submits < MAX_SUBMITS));
    unseen = [];
    flush($);
  });
}

function spawnKata($: EngineInterface, args: string[], cwd: string): Spawned {
  const stream = $.process.spawn({ argv: ["kata", ...args], cwd });
  const pieces = stream[Symbol.asyncIterator]();
  let ended!: (code: number) => void;
  const exited = new Promise<number>((resolve) => {
    ended = resolve;
  });
  async function* lines(): AsyncGenerator<string> {
    let pending = "";
    try {
      for (;;) {
        const step = await pieces.next();
        if (step.done) return;
        if (step.value.stream !== "stdout") continue;
        const parts = (pending + step.value.text).split("\n");
        pending = parts.pop() ?? "";
        yield* parts;
      }
    } finally {
      ended(0);
    }
  }
  return {
    lines: lines(),
    exited,
    kill: () => {
      void pieces.return?.(undefined as never).catch(() => undefined);
      ended(0);
    },
  };
}

async function start($: EngineInterface): Promise<void> {
  // Claude Code lists what a module reads from the environment, so each name is spelled where it is read.
  statePath = await $.env.get("TERN_KATA_CLAUDE_STATE");
  await save($);
  const env = {
    KATA_INBOX_USER: await $.env.get("KATA_INBOX_USER"),
    KATA_REF: await $.env.get("KATA_REF"),
    TERN_KATA_FORWARD_COMMENTS: await $.env.get("TERN_KATA_FORWARD_COMMENTS"),
    TERN_KATA_MESSAGE_FROM: await $.env.get("TERN_KATA_MESSAGE_FROM"),
    TERN_KATA_VERIFIED_SENDERS: await $.env.get("TERN_KATA_VERIFIED_SENDERS"),
    TERN_KATA_COORDINATOR: await $.env.get("TERN_KATA_COORDINATOR"),
    TERN_KATA_COORDINATING: await $.env.get("TERN_KATA_COORDINATING"),
  };
  await startCrunch($);
  const config = readConfig(env);
  if (!config) return;
  const cwd = await $.session.cwd();
  startedAt = await $.clock.now();
  // Made once and only started again, as in omp: it remembers what it delivered. Nothing is awaited between here and start.
  const lead = crunch;
  follower ??= createFollower({
    ...config,
    // A full agent's lead may be replaced while it runs; a report of its activity answers who leads now.
    currentCoordinator: lead?.worker ? async () => (await crunchLead($, lead.bin, "activity", ["--agent", lead.worker]))?.trim() || undefined : undefined,
    spawn: (args) => spawnKata($, args, cwd),
    run: async (args) => {
      const result = await $.process.run(["kata", ...args], { cwd, timeoutMs: RUN_TIMEOUT_MS });
      return { code: result.exitCode, stdout: result.stdout };
    },
    deliver: (text) => deliver($, text),
    now: () => startedAt,
    setTimer: (fn, ms) => $.clock.after(ms, fn),
    clearTimer: (handle) => (handle as { cancel(): void }).cancel(),
  });
  follower.start();
}

// In a Crunch: the lead has no name, a full agent has the one the run gave it.
let crunch: { bin: string; worker: string; activity: ReturnType<typeof createActivity> } | undefined;
// Claude Code names no subagent, so each is told apart by the teammate its brief gives it, seen at its first turn.
const subagents = new Map<string, string>();
const BRIEF_NAME = /--teammate[ =](Crunch-[\w-]+)/i;

async function crunchLead($: EngineInterface, bin: string, command: string, args: string[] = []): Promise<string | undefined> {
  try {
    const result = await $.process.run([bin, "crunch-lead", command, ...args], { cwd: await $.session.cwd(), timeoutMs: RUN_TIMEOUT_MS });
    if (result.exitCode === 0) return result.stdout;
  } catch {
    // the run is told nothing, which the drive's own looks make up for
  }
  return undefined;
}

// The name a subagent reports under, "" for one that is not the run's. A full agent's own subagents work for it.
function crunchName(agentId: string | undefined): string {
  if (!crunch) return "";
  if (crunch.worker !== "") return agentId === undefined ? crunch.worker : `${crunch.worker}.${agentId}`;
  return agentId === undefined ? "" : (subagents.get(agentId) ?? "");
}

function observe(agentId: string | undefined, event: Record<string, unknown>): void {
  const id = crunchName(agentId);
  if (id !== "") crunch?.activity.observe(id, event);
}

// Nothing tells of the error again, and a lost report leaves the run going.
async function reportError($: EngineInterface, agentId: string | undefined, status: number, message: string): Promise<void> {
  if (!crunch) return;
  const args = ["--status", String(status), "--message", message.slice(0, 2000)];
  const who = crunchName(agentId) || agentId || "";
  if (who !== "") args.push("--agent", who);
  for (let tried = 0; tried < 3; tried++) {
    if ((await crunchLead($, crunch.bin, "provider-error", args)) !== undefined) return;
  }
}

async function startCrunch($: EngineInterface): Promise<void> {
  const bin = ((await $.env.get("TERN_KATA_BIN")) ?? "").trim();
  const run = ((await $.env.get("TERN_KATA_CRUNCH")) ?? "").trim();
  const worker = ((await $.env.get("TERN_KATA_CRUNCH_WORKER")) ?? "").split(":")[1]?.trim() ?? "";
  if (bin === "" || (run === "" && worker === "")) return;
  crunch = {
    bin,
    worker: run === "" ? worker : "",
    activity: createActivity(
      (name, running) => void crunchLead($, bin, "activity", running ? ["--agent", name, "--running"] : ["--agent", name]),
      () => ({
        setTimeout: (fn, ms) => $.clock.after(ms, fn),
        clearTimer: (handle) => (handle as { cancel(): void }).cancel(),
      }),
    ),
  };
}

async function compacted($: EngineInterface): Promise<void> {
  if (!crunch || crunch.worker !== "") return;
  const state = await crunchLead($, crunch.bin, "state");
  deliver(
    $,
    state
      ? `The conversation was compacted. See which of your subagents still run before you start anything. Here is where the Crunch you lead stands:\n\n${state}`
      : "The conversation was compacted and the Crunch's state could not be read: run `tern-kata crunch-lead state` yourself.",
  );
}

function text(value: unknown): string {
  return typeof value === "string" ? value : "";
}

// The question and its choices, or the command or path a permission is asked for.
function asked(tool: string, input: unknown): string {
  const args = (typeof input === "object" && input !== null ? input : {}) as Record<string, unknown>;
  if (tool === "AskUserQuestion" && Array.isArray(args.questions)) {
    return args.questions
      .map((q: { question?: unknown; options?: Array<{ label?: unknown }> }) => {
        const options = (q.options ?? []).map((o) => text(o.label)).filter((label) => label !== "");
        return options.length > 0 ? `${text(q.question)} (${options.join(" / ")})` : text(q.question);
      })
      .join("\n");
  }
  const detail = text(args.command) || text(args.file_path) || text(args.url) || text(args.path);
  return detail ? `${tool}: ${detail}` : tool;
}

// What is open, by the text the card shows, with what an Attention request says of it. PermissionRequest names no call, so the
// text also tells which one a PostToolUse closes.
const open = new Map<string, string>();

function showOpen($: EngineInterface): void {
  state.question = open.size > 0 ? [...open.keys()].join("\n") : undefined;
  state.ask = open.values().next().value;
  void save($);
}

function waitingFor($: EngineInterface, tool: string, input: unknown): void {
  const question = asked(tool, input);
  open.set(question, tool === "AskUserQuestion" ? question : `waiting for approval: ${tool}`);
  showOpen($);
}

function answered($: EngineInterface, tool: string, input: unknown): void {
  if (open.delete(asked(tool, input))) showOpen($);
}

const STATUS: Record<string, number> = {
  rate_limit: 429,
  authentication_failed: 401,
  oauth_org_not_allowed: 403,
  billing_error: 402,
  model_not_found: 404,
};

export const register: Register = (on) => {
  on("session.start", async ($, e, next) => {
    const result = await next(e);
    void start($).catch(() => {});
    return result;
  });
  // /clear and /resume end a conversation, not the process, and no session.start follows them: the follower goes on.
  on("session.end", async ($, e, next) => {
    if (e.reason !== "clear" && e.reason !== "resume") {
      follower?.stop();
      crunch?.activity.stop();
    } else if (open.size > 0) {
      open.clear();
      showOpen($);
    }
    return next(e);
  });
  // A row of the main conversation that is not the model's and carries a submitted text is that message arriving.
  on("session.append", ($, e, next) => {
    observe(e.agentId, { type: "message_end" });
    if (unseen.length > 0 && e.agentId === undefined && e.message.type !== "assistant") {
      const texts = e.message.content.map((block: { type: string; text?: unknown }) => (block.type === "text" ? text(block.text) : ""));
      unseen = unseen.filter((m) => !texts.some((t: string) => t.includes(m.text.trim())));
    }
    return next(e);
  });
  on("classic.PreToolUse", { tool: "AskUserQuestion" }, ($, e, next) => {
    waitingFor($, "AskUserQuestion", e);
    return next(e);
  });
  on("classic.PermissionRequest", ($, e, next) => {
    waitingFor($, e.tool_name, e.tool_input);
    return next(e);
  });
  on("classic.SessionStart", ($, e, next) => {
    state.session = e.session_id;
    state.transcript = e.transcript_path;
    void save($);
    if (e.source === "compact") void compacted($).catch(() => {});
    return next(e);
  });
  // A call that runs has been allowed. AskUserQuestion's question is asked while it runs, so only its end closes it.
  on("tool.run", async ($, e, next) => {
    if (e.tool !== "AskUserQuestion") answered($, e.tool, e);
    observe(e.agentId, { type: "tool_execution_start", toolCallId: e.tool_use_id });
    try {
      return await next(e);
    } finally {
      observe(e.agentId, { type: "tool_execution_end", toolCallId: e.tool_use_id });
    }
  });
  on("classic.PermissionDenied", ($, e, next) => {
    answered($, e.tool_name, e.tool_input);
    return next(e);
  });
  on("classic.PostToolUse", ($, e, next) => {
    answered($, e.tool_name, e.tool_input);
    return next(e);
  });
  on("classic.PostToolUseFailure", ($, e, next) => {
    answered($, e.tool_name, e.tool_input);
    return next(e);
  });
  on("classic.StopFailure", ($, e, next) => {
    const kind = text(e.error);
    const error = { status: STATUS[kind] ?? 0, message: (text(e.last_assistant_message) || text(e.error_details) || kind).trim() };
    void reportError($, e.agent_id, error.status, error.message).catch(() => {});
    if (e.agent_id === undefined) {
      state.error = error;
      void save($);
    }
    return next(e);
  });
  on("turn.start", ($, e, next) => {
    if (e.agentId !== undefined && !subagents.has(e.agentId)) {
      const name = text(e.text).match(BRIEF_NAME)?.[1];
      if (name) subagents.set(e.agentId, name);
    }
    observe(e.agentId, { type: "turn_start" });
    if (e.agentId === undefined) turns++;
    if (e.agentId === undefined && state.error !== undefined) {
      state.error = undefined;
      void save($);
    }
    return next(e);
  });
  // The end of a turn is where a refused message is tried again: the person has typed since, or it stays held.
  on("turn.complete", async ($, e, next) => {
    const result = await next(e);
    observe(e.agentId, { type: "agent_end" });
    if (e.agentId === undefined) {
      if (open.size > 0) {
        open.clear();
        showOpen($);
      }
      resendUnseen($);
      flush($);
    }
    return result;
  });
};
