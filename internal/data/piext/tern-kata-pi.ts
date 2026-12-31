// tern-kata's extension for pi: tern-kata's omp extension (../ompext/tern-kata.ts) with what pi lacks filled in. pi runs on
// Node, so kata is started through child_process. pi has no `aside` delivery and drops what it has queued when a person
// presses Escape, so a message that arrives during a run is held here and handed over between two turns, after the running
// tools are done.

import { execFile, spawn } from "node:child_process";
import { existsSync, writeFileSync } from "node:fs";
import { createInterface } from "node:readline";

import { asRecord, READ_LIMIT_MS } from "../ompext/follow.ts";
import { createExtension, PROMPT_FILE_ENV, promptFileFromArgv, type ExtensionApi, type KataIo } from "../ompext/tern-kata.ts";

/** The custom message type of a delivery; pi shows it under this name and hands it to the model as the user's. */
export const MESSAGE_TYPE = "tern-kata";

/** AgentSentSuffix in agent_rerun.go. */
const SENT_SUFFIX = ".sent";

type Handler = (event: unknown, ctx: PiContext) => void;

interface PiContext {
  /** Aborted once a person has pressed Escape in the current run. */
  signal?: AbortSignal;
}

export interface PiApi {
  on(event: string, handler: Handler): void;
  sendMessage(message: { customType: string; content: string; display: boolean }, options: { triggerTurn: boolean; deliverAs: "steer" }): void;
  events?: ExtensionApi["events"];
}

export const nodeKataIo: KataIo = {
  spawn(args, cwd) {
    const child = spawn("kata", args, { cwd, stdio: ["ignore", "pipe", "ignore"] });
    const exited = Promise.withResolvers<number>();
    child.on("error", () => exited.resolve(1));
    child.on("close", (code) => exited.resolve(code ?? 1));
    return { lines: createInterface({ input: child.stdout }), exited: exited.promise, kill: () => void child.kill() };
  },
  run(args, cwd) {
    return this.exec(["kata", ...args], cwd, READ_LIMIT_MS);
  },
  exec(argv, cwd, timeout) {
    const done = Promise.withResolvers<{ code: number; stdout: string; stderr: string }>();
    execFile(argv[0], argv.slice(1), { cwd, timeout, killSignal: "SIGKILL", maxBuffer: 1 << 26 }, (error, stdout, stderr) => {
      const code = error === null ? 0 : typeof error.code === "number" ? error.code : 1;
      done.resolve({ code, stdout, stderr });
    });
    return done.promise;
  },
};

/** The `agent_end` with the status of a failed last answer filled in from the start of its error message. */
function withStatus(event: unknown): unknown {
  const messages = asRecord(event)?.messages;
  if (!Array.isArray(messages)) return event;
  const last = asRecord(messages.findLast((m) => asRecord(m)?.role === "assistant"));
  const status = typeof last?.errorMessage === "string" ? /^(\d{3})\b/.exec(last.errorMessage)?.[1] : undefined;
  if (last?.stopReason !== "error" || last.errorStatus !== undefined || !status) return event;
  return { ...asRecord(event), messages: [...messages, { ...last, errorStatus: Number(status) }] };
}

/**
 * pi as tern-kata.ts wants it. A message goes to an idle pi at once and starts a turn. During a run it waits for the end of a
 * turn, where pi reads its queue right away; a run a person aborted keeps it for the end of the next turn.
 */
export function adaptPi(pi: PiApi, startsWithPrompt: boolean): ExtensionApi {
  const held: string[] = [];
  // A pi that was started with a task is about to run: a turn started for a message now would make pi refuse the task.
  let running = startsWithPrompt;

  function flush(): void {
    if (held.length === 0) return;
    const content = held.splice(0).join("\n\n---\n\n");
    pi.sendMessage({ customType: MESSAGE_TYPE, content, display: true }, { triggerTurn: true, deliverAs: "steer" });
  }

  // pi ends a run again for each try it makes by itself and says `agent_settled` once it has given up or is done, which is the
  // end omp's `agent_end` means. An error that ends a run names its HTTP status only at the start of its message.
  const ends: Handler[] = [];
  let ended: unknown;
  pi.on("agent_end", (event) => {
    ended = event;
  });
  pi.on("agent_start", () => {
    running = true;
  });
  pi.on("turn_end", (event, ctx) => {
    // A turn whose tools Escape ended still says it stopped to run them; only the signal tells.
    const stop = asRecord(asRecord(event)?.message)?.stopReason;
    if (!ctx.signal?.aborted && stop !== "aborted" && stop !== "error") flush();
  });
  pi.on("agent_settled", (event, ctx) => {
    running = false;
    const end = ended;
    ended = undefined;
    if (end !== undefined) for (const handler of ends) handler(withStatus(end), ctx);
    if (asRecord(event)?.aborted === true || held.length === 0) return;
    // The messages start a run; until pi says so, another must not start a second one.
    running = true;
    flush();
  });

  return {
    asksInChat: true,
    on: (event, handler) => {
      if (event === "agent_end") ends.push(handler);
      else pi.on(event, handler);
    },
    events: pi.events,
    sendUserMessage(text) {
      held.push(text);
      if (running) return;
      running = true;
      flush();
    },
  };
}

// Set once the extension has loaded in this process. pi may load it again for a new or resumed session, where the @prompt
// word of the command line starts no run.
const LOADED = Symbol.for("tern-kata.pi.loaded");

/** Whether this load of the extension is followed by the run of the command line's prompt. */
export function startsWithPrompt(argv: string[]): boolean {
  const loaded = globalThis as { [LOADED]?: true };
  const first = !loaded[LOADED];
  loaded[LOADED] = true;
  return first && promptFileFromArgv(argv) !== undefined;
}

export default function ternKataPi(pi: PiApi): void {
  const prompt = promptFileFromArgv(process.argv) ?? process.env[PROMPT_FILE_ENV];
  createExtension(process.env, nodeKataIo)(adaptPi(pi, startsWithPrompt(process.argv)));
  // A turn says pi has its task, so that a restart does not send it again. Not beside a removed prompt file.
  pi.on("agent_start", () => {
    if (!prompt || !existsSync(prompt)) return;
    try {
      writeFileSync(prompt + SENT_SUFFIX, "");
    } catch {
      // a restart then goes by the session file
    }
  });
  // tern-kata.ts names the session to `kata close` as omp's; this one is pi's.
  pi.on("session_start", () => {
    if (process.env.KATA_TRANSCRIPT_AGENT !== undefined) process.env.KATA_TRANSCRIPT_AGENT = "pi";
  });
}
