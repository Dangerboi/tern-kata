// tern-kata's omp extension: delivers kata notification slots written for this
// agent (from tern-kata's Attention Page) to the running omp session as user messages,
// tells the agent when an Issue that blocks its own closes and, when the Pane opted in, when a person comments on its Issue,
// names the session to `kata close` so a close carries a transcript reference, and, in a Crunch's lead, reports provider
// errors to `crunch-lead` and tells the lead the Crunch's state again after a compaction.

import { existsSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { asRecord, createActivity, createFollower, READ_LIMIT_MS, optionalText, readConfig, type Config, type Follower, type Spawned } from "./follow.ts";

export { ACTIVITY_MS, createActivity } from "./follow.ts";
export type { Spawned };

interface ExtensionContext {
  cwd?: string;
  agent?: { kind?: string };
  sessionManager?: { getSessionId?(): string; getSessionFile?(): string | undefined };
  setTimeout?(fn: () => void, ms: number): unknown;
  clearTimer?(handle: unknown): void;
}

/** The omp events after which the session's id may be another one; omp re-reads process.env for its shells after them. */
const SESSION_EVENTS = ["session_start", "session_switch", "session_branch"] as const;

export interface ExtensionApi {
  on(
    event: (typeof SESSION_EVENTS)[number] | (typeof WORKER_EVENTS)[number] | "agent_start" | "agent_end" | "session_compact" | "session_shutdown",
    handler: (event: unknown, ctx: ExtensionContext) => void,
  ): void;
  sendUserMessage(text: string, options: { deliverAs: "aside" }): Promise<unknown> | void;
  /** omp's extension event bus, where the parent session hears its subagents' events; older omps have none. */
  events?: { on(channel: string, handler: (data: unknown) => void): unknown };
  logger?: { warn(message: string, context?: Record<string, unknown>): void };
  /** The agent has no question tool, so a Crunch's lead asks in its chat: pi's. */
  asksInChat?: boolean;
}

/** kata's rule for the session id of an agent other than claude and codex (its internal/transcript). */
const TRANSCRIPT_ID = /^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/;

/**
 * The environment variable Go sets (CloseTranscriptEnv in this folder's ompext.go) when kata's config leaves the transcript choice
 * open and the agent's kata CLI predates KATA_CLOSE_TRANSCRIPT_ENABLED=auto (value `on`). A newer CLI gets `auto` from Go, which
 * also sets this variable to `auto` to mark that switch as its own; this extension acts on `on` only and leaves the switch alone.
 */
export const CLOSE_TRANSCRIPT_ENV = "TERN_KATA_CLOSE_TRANSCRIPT";

/** The environments whose KATA_CLOSE_TRANSCRIPT_ENABLED this extension set, so it never removes one a person set. */
const switchSet = new WeakSet<Record<string, string | undefined>>();

/**
 * Names the main session to `kata close`, which reads KATA_TRANSCRIPT_AGENT and KATA_TRANSCRIPT_SESSION_ID when
 * [close.transcript] is enabled in kata's config, or KATA_CLOSE_TRANSCRIPT_ENABLED=auto (which Go sets for a kata CLI that reads
 * it, and which this function never touches). With TERN_KATA_CLOSE_TRANSCRIPT=on, for a kata CLI older than that, it sets KATA_CLOSE_TRANSCRIPT_ENABLED=true
 * with the names (kata warns on every close when the switch is on and no session is named), unless a non-blank value is already
 * there (kata reads a blank one as unset).
 * A session id kata would refuse unsets the names and the switch it set, so a close never cites the session before a switch.
 */
export function exportTranscriptSession(env: Record<string, string | undefined>, ctx: ExtensionContext): void {
  let id = "";
  try {
    id = ctx.sessionManager?.getSessionId?.() ?? "";
  } catch {
  }
  if (TRANSCRIPT_ID.test(id)) {
    env.KATA_TRANSCRIPT_AGENT = "omp";
    env.KATA_TRANSCRIPT_SESSION_ID = id;
    if (env[CLOSE_TRANSCRIPT_ENV] === "on" && ((env.KATA_CLOSE_TRANSCRIPT_ENABLED ?? "").trim() === "" || switchSet.has(env))) {
      env.KATA_CLOSE_TRANSCRIPT_ENABLED = "true";
      switchSet.add(env);
    }
  } else {
    delete env.KATA_TRANSCRIPT_AGENT;
    delete env.KATA_TRANSCRIPT_SESSION_ID;
    if (switchSet.delete(env)) delete env.KATA_CLOSE_TRANSCRIPT_ENABLED;
  }
}

/** The suffix of the file beside an agent's prompt file that holds its session file's path; the Pane reads it (data.AgentSessionSuffix). */
export const SESSION_PATH_SUFFIX = ".session";

/** The prompt file the wrapper names when the command line has none (ompext.PromptFileEnv): a chat Tern reopened. */
export const PROMPT_FILE_ENV = "TERN_KATA_PROMPT_FILE";

/**
 * The prompt file named as the last whole `@<path>` word: `agent-prompts/prompt-<random>.md` or
 * `agent-prompts/prompt-<starter>-<random>.md`, either slash. The same rule as the Pane's (internal/model promptTails) and the
 * plugin's (promptfile.luau); `<prompt>.md.token` beside it is another file.
 */
export function promptFileFromArgv(argv: readonly string[]): string | undefined {
  for (let i = argv.length - 1; i >= 0; i--) {
    const arg = argv[i];
    if (arg.startsWith("@") && /(^|[\\/])agent-prompts[\\/]prompt-[\w-]+\.md$/.test(arg)) return arg.slice(1);
  }
  return undefined;
}

/**
 * Writes the main session's file path beside the agent's prompt file, so the Pane can read the session without
 * knowing omp's session folder. The write is atomic (a temporary file renamed over the old one); a session with no
 * file yet, a path equal to `written` (the one the last call wrote), or a write that fails, leaves the previous file
 * alone. Returns the path the file holds after a write, else undefined.
 */
export function writeSessionPath(promptFile: string | undefined, ctx: ExtensionContext, written?: string): string | undefined {
  if (!promptFile) return undefined;
  let session: string | undefined;
  try {
    session = ctx.sessionManager?.getSessionFile?.();
  } catch {
    return undefined;
  }
  // The Pane removes the prompt file first: a session that outlives it must not bring its files back.
  if (!session || session === written || !existsSync(promptFile)) return undefined;
  const target = promptFile + SESSION_PATH_SUFFIX;
  const temp = `${target}.${process.pid}.tmp`;
  try {
    writeFileSync(temp, session + "\n");
    renameSync(temp, target);
    return session;
  } catch {
    try {
      rmSync(temp, { force: true });
    } catch {
      // the Pane shows the agent without session facts
    }
    return undefined;
  }
}

export interface KataIo {
  spawn(args: string[], cwd: string | undefined): Spawned;
  run(args: string[], cwd: string | undefined): Promise<{ code: number; stdout: string }>;
  /** Runs a one-shot program that is not kata; argv[0] is the program. Rejects when it is not done in timeoutMs. */
  exec(argv: string[], cwd: string | undefined, timeoutMs: number): Promise<{ code: number; stdout: string; stderr?: string }>;
}

async function* readLines(stream: ReadableStream<Uint8Array>): AsyncGenerator<string> {
  const reader = stream.getReader();
  const decoder = new TextDecoder();
  let buffered = "";
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    buffered += decoder.decode(value, { stream: true });
    let nl = buffered.indexOf("\n");
    while (nl >= 0) {
      const line = buffered.slice(0, nl);
      buffered = buffered.slice(nl + 1);
      if (line !== "") yield line;
      nl = buffered.indexOf("\n");
    }
  }
  if (buffered !== "") yield buffered;
}

