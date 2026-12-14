import { describe, expect, it } from "vitest";
import type { RoleTemplate } from "@/lib/settings";
import type { DraftRole, DraftRoster } from "./model";
import { sendable } from "./model";
import { inRoster, roleFromTemplate, roleWords, templateGroups } from "./roles";

const template = (id: string, owns: string[] = [`docs/${id}/`], title = id): RoleTemplate => ({ id, title, stance: `You answer for ${id}.`, owns, from: "library" });

const role = (id: string, owns: string[], set: Partial<DraftRole> = {}): DraftRole => ({
  key: `k-${id}`,
  id,
  title: id,
  model: "",
  effort: "",
  stance: "x",
  owns,
  decides: false,
  plans: false,
  ...set,
});

const roster = (...roles: DraftRole[]): DraftRoster => ({
  language: "",
  model: "",
  effort: "",
  limits: { topics: null, disputes: null, dispute_rounds: null, calls: null, parallel: null, timeout_seconds: null, writing_timeout_seconds: null },
  roles,
});

describe("the role library", () => {
  it("adds a template as a role written out, deciding and planning nothing", () => {
    const r = roster(role("architect", ["docs/engineering/"], { plans: true }), role("product-owner", ["docs/product/"], { decides: true }));
    const added = roleFromTemplate(r, template("backend", ["docs/backend/"], "Backend Engineer"));
    expect(added).toMatchObject({ id: "backend", title: "Backend Engineer", stance: "You answer for backend.", owns: ["docs/backend/"], decides: false, plans: false, model: "", effort: "" });
    expect(added.dropped).toBeUndefined();
    expect(added.key).not.toBe("");
  });

  it("leaves out what another role owns already, in any case, and says so", () => {
    const r = roster(role("architect", ["backend/docs/", "Docs/UI/"]));
    const added = roleFromTemplate(r, template("ui-designer", ["docs/ui/", "backend/docs/", "docs/ui/flows.md"]));
    expect(added.owns).toEqual(["docs/ui/flows.md"]);
    expect(added.dropped).toEqual(["docs/ui/", "backend/docs/"]);
    // What is sent has no note of it.
    expect(sendable(roster(added)).roles[0]).not.toHaveProperty("dropped");
    expect(sendable(roster(added)).roles[0]).not.toHaveProperty("key");
  });

  it("tells a role already in the roster", () => {
    const r = roster(role("backend ", []), role("qa", []));
    expect(inRoster(r, template("backend"))).toBe(true);
    expect(inRoster(r, template("frontend"))).toBe(false);
  });

  it("groups the templates in the page's order, each group in the server's order", () => {
    const groups = templateGroups([template("frontend"), template("producer"), template("architect"), template("security"), template("backend")]);
    expect(groups.map((g) => g.group)).toEqual(["general", "game", "build"]);
    expect(groups[0].templates.map((t) => t.id)).toEqual(["architect", "security"]);
    expect(groups[2].templates.map((t) => t.id)).toEqual(["frontend", "backend"]);
    expect(templateGroups([template("producer")]).map((g) => g.group)).toEqual(["game"]);
  });

  it("names every role the server offers in the person's words, and one it has no words for by its title", () => {
    for (const id of ["product-owner", "user-advocate", "architect", "skeptic", "producer", "game-designer", "numerical-designer", "writer", "tech-lead", "qa", "frontend", "backend", "ui-designer", "security"]) {
      const words = roleWords(template(id));
      expect(words.label, id).not.toBe(id);
      expect(words.about, id).not.toBe("");
    }
    expect(roleWords(template("data-analyst", [], "Data Analyst"))).toEqual({ group: "general", label: "Data Analyst", about: "" });
  });
});
