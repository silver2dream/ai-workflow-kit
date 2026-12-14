import { describe, expect, it } from "vitest";
import type { ProviderSettings, Role, Roster } from "@/lib/settings";
import { answererName, voiceWords } from "@/lib/council";
import { cliName, followsMeeting, roleProvider, rosterProblems, switchMeeting, switchRole } from "./model";

const role = (id: string, set: Partial<Role> = {}): Role => ({
  id,
  title: id,
  model: "",
  effort: "",
  stance: "s",
  owns: [],
  decides: false,
  plans: false,
  ...set,
});

const roster = (set: Partial<Roster> = {}): Roster => ({
  language: "",
  model: "opus",
  effort: "high",
  limits: { topics: null, disputes: null, dispute_rounds: null, calls: null, parallel: null, timeout_seconds: null, writing_timeout_seconds: null },
  roles: [
    role("architect", { decides: true }),
    role("security", { provider: "codex", model: "gpt-5.5", effort: "ultra" }),
    role("business", { provider: "agy", model: "gemini-3-pro" }),
    role("analyst", { plans: true, provider: "cheap" }),
  ],
  ...set,
});

const provider = (set: Partial<ProviderSettings> = {}): ProviderSettings => ({
  name: "cheap",
  api: "openai",
  base_url: "https://api.example.com/v1",
  key_env: "EXAMPLE_KEY",
  model: "gpt-small",
  input_usd: null,
  output_usd: null,
  cached_usd: null,
  ...set,
});

describe("who answers for each role (council-role-providers)", () => {
  it("is the role's own provider, or the meeting's, by name", () => {
    const r = roster();
    expect(cliName("")).toBe("claude");
    expect(cliName(" codex ")).toBe("codex");
    expect(r.roles.map((x) => roleProvider(r, x))).toEqual(["claude", "codex", "agy", "cheap"]);
    expect(r.roles.map((x) => followsMeeting(r, x))).toEqual([true, false, false, false]);
    // A role that names the meeting's provider follows it.
    expect(followsMeeting(roster({ provider: "codex" }), role("x", { provider: "codex" }))).toBe(true);
    expect(roleProvider(roster({ provider: "agy" }), role("x"))).toBe("agy");
  });

  it("clears, when the meeting changes provider, what follows it; a role on its own keeps its voice", () => {
    const next = switchMeeting(roster(), "codex");
    expect(next.provider).toBe("codex");
    expect([next.model, next.effort]).toEqual(["", ""]);
    expect(next.roles[0]).toMatchObject({ model: "", effort: "" });
    expect(next.roles[1]).toMatchObject({ provider: "codex", model: "gpt-5.5", effort: "ultra" });
    expect(next.roles[2]).toMatchObject({ provider: "agy", model: "gemini-3-pro" });
  });

  it("clears, when a role changes provider, that role's model and effort", () => {
    expect(switchRole(role("x", { provider: "codex", model: "gpt-5.5", effort: "high" }), "agy")).toMatchObject({ provider: "agy", model: "", effort: "" });
    expect(switchRole(role("x", { provider: "codex", model: "gpt-5.5" }), "")).toMatchObject({ provider: "", model: "" });
  });

  it("holds each role on a provider of the configuration to it, as the server does", () => {
    // There, with a model: nothing to say.
    expect(rosterProblems(roster(), [provider()]).count).toBe(0);
    // Not there.
    let p = rosterProblems(roster(), [provider({ name: "other" })]);
    expect(p.roles[3].provider).toContain("「cheap」不在專案設定的其他廠商裡");
    // There with no model, and the role names none.
    p = rosterProblems(roster(), [provider({ model: "" })]);
    expect(p.roles[3].model).toContain("「cheap」在專案設定裡沒有設預設模型");
    expect(rosterProblems(roster({ roles: [role("a", { decides: true }), role("b", { plans: true, provider: "cheap", model: "gpt-big" })] }), [provider({ model: "" })]).count).toBe(0);
    // On the meeting's provider, what is missing of it is said of the meeting, and a role takes the meeting's model.
    const onCheap = roster({ provider: "cheap", model: "gpt-mid", roles: [role("a", { decides: true, provider: "cheap" }), role("b", { plans: true })] });
    expect(rosterProblems(onCheap, [provider({ model: "" })]).count).toBe(0);
    p = rosterProblems({ ...onCheap, model: "" }, [provider({ model: "" })]);
    expect(p.meeting?.join(" ")).toContain("沒有設預設模型");
    p = rosterProblems(onCheap, [provider({ name: "other" })]);
    expect(p.meeting?.join(" ")).toContain("不在專案設定");
    expect(p.roles[0]?.provider).toBeUndefined();
    // An agent CLI is this computer's: nothing of the configuration's to say.
    expect(rosterProblems(roster({ roles: [role("a", { decides: true, provider: "codex" }), role("b", { plans: true, provider: "agy" })] }), []).count).toBe(0);
  });

  it("says on the meeting page who answers for a role and on what", () => {
    expect(answererName(undefined)).toBe("Claude CLI");
    expect(answererName("codex")).toBe("Codex");
    expect(answererName("cheap")).toBe("cheap");
    expect(voiceWords({ provider: "claude", model: "opus", effort: "high" })).toBe("Claude CLI · opus · 想多深 high");
    expect(voiceWords({ provider: "codex" })).toBe("Codex · 它自己的預設模型");
    expect(voiceWords({ provider: "agy", model: "gemini-3-pro" })).toBe("agy（Gemini） · gemini-3-pro");
  });
});
