// The models of the CLIs of this computer, as internal/workbench/models.go reads them: codex's catalog (`codex debug
// models`) and agy's list (`agy models`). Neither asks a model.
import { useEffect, useState } from "react";
import { request } from "@/lib/api";

export interface ModelView {
  id: string;
  name: string;
  description?: string;
  /** How hard it thinks when told nothing, and the efforts it takes: codex's models say; agy's carry it in their names. */
  effort?: string;
  efforts?: string[];
  /** A model the CLI keeps off its own list. */
  hidden?: boolean;
}

export interface CatalogView {
  models: ModelView[];
  /** Why the list could not be read: the CLI is not there, not logged in, or did not answer in time. */
  error?: string;
}

export interface ModelsView {
  codex: CatalogView;
  agy: CatalogView;
  read: string;
}

export type CatalogCLI = "codex" | "agy";

export const modelsAPI = {
  get: (fresh = false) => request<ModelsView>("GET", `/api/models${fresh ? "?fresh=1" : ""}`),
};

// What was read is kept for the page's life: the server keeps it ten minutes, and the lists change seldom.
let kept: Promise<ModelsView> | null = null;

/** useModels gives the models of the CLIs, read once for the page; undefined while they are read, and the error when they could not be. */
export function useModels(): { models?: ModelsView; error?: string } {
  const [state, setState] = useState<{ models?: ModelsView; error?: string }>({});
  useEffect(() => {
    let alive = true;
    kept ??= modelsAPI.get();
    kept.then(
      (models) => alive && setState({ models }),
      (e: Error) => {
        kept = null;
        if (alive) setState({ error: e.message });
      },
    );
    return () => {
      alive = false;
    };
  }, []);
  return state;
}

/** listed are the models a person picks from: the ones the CLI shows on its own list. */
export const listed = (catalog: CatalogView | undefined) => (catalog?.models ?? []).filter((m) => !m.hidden);

/**
 * codexEfforts are the efforts a Codex model takes, by its catalog: the model's own when one is named, else the ones
 * every model on the list takes (Codex picks the model then). fallback when the catalog says nothing.
 */
export function codexEfforts(catalog: CatalogView | undefined, model: string, fallback: string[]): string[] {
  const named = model.trim();
  const models = catalog?.models ?? [];
  const one = models.find((m) => m.id === named);
  if (one?.efforts?.length) return one.efforts;
  const shown = listed(catalog).filter((m) => m.efforts?.length);
  if (named && !one) return fallback;
  if (shown.length === 0) return fallback;
  return shown[0].efforts!.filter((e) => shown.every((m) => m.efforts!.includes(e)));
}