const spawnKata = (args: string[], cwd: string | undefined) =>
  Bun.spawn(["kata", ...args], { cwd, stdout: "pipe", stderr: "ignore", env: process.env });

export const bunKataIo: KataIo = {
  spawn(args, cwd) {
    const proc = spawnKata(args, cwd);
    return { lines: readLines(proc.stdout), exited: proc.exited, kill: () => proc.kill() };
  },
  run(args, cwd) {
    return this.exec(["kata", ...args], cwd, READ_LIMIT_MS);
  },
  async exec(argv, cwd, timeoutMs) {
    const proc = Bun.spawn(argv, { cwd, stdout: "pipe", stderr: "pipe", env: process.env });
    const late = Promise.withResolvers<never>();
    const timer = setTimeout(() => {
      proc.kill("SIGKILL");
      late.reject(new Error(`not done after ${timeoutMs / 1000} s`));
    }, timeoutMs);
    try {
      // The race also ends the wait for a pipe that something the program started still holds open after the kill.
      const done = Promise.all([new Response(proc.stdout).text(), new Response(proc.stderr).text(), proc.exited]);
      const [stdout, stderr, code] = await Promise.race([done, late.promise]);
      return { code, stdout, stderr };
    } finally {
      clearTimeout(timer);
    }
  },
};

