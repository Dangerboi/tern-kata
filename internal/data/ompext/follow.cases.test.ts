// The cases tern-kata's Codex follower (internal/data/codexagent, in Go) is held to as well, so the two cannot drift apart.
import { expect, test } from "bun:test";
import cases from "./testdata/follow_cases.json";
import { createFollower } from "./follow.ts";

for (const c of cases) {
  test(c.name, async () => {
    const delivered: string[] = [];
    const shows: Record<string, unknown> = c.show;
    // headFails head reads fail first; with headHangs none ever answers.
    let headFails = "headFails" in c ? (c.headFails as number) : 0;
    const hangs = "headHangs" in c;
    const follower = createFollower({
      ...c.config,
      spawn: () => ({
        lines: (async function* () {
          await Bun.sleep(5);
          for (const line of c.lines) yield JSON.stringify(line);
          await new Promise(() => {});
        })(),
        exited: new Promise<number>(() => {}),
        kill: () => {},
      }),
      run: async (args) => {
        // head is the newest event kata holds at the start, null when it does not say.
        const head = "head" in c ? c.head : 0;
        if (args[0] === "events" && hangs) return new Promise<never>(() => {});
        if (args[0] === "events" && headFails-- > 0) return { code: 1, stdout: "" };
        if (args[0] === "events") return { code: head === null ? 1 : 0, stdout: JSON.stringify({ reset_required: true, reset_after_id: head }) };
        const found = args[0] === "inbox" ? ("inboxFails" in c ? undefined : c.inbox) : shows[args[1]];
        return { code: found === undefined ? 1 : 0, stdout: JSON.stringify(found ?? {}) };
      },
      deliver: (text) => delivered.push(text),
      now: () => 0,
      // Where a read hangs, its time limit passes at once.
      setTimer: (fn) => (hangs ? setTimeout(fn, 5) : 0),
      clearTimer: (handle) => clearTimeout(handle as never),
    });
    follower.start();
    await Bun.sleep(40);
    follower.stop();
    expect(delivered).toEqual(c.delivered);
  });
}

test("a new stream's messages do not wait for a read begun on the one before", async () => {
  const delivered: string[] = [];
  const restarts: Array<() => void> = [];
  const write = (id: number) => ({
    event_id: id,
    type: "issue.metadata_updated",
    project_name: "app",
    issue_short_id: "me",
    actor: "ann",
    payload: { diff: { "notify.YW5uL2NvZGV4LXAx": { to: { from: "ann", message: `message ${id}` } } } },
  });
  let streams = 0;
  let reads = 0;
  const follower = createFollower({
    address: "ann/codex-p1",
    project: "app",
    ref: "app#me",
    spawn: () => {
      const id = ++streams;
      return {
        lines: (async function* () {
          await Bun.sleep(5);
          // The first stream ends after one write, the second goes on.
          yield JSON.stringify(write(id));
          if (id > 1) await new Promise(() => {});
        })(),
        exited: Promise.resolve(0),
        kill: () => {},
      };
    },
    run: async (args) => {
      if (args[0] === "events") return { code: 0, stdout: JSON.stringify({ reset_required: true, reset_after_id: 5 }) };
      // What the first stream reads never answers: the start's inbox read and the one its write is checked against.
      if (args[0] !== "inbox") return { code: 0, stdout: "{}" };
      if (++reads <= 2) return new Promise<never>(() => {});
      return { code: 0, stdout: JSON.stringify({ requests: [{ ref: "me", from: "ann", message: "message 2" }] }) };
    },
    deliver: (text) => delivered.push(text),
    now: () => 0,
    setTimer: (fn, ms) => (ms === 1000 ? restarts.push(fn) : 0),
    clearTimer: () => {},
  });
  follower.start();
  await Bun.sleep(20);
  for (const restart of restarts.splice(0)) restart();
  await Bun.sleep(20);
  follower.stop();
  expect(delivered.map((text) => text.split("\n\n")[1])).toEqual(["message 2"]);
});
