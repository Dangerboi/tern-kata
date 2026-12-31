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
  const env: Record<string, string> = { KATA_INBOX_USER: ADDRESS, KATA_REF: "demo#ab12", TERN_KATA_CLAUDE_STATE: "/state/s1.json" };
  const inbox = JSON.stringify({ requests: [{ ref: "ab12", from: "dana", message: "hello" }] });
  const $ = {
    env: { get: async (name: string) => env[name] },
    fs: { write: async (_: string, text: string) => void (state = JSON.parse(text)) },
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

  await fire("classic.PermissionRequest", { tool_name: "Bash", tool_input: { command: "rm x" } });
  expect(state.question).toBe("Bash: rm x");
  await fire("classic.PostToolUse", {});
  expect(state.question).toBeUndefined();

  await fire("classic.StopFailure", { error: "rate_limit", last_assistant_message: "You've hit your limit" });
  expect(state.error).toEqual({ status: 429, message: "You've hit your limit" });
  await fire("turn.start", {});
  expect(state.error).toBeUndefined();
});