/** Where omp's parent session hears a subagent's session events, as `{ id, event }`. */
export const SUBAGENT_EVENT_CHANNEL = "task:subagent:event";

/** The longest provider error message passed to `crunch-lead`. */
const MAX_ERROR_CHARS = 2000;
const CRUNCH_TIMEOUT_MS = 30_000;
/** How often a report of a provider error is tried: nothing tells of the error again, and a lost one leaves the run going. */
const REPORT_TRIES = 3;

/**
 * The provider error that ended a run, from an `agent_end`; undefined for any other end. An end with `willContinue` is one
 * omp goes on from (a retry, a fallback model, background work), and an aborted turn is not an error.
 */
export function providerError(event: unknown): { status: number; message: string } | undefined {
  const end = asRecord(event);
  if (!end || end.willContinue === true || !Array.isArray(end.messages)) return undefined;
  const last = asRecord(end.messages.findLast((m) => asRecord(m)?.role === "assistant"));
  if (last?.stopReason !== "error") return undefined;
  let message = typeof last.errorMessage === "string" ? last.errorMessage.slice(0, MAX_ERROR_CHARS) : "";
  // The cut must not leave half of a surrogate pair.
  if (/[\uD800-\uDBFF]$/.test(message)) message = message.slice(0, -1);
  return { status: typeof last.errorStatus === "number" ? last.errorStatus : 0, message };
}

function deliver(pi: ExtensionApi, text: string): void {
  try {
    Promise.resolve(pi.sendUserMessage(text, { deliverAs: "aside" })).catch(() => {});
  } catch {
    // delivery is best effort
  }
}

/** The events of its own session that a Crunch's full agent reports its activity from. */
const WORKER_EVENTS = [
  "turn_start",
  "turn_end",
  "message_start",
  "message_update",
  "message_end",
  "tool_execution_start",
  "tool_execution_update",
  "tool_execution_end",
] as const;

/**
 * What a Crunch's lead does about omp's events, and, with `worker` (its name in the run), what the agent a run started for an
 * Issue does: that one reports its own provider errors and activity and those of its subagents under its name, and reads no
 * state. `bin` is this tern-kata (TERN_KATA_BIN). Only the main session calls it.
 */
