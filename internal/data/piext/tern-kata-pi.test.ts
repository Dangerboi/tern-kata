import { describe, expect, test } from "bun:test";
import { existsSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import ternKataPi, { adaptPi, startsWithPrompt, type PiApi } from "./tern-kata-pi.ts";

function fakePi(startsWithPrompt = false) {
  const handlers = new Map<string, Array<(event: unknown, ctx: { signal?: AbortSignal }) => void>>();
  const sent: string[] = [];
  const pi: PiApi = {
    on: (name, handler) => void handlers.set(name, [...(handlers.get(name) ?? []), handler]),
    sendMessage: (message, options) => {
      expect(options).toEqual({ triggerTurn: true, deliverAs: "steer" });
      sent.push(message.content);
    },
  };
  const extension = adaptPi(pi, startsWithPrompt);
  return {
    sent,
    send: (text: string) => void extension.sendUserMessage(text, { deliverAs: "aside" }),
    emit: (name: string, event: object = {}, signal?: AbortSignal) => handlers.get(name)?.forEach((handler) => handler(event, { signal })),
  };
}

const turn = (stopReason: string) => ({ message: { role: "assistant", stopReason } });

describe("delivery to pi", () => {
  test("messages handed over as a run settles start one run, not one each", () => {
    const pi = fakePi(true);
    pi.send("first");
    pi.emit("agent_settled");
    pi.send("second");
    expect(pi.sent).toEqual(["first"]);
  });

  test("an idle pi gets a message at once", () => {
    const pi = fakePi();
    pi.send("one");
    expect(pi.sent).toEqual(["one"]);
  });

  test("messages that arrive during a run wait for the end of a turn and go once", () => {
    const pi = fakePi();
    pi.emit("agent_start");
    pi.send("one");
    pi.send("two");
    expect(pi.sent).toEqual([]);
    pi.emit("turn_end", turn("toolUse"));
    pi.emit("turn_end", turn("stop"));
    pi.emit("agent_settled", { aborted: false });
    expect(pi.sent).toEqual(["one\n\n---\n\ntwo"]);
  });

  test("Escape neither drops a held message nor starts a turn with it; it goes at the next turn end", () => {
    const pi = fakePi();
    pi.emit("agent_start");
    pi.send("one");
    // Escape during a tool ends a turn that stopped to run it.
    pi.emit("turn_end", turn("toolUse"), AbortSignal.abort());
    pi.emit("turn_end", turn("aborted"));
    pi.emit("agent_settled", { aborted: true });
    expect(pi.sent).toEqual([]);
    pi.emit("agent_start");
    pi.emit("turn_end", turn("stop"));
    expect(pi.sent).toEqual(["one"]);
  });

  test("a new message after Escape takes the held one with it", () => {
    const pi = fakePi();
    pi.emit("agent_start");
    pi.send("one");
    pi.emit("agent_settled", { aborted: true });
    pi.send("two");
    expect(pi.sent).toEqual(["one\n\n---\n\ntwo"]);
  });

  test("a run that ends without another turn hands the message over when it has settled", () => {
    const pi = fakePi();
    pi.emit("agent_start");
    pi.send("one");
    pi.emit("turn_end", turn("error"));
    expect(pi.sent).toEqual([]);
    pi.emit("agent_settled", { aborted: false });
    expect(pi.sent).toEqual(["one"]);
  });

  test("a message does not start a turn before the task pi was started with", () => {
    const pi = fakePi(true);
    pi.send("one");
    expect(pi.sent).toEqual([]);
    pi.emit("agent_start");
    pi.emit("turn_end", turn("stop"));
    expect(pi.sent).toEqual(["one"]);
  });
});

test("pi loading the extension again, for a new session, expects no run for the prompt word still on its command line", () => {
  const argv = ["pi", "-e", "x.ts", "@/state/agent-prompts/prompt-a.md"];
  expect(startsWithPrompt(argv)).toBe(true);
  expect(startsWithPrompt(argv)).toBe(false);
});

test("a run's end is told once pi has settled, with the status its error message starts with", () => {
  const handlers = new Map<string, ((event: unknown, ctx: unknown) => void)[]>();
  const api = adaptPi(
    { on: (event, handler) => void handlers.set(event, [...(handlers.get(event) ?? []), handler]), sendMessage: () => {} },
    false,
  );
  const ends: unknown[] = [];
  api.on("agent_end", (event) => ends.push(event));
  const fire = (event: string, value: unknown) => handlers.get(event)?.forEach((h) => h(value, {}));
  const failed = { role: "assistant", stopReason: "error", errorMessage: '401 {"type":"authentication_error"}' };
  fire("agent_end", { messages: [failed] });
  expect(ends).toHaveLength(0);
  fire("agent_settled", {});
  expect((ends[0] as { messages: unknown[] }).messages.at(-1)).toEqual({ ...failed, errorStatus: 401 });
});

test("a turn says pi has its task, beside a prompt file that is still there", () => {
  const dir = mkdtempSync(join(tmpdir(), "tern-kata-pi-"));
  const before = process.env.TERN_KATA_PROMPT_FILE;
  try {
    for (const name of ["kept.md", "removed.md"]) {
      const prompt = join(dir, name);
      writeFileSync(prompt, "");
      process.env.TERN_KATA_PROMPT_FILE = prompt;
      const handlers: Array<() => void> = [];
      ternKataPi({ on: (event, handler) => void (event === "agent_start" && handlers.push(() => handler({}, {}))), sendMessage: () => {} });
      if (name === "removed.md") rmSync(prompt);
      for (const handler of handlers) handler();
      expect(existsSync(`${prompt}.sent`)).toBe(name === "kept.md");
    }
  } finally {
    if (before === undefined) delete process.env.TERN_KATA_PROMPT_FILE;
    else process.env.TERN_KATA_PROMPT_FILE = before;
    rmSync(dir, { recursive: true, force: true });
  }
});
