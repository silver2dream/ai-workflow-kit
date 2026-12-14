import { describe, expect, it } from "vitest";
import { codexEfforts, listed, type CatalogView } from "./models";

// Codex's catalog as codex 0.177 gave it on 2026-12-14, cut short: each model takes its own efforts, none takes minimal.
const catalog: CatalogView = {
  models: [
    { id: "gpt-6.3-astra", name: "GPT-6.3-Astra", effort: "low", efforts: ["low", "medium", "high", "xhigh", "max", "ultra", "persistent"] },
    { id: "gpt-6.2-sol", name: "GPT-6.2-Sol", effort: "medium", efforts: ["low", "medium", "high", "xhigh", "max", "ultra"] },
    { id: "gpt-6-luna", name: "GPT-6-Luna", effort: "medium", efforts: ["low", "medium", "high", "xhigh", "max"] },
    { id: "codex-auto-review", name: "Codex Auto Review", efforts: ["low"], hidden: true },
  ],
};
const fallback = ["minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"];

describe("codexEfforts", () => {
  it("gives a model's own efforts", () => {
    expect(codexEfforts(catalog, "gpt-6.3-astra", fallback)).toContain("persistent");
    expect(codexEfforts(catalog, "gpt-6-luna", fallback)).toEqual(["low", "medium", "high", "xhigh", "max"]);
    expect(codexEfforts(catalog, " gpt-6.2-sol ", fallback)).not.toContain("minimal");
  });

  it("gives the ones every listed model takes when Codex picks the model", () => {
    expect(codexEfforts(catalog, "", fallback)).toEqual(["low", "medium", "high", "xhigh", "max"]);
  });

  it("gives every one awkit lets through for a model the catalog lacks, or with no catalog", () => {
    expect(codexEfforts(catalog, "gpt-9", fallback)).toEqual(fallback);
    expect(codexEfforts(undefined, "", fallback)).toEqual(fallback);
    expect(codexEfforts({ models: [], error: "the codex CLI is not on the PATH" }, "", fallback)).toEqual(fallback);
  });
});

describe("listed", () => {
  it("leaves out the models the CLI keeps off its own list", () => {
    expect(listed(catalog).map((m) => m.id)).toEqual(["gpt-6.3-astra", "gpt-6.2-sol", "gpt-6-luna"]);
    expect(listed(undefined)).toEqual([]);
  });
});
