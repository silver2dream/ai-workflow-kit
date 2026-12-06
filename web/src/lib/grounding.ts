import type { Grounded, GroundedState, Grounding, Source } from "@/lib/council";

/**
 * What a plan's decisions and tickets rest on, in the owner's words. The
 * council names its sources by short names (B3, Q2, W1, D7, A3); the page
 * says what each is.
 */

const number = (name: string) => name.replace(/^\D+/, "");

/** sourceLabel names a source for the owner. */
export function sourceLabel(s: Source): string {
  switch (s.kind) {
    case "brief":
      return `需求第 ${number(s.name)} 行`;
    case "answer":
      return `你答的第 ${number(s.name)} 題`;
    case "word":
      return `你說的話 ${s.name}`;
    case "decision":
      return `決策 ${s.name}`;
    case "assumption":
      return `假設 ${s.name}`;
    default:
      return s.name;
  }
}

/** sourceTrouble says why a source carries nothing; empty when it can. */
export function sourceTrouble(s: Source): string {
  if (!s.there) {
    switch (s.kind) {
      case "brief":
        return "需求沒有這一行";
      case "answer":
        return "這一題你沒有回答";
      case "word":
        return "找不到這句話";
      case "decision":
        return "沒有這條決策";
      case "assumption":
        return "沒有這個假設";
      case "document":
        return "找不到這份文件";
      default:
        return "看不出指的是什麼";
    }
  }
  if (s.replaced_by) return `已經被 ${s.replaced_by} 取代`;
  if (s.withdrawn) return "已經撤回";
  return "";
}

/** sourceSays is what a source says, or why it says nothing. */
export function sourceSays(s: Source): string {
  const trouble = sourceTrouble(s);
  if (trouble) return s.says ? `${trouble}（原本是：${s.says}）` : trouble;
  if (s.kind === "document") return "專案裡的文件";
  if (s.kind === "assumption" && s.open) return `${s.says ?? ""}（你還沒確認）`;
  return s.says ?? "";
}

/** marked reports whether an item is one to show the owner. */
export const marked = (g?: Grounded): g is Grounded => !!g && g.state !== "ok";

/** groundedNote is what the owner is told of an item to look at; null when there is nothing to say. */
export function groundedNote(g?: Grounded): { title: string; text: string } | null {
  if (!g) return null;
  switch (g.state) {
    case "none":
      return { title: "議會自己加的", text: "你的需求、你的回答和先前的決策裡，都找不到它的依據。看看這是不是你要的。" };
    case "missing":
      return {
        title: "它說的依據不成立",
        text: g.sources
          .filter((s) => sourceTrouble(s))
          .map((s) => `${sourceLabel(s)}：${sourceTrouble(s)}`)
          .join("；"),
      };
    case "assumed":
      return {
        title: "只靠還沒確認的假設",
        text: `它的依據只有${g.sources.map(sourceLabel).join("、")}，你還沒確認。到「假設」分頁回答，議會會照你的答案重審。`,
      };
    case "unsupported":
      return { title: "核對的人認為依據對不上", text: g.point ?? "" };
    default:
      return null;
  }
}

/** unreadNote says why nobody read whether an item's sources carry it; empty when somebody did, or when it is said once for the whole plan. */
export function unreadNote(g?: Grounded): string {
  if (!g || g.state !== "ok") return "";
  if (g.unread === "document") return "依據裡有一份文件沒有拿給核對的人讀（文件太長，或是核對之後才加上的）：只確認了文件存在。";
  if (g.unread === "changed") return "改過之後，還沒有再核對依據。";
  return "";
}

const STATES: [GroundedState, string][] = [
  ["none", "沒有依據"],
  ["missing", "依據不成立"],
  ["assumed", "只靠假設"],
  ["unsupported", "依據對不上"],
];

/** stateLabel is the short word for what is wrong with an item's sources; empty when nothing is. */
export function stateLabel(state?: GroundedState): string {
  return STATES.find(([s]) => s === state)?.[1] ?? "";
}

/** tally says how many items there are to look at, by what is wrong: "2 張沒有依據、1 張依據對不上". */
export function tally(items: Grounded[], unit: string): string {
  return STATES.map(([state, label]) => [items.filter((g) => g.state === state).length, label] as const)
    .filter(([n]) => n > 0)
    .map(([n, label]) => `${n} ${unit}${label}`)
    .join("、");
}

/** groundedOf finds an item of a grounding by its name or key. */
export function groundedOf(grounding: Grounding | undefined, kind: "decisions" | "tickets", item?: string): Grounded | undefined {
  return item ? grounding?.[kind].find((g) => g.item === item) : undefined;
}
