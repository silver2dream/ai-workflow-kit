import { describe, expect, it } from "vitest";
import catalog from "@/lib/checks.catalog.json";
import { blocking, blockedWords, CHECK_TITLES, checkSaid, checkTitle, FINDINGS, type Facts } from "@/lib/checks";
import type { Check } from "@/lib/api";

// The catalog is what the checks declare they can find
// (internal/doctor/catalog_test.go writes it): the page has words for each,
// and for nothing else.

/** A value for a fact, by its name: a list where the fact is one. */
function sample(name: string): unknown {
  switch (name) {
    case "tools":
    case "files":
    case "choices":
    case "lacks":
      return ["one", "two"];
    case "users":
      return ["implementer", "council"];
    case "issues":
      return [12, 13];
    case "escapes":
      return [{ cve: "CVE-2025-31133", what: "masked paths", needs: "1.2.8" }];
    case "logins":
      return [
        { backend: "claude-code", kind: "subscription", plan: "max", from: "", problem: "" },
        { backend: "codex", kind: "", plan: "", from: "", problem: "no login in ~/.codex/auth.json" },
      ];
    case "providers":
      return [{ name: "cheap", key_env: "CHEAP_KEY", users: ["judge"], error: "it refused the key (401)" }];
    case "count":
    case "unread":
    case "renamed":
    case "minutes":
    case "runs":
      return 3;
  }
  return `<${name}>`;
}

/** declaredOnly gives a finding its facts, and fails it when it reads one it does not declare. */
function declaredOnly(key: string, facts: string[]): Facts {
  const given: Facts = Object.fromEntries(facts.map((f) => [f, sample(f)]));
  return new Proxy(given, {
    get(target, prop) {
      if (typeof prop === "string" && !(prop in target)) throw new Error(`${key} reads the fact ${prop}, which it does not declare`);
      return Reflect.get(target, prop);
    },
  });
}

describe("the words of the checks", () => {
  it("has a title for every check, and none for a check there is not", () => {
    const checks = new Set(catalog.map((e) => e.check));
    for (const id of checks) expect(CHECK_TITLES[id], id).toBeTruthy();
    expect(Object.keys(CHECK_TITLES).filter((id) => !checks.has(id))).toEqual([]);
  });

  it("says every finding, with the facts it declares only, and none that is not", () => {
    const declared = new Set(catalog.map((e) => `${e.check}/${e.found}`));
    expect(Object.keys(FINDINGS).filter((k) => !declared.has(k))).toEqual([]);
    for (const e of catalog) {
      const key = `${e.check}/${e.found}`;
      const say = FINDINGS[key];
      expect(say, key).toBeTypeOf("function");
      for (const status of ["ok", "warning", "error"]) {
        const said = say(declaredOnly(key, e.facts), status);
        expect(said.text, key).toBeTruthy();
        // A sentence of the page, not the terminal's, with no fact left
        // unsaid; a list names things (paths, issues) as they are.
        for (const words of [said.text, said.note].filter((w) => w !== undefined)) {
          expect(words, key).toMatch(/[一-鿿]/);
        }
        for (const words of [said.text, said.note ?? "", ...(said.list ?? [])]) {
          expect(words, key).not.toMatch(/undefined|\[object Object\]|NaN/);
        }
      }
    }
  });

  it("offers to build the agent image where the agents run in containers, and not where they run here", () => {
    const image = { id: "agent-image", found: "not-built", facts: { image: "awkit-agent:34a588e063b0" }, message: "awkit-agent:34a588e063b0 is not built" };
    const inContainers = checkSaid({ ...image, status: "error" });
    expect(inContainers.fix).toEqual({ kind: "build-image" });
    expect(inContainers.text).toContain("awkit-agent:34a588e063b0");
    expect(inContainers.text).not.toMatch(/awkit image build|is not built/);
    expect(inContainers.note).toContain("isolation: host");
    expect(checkSaid({ ...image, status: "warning" }).fix).toBeUndefined();
  });

  it("lists the paths that have changes", () => {
    const said = checkSaid({ id: "git-status", found: "changes", facts: { files: ["docs/plan.md", "main.go"] }, status: "warning", message: "Working directory not clean." });
    expect(said.list).toEqual(["docs/plan.md", "main.go"]);
    expect(said.text).toContain("2 處");
  });

  it("names the roles that use a backend in the page's words", () => {
    const said = checkSaid({ id: "agy-cli", found: "missing", facts: { users: ["implementer", "council"], lacks: [] }, status: "error", message: "" });
    expect(said.text).toContain("執行者、議會用 agy");
  });

  it("shows what a tool said as it said it", () => {
    const said = checkSaid({ id: "agent-image", found: "no-docker", facts: { image: "x", error: "docker does not answer (is Docker Desktop running?)" }, status: "error", message: "" });
    expect(said.original).toBe("docker does not answer (is Docker Desktop running?)");
    expect(said.text).toContain("Docker Desktop");
  });

  it("names the backends whose logins are borrowed as their makers call them", () => {
    const said = checkSaid({
      id: "agent-logins",
      found: "missing",
      facts: {
        logins: [
          { backend: "claude-code", kind: "subscription", plan: "max", from: "", problem: "" },
          { backend: "codex", kind: "", plan: "", from: "", problem: "Codex is not signed in on this computer" },
          { backend: "agy", kind: "google", plan: "", from: "", problem: "" },
        ],
      },
      status: "warning",
      message: "",
    });
    expect(said.list).toEqual(["Claude Code：你的 max 訂閱", "Codex：沒有可以借的登入", "agy：agy 的 Google 登入（用到時由 agy 自己出示）"]);
    expect(said.text.startsWith("Codex 沒有可以借的登入")).toBe(true);
    expect(said.original).toBe("Codex is not signed in on this computer");
  });

  it("names a check by its title", () => {
    expect(checkTitle({ id: "agent-image", name: "Agent image" })).toBe("執行環境");
  });
});

describe("what keeps a run from starting", () => {
  const check = (id: string, status: string): Check => ({ id, found: "x", facts: {}, name: id, status, message: "" });

  it("is what fails, and changes in the working tree", () => {
    const checks = [check("agent-image", "error"), check("git-status", "warning"), check("container-runtime", "warning"), check("gh-cli", "ok")];
    expect(blocking(checks).map((c) => c.id)).toEqual(["agent-image", "git-status"]);
  });

  it("is counted in words that fit the count", () => {
    expect(blockedWords(1)).toBe("開工前還有 1 項要先處理，處理好才能開始。");
    expect(blockedWords(3)).toBe("開工前還有 3 項要先處理，處理好才能開始。");
    expect(blockedWords(1)).not.toContain("它們");
  });
});