function createLead(pi: ExtensionApi, io: KataIo, bin: string, worker = "") {
  let cwd: string | undefined;
  // Moves on when the conversation is replaced or ends, so a state read for the one before is not sent into the next.
  let conversation = 0;
  let unsubscribe: unknown;
  // Whose error was reported since its turn started: "" for the lead, else a subagent's id.
  const reported = new Set<string>();
  let context: ExtensionContext | undefined;
  const activity = createActivity(
    (name, running) => void crunchLead("activity", running ? ["--agent", name, "--running"] : ["--agent", name]),
    () => context,
  );

  async function crunchLead(command: string, args: string[] = []): Promise<string | undefined> {
    let failure: string;
    try {
      const result = await io.exec([bin, "crunch-lead", command, ...args], cwd, CRUNCH_TIMEOUT_MS);
      if (result.code === 0) return result.stdout;
      failure = `exit ${result.code}: ${(result.stderr ?? "").trim()}`;
    } catch (error) {
      failure = String(error);
    }
    pi.logger?.warn(`tern-kata: crunch-lead ${command} failed`, { error: failure });
    return undefined;
  }

  function ended(agent: string, event: unknown): void {
    const failed = providerError(event);
    if (!failed || reported.has(agent)) return;
    reported.add(agent);
    const args = ["--status", String(failed.status), "--message", failed.message];
    const who = worker && agent ? `${worker}.${agent}` : agent || worker;
    if (who !== "") args.push("--agent", who);
    void report(args);
  }

  async function report(args: string[]): Promise<void> {
    for (let tried = 0; tried < REPORT_TRIES; tried++) {
      if ((await crunchLead("provider-error", args)) !== undefined) return;
    }
  }

  // A lead that asks in its chat has asked once its turn ends normally: an end that stopped, was aborted or failed is not one.
  function turnOver(event: unknown): void {
    const end = asRecord(event);
    if (!end || end.willContinue === true || !Array.isArray(end.messages)) return;
    const last = asRecord(end.messages.findLast((m) => asRecord(m)?.role === "assistant"));
    void crunchLead("turn-over", last?.stopReason === "stop" ? [] : ["--cut"]);
  }

  function onSubagent(data: unknown): void {
    const payload = asRecord(data);
    const id = payload?.id;
    if (typeof id !== "string" || id === "") return;
    if (asRecord(payload?.event)?.type === "agent_start") reported.delete(id);
    else if (asRecord(payload?.event)?.type === "agent_end") ended(id, payload?.event);
    // The run's subagents carry the names `start` gave them; the others are not looked at for progress.
    if (worker) activity.observe(`${worker}.${id}`, payload?.event);
    else if (/^crunch-/i.test(id)) activity.observe(id, payload?.event);
  }

  return {
    /** Who leads the run now, as a worker's report of activity answers; undefined when it cannot be read. */
    async coordinator(): Promise<string | undefined> {
      return (await crunchLead("activity", ["--agent", worker]))?.trim() || undefined;
    },
    /** The main session started, or its conversation was replaced. */
    session(c: ExtensionContext): void {
      cwd = c.cwd;
      context = c;
      conversation++;
      reported.clear();
      // Subscribed here and not at load: a subagent loads the extension too, and must not report a second time.
      unsubscribe ??= pi.events?.on(SUBAGENT_EVENT_CHANNEL, onSubagent);
    },
    turnStarted(): void {
      reported.delete("");
    },
    turnEnded(event: unknown, c: ExtensionContext): void {
      cwd = c.cwd;
      ended("", event);
      if (worker) activity.observe(worker, { ...asRecord(event), type: "agent_end" });
      else if (pi.asksInChat) turnOver(event);
    },
    /** A worker's own session did something. */
    observed(type: string, event: unknown, c: ExtensionContext): void {
      cwd = c.cwd;
      context = c;
      activity.observe(worker, { ...asRecord(event), type });
    },
    async compacted(c: ExtensionContext): Promise<void> {
      cwd = c.cwd;
      const before = conversation;
      const state = (await crunchLead("state"))?.trim();
      if (before !== conversation) return;
      deliver(
        pi,
        state
          ? `The conversation was compacted. Before you start anything, see which agents of yours still run. Here is where the Crunch you lead stands:\n\n${state}`
          : "The conversation was compacted and the Crunch's state could not be read: run `tern-kata crunch-lead state` yourself.",
      );
    },
    shutdown(): void {
      conversation++;
      if (typeof unsubscribe === "function") unsubscribe();
      unsubscribe = undefined;
      activity.stop();
    },
  };
}

