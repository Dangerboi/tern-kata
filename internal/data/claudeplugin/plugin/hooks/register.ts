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

/** What the Pane reads (claudeState in program_claude.go). A state file exists once the plugin has loaded. */
interface State {
  /** Every question and permission still open. */
  question?: string;
  /** What an Attention request says of the first: a permission is named by its tool alone. */
  ask?: string;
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
  status: "waiting" | "submitting" | "accepted";
}
// Every message no row of the conversation has carried yet, in the order it came: accepted is not the same as read. Only the
// functions below change it, and they leave the order as it is.
let messages: Message[] = [];
let turns = 0;
let startedAt = 0;
// One submit at a time keeps the messages in the order they came.
let submitting: Promise<void> = Promise.resolve();
let writing: Promise<void> = Promise.resolve();
// The session the agent is in and its transcript, which a restart resumes.
let session: { session: string; transcript: string } | undefined;
// Whether this process has said that a turn started, which tells a restart that the task reached Claude Code.
let reported = false;

// Writes a file beside the prompt file, unless the Pane has removed that: a late write must not bring its files back.
function write($: EngineInterface, suffix: string, text: string): Promise<void> {
  const path = statePath;
  if (path === undefined) return Promise.resolve();
  const prompt = path.replace(/\.claude$/, "");
  writing = writing
    .then(async () => {
      await $.fs.read(prompt);
      await $.fs.write(suffix === ".sent" ? prompt + suffix : path + suffix, text);
    })
    .catch(() => {});
  return writing;
}

function save($: EngineInterface): Promise<void> {
  state.held = messages.filter((m) => m.status !== "accepted").length || undefined;
  return write($, "", JSON.stringify(state));
}

