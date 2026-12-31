// The cases tern-kata's Codex follower (internal/data/codexagent, in Go) is held to as well, so the two cannot drift apart.
import { expect, test } from "bun:test";
import cases from "./testdata/follow_cases.json";
import { createFollower } from "./follow.ts";

for (const c of cases) {
  test(c.name, async () => {
    const delivered: string[] = [];
    const shows: Record<string, unknown> = c.show;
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
        const found = args[0] === "inbox" ? c.inbox : shows[args[1]];
        return { code: found === undefined ? 1 : 0, stdout: JSON.stringify(found ?? {}) };
      },
      deliver: (text) => delivered.push(text),
      now: () => 0,
      setTimer: () => 0,
      clearTimer: () => {},
    });
    follower.start();
    await Bun.sleep(40);
    follower.stop();
    expect(delivered).toEqual(c.delivered);
  });
}
