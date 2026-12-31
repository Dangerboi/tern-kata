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
    // heads are the newest event at each ask in turn, the last one for every later ask: a database restored meanwhile.
    const heads: unknown[] = "heads" in c ? [...(c.heads as number[])] : ["head" in c ? c.head : 0];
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
        if (args[0] === "events" && hangs) return new Promise<never>(() => {});
        if (args[0] === "events" && headFails-- > 0) return { code: 1, stdout: "" };
        if (args[0] === "events") {
          const head = heads.length > 1 ? heads.shift() : heads[0];
          return { code: head === null ? 1 : 0, stdout: JSON.stringify({ reset_required: true, reset_after_id: head }) };
        }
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

test("a new stream goes on from the last event handled, and nothing left of the old one is taken", async () => {
  const delivered: string[] = [];
  const restarts: Array<() => void> = [];
  const spawned: string[][] = [];
  const write = (id: number, message: string | null) => ({
    event_id: id,
    type: "issue.metadata_updated",
    project_name: "app",
    issue_short_id: "me",
    actor: "ann",
    payload: { diff: { "notify.YW5uL2NvZGV4LXAx": { to: message === null ? null : { from: "ann", message } } } },
  });
  // Event 3 is history, so it waits for a read that hangs; the three behind it are newer than the head of the start.
  const lines = [write(3, "history"), write(6, "withdrawn"), write(7, null), write(8, "new")];
  const inbox = JSON.stringify({ requests: [{ ref: "me", from: "ann", message: "new" }] });
  const late = Promise.withResolvers<{ code: number; stdout: string }>();
  let reads = 0;
  let head = 5;
  const follower = createFollower({
    address: "ann/codex-p1",
    project: "app",
    ref: "app#me",
    spawn: (args) => {
      spawned.push(args);
      return {
        lines: (async function* () {
          await Bun.sleep(5);
          for (const line of lines) yield JSON.stringify(line);
          if (spawned.length > 1) await new Promise(() => {});
        })(),
        exited: Promise.resolve(0),
        kill: () => {},
      };
    },
    run: async (args) => {
      if (args[0] === "events") return { code: 0, stdout: JSON.stringify({ reset_required: true, reset_after_id: head }) };
      if (args[0] !== "inbox") return { code: 0, stdout: "{}" };
      if (++reads === 1) return { code: 0, stdout: JSON.stringify({ requests: [] }) };
      return reads === 2 ? late.promise : { code: 0, stdout: inbox };
    },
    deliver: (text) => delivered.push(text),
    now: () => 0,
    setTimer: (fn, ms) => (ms === 1000 ? restarts.push(fn) : 0),
    clearTimer: () => {},
  });
  follower.start();
  await Bun.sleep(20);
  head = 8;
  for (const restart of restarts.splice(0)) restart();
  await Bun.sleep(20);
  late.resolve({ code: 0, stdout: JSON.stringify({ requests: [] }) });
  await Bun.sleep(20);
  follower.stop();
  expect(spawned[1]?.slice(-2)).toEqual(["--last-event-id", "2"]);
  expect(delivered.map((text) => text.split("\n\n")[1])).toEqual(["new"]);
});

test("a blocker that closes as the stream restarts is still told with what is left", async () => {
  const delivered: string[] = [];
  const restarts: Array<() => void> = [];
  const blocker = (ref: string) => ({
    type: "blocks",
    from: { qualified_id: ref, status: "open", title: ref },
    to: { qualified_id: "app#me", status: "open", title: "me" },
  });
  const shown = { code: 0, stdout: JSON.stringify({ links: [blocker("app#b1"), blocker("app#b2")] }) };
  const late = Promise.withResolvers<typeof shown>();
  let shows = 0;
  let streams = 0;
  const follower = createFollower({
    address: "ann/codex-p1",
    project: "app",
    ref: "app#me",
    spawn: () => {
      const first = ++streams === 1;
      return {
        lines: (async function* () {
          await Bun.sleep(5);
          if (!first) await new Promise(() => {});
          yield JSON.stringify({ event_id: 1, type: "issue.closed", project_name: "app", issue_short_id: "b1", actor: "ann", created_at: "2031-01-01T00:00:00Z", payload: {} });
        })(),
        exited: Promise.resolve(0),
        kill: () => {},
      };
    },
    run: async (args) => {
      if (args[0] !== "show") return { code: 1, stdout: "" };
      if (args[1] !== "app#me") return { code: 1, stdout: "" };
      // The read the close makes is still under way when the stream ends.
      return ++shows === 2 ? late.promise : shown;
    },
    deliver: (text) => delivered.push(text),
    now: () => 0,
    setTimer: (fn, ms) => (ms === 1000 ? restarts.push(fn) : 0),
    clearTimer: () => {},
  });
  follower.start();
  await Bun.sleep(20);
  for (const restart of restarts.splice(0)) restart();
  await Bun.sleep(5);
  late.resolve(shown);
  await Bun.sleep(20);
  follower.stop();
  expect(delivered).toEqual(["app#b1 closed. app#me may be unblocked. 1 other blocker is still open."]);
});