// The session has a file of its own, written only when it changes: a process that ends before it hears of its session, or a
// failed write of the rest, leaves the record of the one before.
function saveSession($: EngineInterface): void {
  if (session) void write($, ".session", JSON.stringify(session));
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

// A refused message (the person stopped a turn and has not typed since) stays waiting until a later turn ends.
function deliver($: EngineInterface, text: string): void {
  messages.push({ text, submits: 0, status: "waiting" });
  flush($);
}

function flush($: EngineInterface): void {
  submitting = submitting
    .then(async () => {
      for (;;) {
        const message = messages.find((m) => m.status === "waiting");
        if (!message) break;
        // Its row can be appended before the call resolves, which takes it off the list.
        message.status = "submitting";
        if (!(await submit($, message.text))) {
          message.status = "waiting";
          break;
        }
        message.submits++;
        message.status = "accepted";
      }
      await save($);
    })
    .catch(() => {});
}

function seen(texts: string[]): void {
  // One waiting to go again has been submitted before, and this can be its row arriving late.
  messages = messages.filter((m) => (m.status === "waiting" && m.submits === 0) || !texts.some((t) => t.includes(m.text.trim())));
}

// Claude Code accepts a message sent during a final answer and can then drop it. One accepted when the turn ended that no row
// has carried, and no queued turn has followed, goes again.
function resendUnseen($: EngineInterface): void {
  const ended = messages.filter((m) => m.status === "accepted");
  if (ended.length === 0) return;
  const turn = turns;
  $.clock.after(UNSEEN_MS, () => {
    if (turn !== turns) return;
    for (const message of ended) {
      if (message.status !== "accepted") continue;
      if (message.submits < MAX_SUBMITS) message.status = "waiting";
      else messages = messages.filter((m) => m !== message);
    }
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
  saveSession($);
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

// A lead takes no message and runs no command while a call of its own holds its turn: the question form, or a wait for a
// subagent. The run counts no silence meanwhile. A lead's calls only; reports go out in the order they were made.
// They are kept by call id, true for the question form: the run treats a wait for the person apart from one for a subagent.
const holding = new Map<string, boolean>();
let holds = 0;
const HOLD_SAY_MS = 60_000;
let reports: Promise<unknown> = Promise.resolve();
// Background work that will wake a turn which has ended, as the last Stop named it, and whether that turn completed.
let background = false;
let completed = false;

function holdsTurn(tool: string, input: unknown): boolean {
  if (tool === "AskUserQuestion" || tool === "TaskOutput" || tool === "AgentOutput") return true;
  return (tool === "Agent" || tool === "Task") && (input as { run_in_background?: boolean } | null)?.run_in_background !== true;
}

function sayHolding($: EngineInterface): void {
  if (!crunch) return;
  const bin = crunch.bin;
  const args = holding.size === 0 ? ["--over"] : [...holding.values()].includes(true) ? ["--form"] : [];
  reports = reports.then(() => crunchLead($, bin, "waiting", args));
}

function hold($: EngineInterface, id: string, tool: string, input: unknown): void {
  if (!crunch || crunch.worker !== "" || holding.has(id) || !holdsTurn(tool, input)) return;
  const form = tool === "AskUserQuestion";
  const first = holding.size === 0;
  const news = first || (form && ![...holding.values()].includes(true));
  holding.set(id, form);
  if (news) sayHolding($);
  if (first) sayWhileHeld($, ++holds);
}

function release($: EngineInterface, id: string): void {
  const form = holding.get(id);
  if (!holding.delete(id)) return;
  if (holding.size === 0 || (form && ![...holding.values()].includes(true))) sayHolding($);
}

function releaseAll($: EngineInterface): void {
  if (holding.size === 0) return;
  holding.clear();
  sayHolding($);
}

// The run drops a wait it hears nothing of, so it is said again each minute the lead holds.
function sayWhileHeld($: EngineInterface, hold: number): void {
  $.clock.after(HOLD_SAY_MS, () => {
    if (holding.size === 0 || hold !== holds) return;
    sayHolding($);
    sayWhileHeld($, hold);
  });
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
      ? `The conversation was compacted. Before you start anything, see which agents of yours still run. Here is where the Crunch you lead stands:\n\n${state}`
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

// Every question and permission still open, with what the card shows and what an Attention request says of it.
// PermissionRequest names no call, so the text tells which one a call that goes on closes.
let open: Array<{ question: string; ask: string }> = [];
// The tool calls of the conversation that have no result yet, by id, and the ids that have already closed a question.
const calls = new Map<string, { tool: string; input: unknown }>();
const closed = new Set<string>();
// The questions closed by an event that named no call: that call's later events close no other one.
let unnamed: string[] = [];

function showOpen($: EngineInterface): void {
  state.question = open.length > 0 ? [...new Set(open.map((o) => o.question))].join("\n") : undefined;
  state.ask = open[0]?.ask;
  void save($);
}

function waitingFor($: EngineInterface, tool: string, input: unknown): void {
  const question = asked(tool, input);
  // A question may be announced twice; two calls may ask for the same permission.
  if (tool === "AskUserQuestion" && open.some((o) => o.question === question)) return;
  open.push({ question, ask: tool === "AskUserQuestion" ? question : `waiting for approval: ${tool}` });
  showOpen($);
}

// One call closes one question, however many events report it.
function answered($: EngineInterface, tool: string, input: unknown, call: unknown): void {
  const id = text(call);
  if (closed.has(id)) return;
  const question = asked(tool, input);
  const ran = id === "" ? -1 : unnamed.indexOf(question);
  if (ran >= 0) {
    unnamed.splice(ran, 1);
    closed.add(id);
    return;
  }
  const at = open.findIndex((o) => o.question === question);
  if (at < 0) return;
  if (id !== "") closed.add(id);
  else unnamed.push(question);
  open.splice(at, 1);
  showOpen($);
}

function forgetOpen($: EngineInterface): void {
  calls.clear();
  closed.clear();
  unnamed = [];
  if (open.length === 0) return;
  open = [];
  showOpen($);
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
    } else {
      forgetOpen($);
      releaseAll($);
    }
    return next(e);
  });
  // A row of the main conversation that is not the model's and carries a submitted text is that message arriving. A call's
  // result closes its question too, which is all that says a person denied it.
  on("session.append", ($, e, next) => {
    observe(e.agentId, { type: "message_end" });
    const content: Array<{ type: string; text?: unknown; id?: unknown; name?: unknown; input?: unknown; tool_use_id?: unknown }> =
      Array.isArray(e.message.content) ? e.message.content : [];
    for (const block of content) {
      if (block.type === "tool_use") calls.set(text(block.id), { tool: text(block.name), input: block.input });
      if (block.type !== "tool_result") continue;
      const id = text(block.tool_use_id);
      const call = calls.get(id);
      if (call) answered($, call.tool, call.input, id);
      calls.delete(id);
      release($, id);
      // A form opened by a PreToolUse that named no call is held under no id.
      // Only the lead's forms are held, so a subagent's lets none go.
      if (call?.tool === "AskUserQuestion" && e.agentId === undefined) release($, "");
    }
    if (messages.length > 0 && e.agentId === undefined && e.message.type !== "assistant") {
      seen(content.map((block) => (block.type === "text" ? text(block.text) : "")));
    }
    return next(e);
  });
  // A compaction holds a queued turn back for longer than UNSEEN_MS.
  on("classic.PreCompact", ($, e, next) => {
    turns++;
    return next(e);
  });
  on("classic.PreToolUse", { tool: "AskUserQuestion" }, ($, e, next) => {
    waitingFor($, "AskUserQuestion", e);
    // tool.run comes only once the form is answered.
    if (e.agent_id === undefined) hold($, text(e.tool_use_id), "AskUserQuestion", e);
    return next(e);
  });
  on("classic.PermissionRequest", ($, e, next) => {
    waitingFor($, e.tool_name, e.tool_input);
    return next(e);
  });
  on("classic.SessionStart", ($, e, next) => {
    session = { session: e.session_id, transcript: e.transcript_path };
    saveSession($);
    if (e.source === "compact") void compacted($).catch(() => {});
    return next(e);
  });
  // A call that runs has been allowed. AskUserQuestion's question is asked while it runs, so only its end closes it.
  on("tool.run", async ($, e, next) => {
    if (e.tool !== "AskUserQuestion") answered($, e.tool, e, e.tool_use_id);
    observe(e.agentId, { type: "tool_execution_start", toolCallId: e.tool_use_id });
    if (e.agentId === undefined) hold($, text(e.tool_use_id), e.tool, e);
    try {
      return await next(e);
    } finally {
      observe(e.agentId, { type: "tool_execution_end", toolCallId: e.tool_use_id });
      if (e.agentId === undefined) release($, text(e.tool_use_id));
      if (e.tool === "AskUserQuestion" && e.agentId === undefined) release($, "");
    }
  });
  on("classic.PermissionDenied", ($, e, next) => {
    answered($, e.tool_name, e.tool_input, e.tool_use_id);
    return next(e);
  });
  on("classic.PostToolUse", ($, e, next) => {
    answered($, e.tool_name, e.tool_input, e.tool_use_id);
    return next(e);
  });
  on("classic.PostToolUseFailure", ($, e, next) => {
    answered($, e.tool_name, e.tool_input, e.tool_use_id);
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
  on("classic.Stop", ($, e, next) => {
    // A monitor runs on for good, so it is not work the turn waits for.
    const tasks = (e as { background_tasks?: Array<{ type?: string }> }).background_tasks ?? [];
    background = tasks.some((t) => t.type !== "monitor");
    if (background && completed) observe(undefined, { type: "agent_end", awaitingAsyncWork: true });
    return next(e);
  });
  on("turn.start", ($, e, next) => {
    if (e.agentId === undefined) background = completed = false;
    if (e.agentId !== undefined && !subagents.has(e.agentId)) {
      const name = text(e.text).match(BRIEF_NAME)?.[1];
      if (name) subagents.set(e.agentId, name);
    }
    observe(e.agentId, { type: "turn_start" });
    if (e.agentId === undefined) {
      turns++;
      if (!reported && statePath !== undefined) {
        reported = true;
        void write($, ".sent", "");
      }
    }
    if (e.agentId === undefined && state.error !== undefined) {
      state.error = undefined;
      void save($);
    }
    return next(e);
  });
  // The end of a turn is where a refused message is tried again: the person has typed since, or it stays held.
  on("turn.complete", async ($, e, next) => {
    const result = await next(e);
    observe(e.agentId, { type: "agent_end", awaitingAsyncWork: e.agentId === undefined && background });
    if (e.agentId === undefined) {
      completed = true;
      releaseAll($);
      forgetOpen($);
      resendUnseen($);
      flush($);
    }
    return result;
  });
};
