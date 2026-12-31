// tern-kata's plugin for a Claude Code agent it started: delivers what omp's extension would deliver (follow.ts is that
// extension's own rules, written beside this file) and records in TERN_KATA_CLAUDE_STATE what the agent waits on, for the
// Pane. No hook here answers, blocks or decides anything: each passes its event on.

import type { EngineInterface, Register } from "claude-code";
import { createFollower, readConfig, type Follower, type Spawned } from "./follow.ts";

const RUN_TIMEOUT_MS = 30000;

/** What the Pane reads (claudeState in program_claude.go). A state file exists once the session has started. */
interface State {
  question?: string;
  /** The tool the permission or question is for. */
  tool?: string;
  error?: { status: number; message: string };
  /** Messages the session refused and this plugin still holds. */
  held?: number;
}

let follower: Follower | undefined;
let statePath: string | undefined;
const state: State = {};
const held: string[] = [];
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
  held.push(text);
  flush($);
}

function flush($: EngineInterface): void {
  submitting = submitting
    .then(async () => {
      while (held.length > 0) {
        if (!(await submit($, held[0]!))) break;
        held.shift();
      }
      await save($);
    })
    .catch(() => {});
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
  const config = readConfig(env);
  if (!config || follower) return;
  const cwd = await $.session.cwd();
  const startedAt = await $.clock.now();
  follower = createFollower({
    ...config,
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

function waitingFor($: EngineInterface, tool: string, input: unknown): void {
  state.tool = tool;
  state.question = asked(tool, input);
  void save($);
}

function answered($: EngineInterface): void {
  if (state.question === undefined) return;
  state.tool = state.question = undefined;
  void save($);
}

const STATUS: Record<string, number> = { rate_limit: 429, authentication_failed: 401, billing_error: 402 };

export const register: Register = (on) => {
  on("session.start", async ($, e, next) => {
    const result = await next(e);
    void start($).catch(() => {});
    return result;
  });
  on("session.end", async ($, e, next) => {
    follower?.stop();
    follower = undefined;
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
  on("classic.PostToolUse", ($, e, next) => {
    answered($);
    return next(e);
  });
  on("classic.PostToolUseFailure", ($, e, next) => {
    answered($);
    return next(e);
  });
  on("classic.StopFailure", ($, e, next) => {
    if (e.agent_id === undefined) {
      const kind = text(e.error);
      state.error = { status: STATUS[kind] ?? 0, message: (text(e.last_assistant_message) || text(e.error_details) || kind).trim() };
      void save($);
    }
    return next(e);
  });
  on("turn.start", ($, e, next) => {
    if (e.agentId === undefined && state.error !== undefined) {
      state.error = undefined;
      void save($);
    }
    return next(e);
  });
  // The end of a turn is where a refused message is tried again: the person has typed since, or it stays held.
  on("turn.complete", async ($, e, next) => {
    const result = await next(e);
    if (e.agentId === undefined) {
      answered($);
      flush($);
    }
    return result;
  });
};