export function createExtension(
  env: Record<string, string | undefined>,
  io: KataIo,
  argv: readonly string[] = process.argv,
): (pi: ExtensionApi) => void {
  return (pi) => {
    const config = readConfig(env);
    const bin = (env.TERN_KATA_BIN ?? "").trim();
    const lead = (env.TERN_KATA_CRUNCH ?? "").trim() !== "" && bin !== "" ? createLead(pi, io, bin) : undefined;
    // `<run uid>:<name>`, set for the agent a run with full agents started on an Issue.
    const workerName = (env.TERN_KATA_CRUNCH_WORKER ?? "").split(":")[1]?.trim() ?? "";
    const worker = !lead && workerName !== "" && bin !== "" ? createLead(pi, io, bin, workerName) : undefined;
    const crunch = lead ?? worker;
    // A reopened agent's command line has lost its @<prompt> word; the wrapper names the file instead (ompext.PromptFileEnv).
    const promptFile = promptFileFromArgv(argv) ?? optionalText(env[PROMPT_FILE_ENV]);
    let ctx: ExtensionContext = {};
    let follower: Follower | undefined;

    function build(c: Config): Follower {
      return createFollower({
        ...c,
        currentCoordinator: worker ? () => worker.coordinator() : undefined,
        spawn: (args) => io.spawn(args, ctx.cwd),
        run: (args) => io.run(args, ctx.cwd),
        now: () => Date.now(),
        deliver: (text) => deliver(pi, text),
        setTimer: (fn, ms) => {
          const guarded = () => {
            try {
              fn();
            } catch {
              // a timer must never throw into omp
            }
          };
          return ctx.setTimeout ? ctx.setTimeout(guarded, ms) : setTimeout(guarded, ms);
        },
        clearTimer: (handle) => {
          if (ctx.clearTimer) ctx.clearTimer(handle);
          else clearTimeout(handle as never);
        },
      });
    }

    // omp's `/move` renames the session file without a session event, so each turn's start re-reads the path too.
    let writtenSession: string | undefined;
    const writeSession = (c: ExtensionContext) => {
      writtenSession = writeSessionPath(promptFile, c, writtenSession) ?? writtenSession;
    };
    for (const name of SESSION_EVENTS) {
      pi.on(name, (_event, c) => {
        // An in-process subagent shares process.env with its parent, whose commands must keep naming the parent.
        if (c.agent?.kind === "sub") return;
        exportTranscriptSession(env, c);
        writeSession(c);
        crunch?.session(c);
        if (name !== "session_start" || !config) return;
        ctx = c;
        follower ??= build(config);
        follower.start();
      });
    }
    pi.on("agent_start", (_event, c) => {
      if (c.agent?.kind === "sub") return;
      writeSession(c);
      crunch?.turnStarted();
    });
    pi.on("session_shutdown", () => {
      follower?.stop();
      crunch?.shutdown();
    });
    if (crunch) {
      pi.on("agent_end", (event, c) => {
        if (c.agent?.kind !== "sub") crunch.turnEnded(event, c);
      });
    }
    if (lead) {
      pi.on("session_compact", (_event, c) => {
        if (c.agent?.kind !== "sub") void lead.compacted(c);
      });
    }
    if (worker) {
      for (const type of WORKER_EVENTS) {
        pi.on(type, (event, c) => {
          if (c.agent?.kind !== "sub") worker.observed(type, event, c);
        });
      }
    }
  };
}

export default function ternKata(pi: ExtensionApi): void {
  createExtension(process.env, bunKataIo)(pi);
}
