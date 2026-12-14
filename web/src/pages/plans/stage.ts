import type { MeetingPhase, MeetingState } from "@/lib/council";

/**
 * Where a meeting is, in its owner's words: a topic of the agenda, or a part of the meeting that is about no topic (the
 * owner's review, the work list, the sources). The council says the part in live.json (phase); a meeting before it said
 * so has only the topic, 0 before the first and after the last.
 */
export type Stage = { kind: "topic"; topic: number; label: string } | { kind: "part"; phase: MeetingPhase; label: string } | { kind: "topics done"; label: string };

/** The parts after the topics, which the page shows as one more card after them. */
export const AFTER_TOPICS: MeetingPhase[] = ["owner", "worklist", "sources"];

/** PARTS names each part, and says what is done in it. */
export const PARTS: Record<MeetingPhase, { title: string; doing: string }> = {
  agenda: { title: "排議程", doing: "主持人讀需求和現有的文件，排出要談的議題。" },
  questions: { title: "問你問題", doing: "議會列出只有你答得出來的問題。" },
  topics: { title: "逐題討論", doing: "一題一題談。" },
  owner: { title: "照你的話重審", doing: "裁定的角色把全部決策對照你說的話重看一遍；有決策變了，負責的角色再把受影響的文件整份重讀。議題不會重開。" },
  worklist: { title: "排工單", doing: "排工單的角色把計畫排成里程碑和工單，其他角色各看一次。" },
  sources: { title: "核對出處", doing: "核對每一條決策和工單是根據什麼定的。" },
};

/** wordRange names the owner's words a review is of: W3–W19 for a run of them, or each. */
export function wordRange(words: string[]): string {
  if (words.length === 0) return "";
  if (words.length <= 2) return words.join("、");
  return `${words[0]}–${words[words.length - 1]}`;
}

/**
 * stageOf says where a meeting is, or stopped. held is how many topics are held, where the page knows: a meeting that
 * names no part, at topic 0 with every topic held, is past its topics.
 */
export function stageOf(meeting: Pick<MeetingState, "topic" | "topics" | "phase" | "words">, held?: number): Stage | null {
  const { phase, topic, topics } = meeting;
  if ((phase === "topics" || !phase) && topic > 0 && topics > 0) {
    const at = Math.min(topic, topics);
    return { kind: "topic", topic: at, label: `第 ${at} / ${topics} 題` };
  }
  if (phase === "owner") {
    const words = meeting.words ?? [];
    return { kind: "part", phase, label: words.length ? `照你的 ${words.length} 句話重審` : PARTS.owner.title };
  }
  if (phase && phase !== "topics") return { kind: "part", phase, label: PARTS[phase].title };
  if (topics > 0 && held !== undefined && held >= topics) return { kind: "topics done", label: "議題都談完了" };
  return null;
}

/** afterTopics says whether a meeting is, or stopped, in a part after its topics: the page shows it as a card of its own. */
export function afterTopics(meeting: Pick<MeetingState, "topic" | "topics" | "phase">, held?: number): boolean {
  if (meeting.phase) return AFTER_TOPICS.includes(meeting.phase);
  return meeting.topic === 0 && meeting.topics > 0 && held !== undefined && held >= meeting.topics;
}

/** Why a meeting stopped, by what awkit said. */
export type StopReason = "time" | "usage" | "other";

export function stopReason(note: string | undefined): StopReason {
  const n = (note ?? "").toLowerCase();
  if (/deadline exceeded|did not finish in time|not answered in time|timed out|timeout/.test(n)) return "time";
  if (/usage limit|rate limit|out of credits|quota|credit balance|429|too many requests|overloaded/.test(n)) return "usage";
  return "other";
}

/** stoppedWords says, in the owner's words, where a meeting stopped and why, and what to do. */
export function stoppedWords(meeting: Pick<MeetingState, "topic" | "topics" | "phase" | "words" | "note">, held?: number): string {
  const stage = stageOf(meeting, held);
  const where = !stage
    ? ""
    : stage.kind === "topic"
      ? `停在${stage.label}。`
      : stage.kind === "part" && stage.phase === "owner" && (meeting.words ?? []).length
        ? `停在「照你的話重審」（${wordRange(meeting.words ?? [])}）。`
        : stage.kind === "part"
          ? `停在「${PARTS[stage.phase].title}」。`
          : "";
  const go = "按「接著開會」從停下的地方繼續，說過的不會重來。";
  switch (stopReason(meeting.note)) {
    case "time":
      return `${where}有一次呼叫超過了時間上限。要讀寫整份文件的步驟（寫文件、重讀文件、排工單）可以在設定頁「議會名單」的「一次寫文件最多等多久」調高，其他步驟是「一次發言最多等多久」。${go}`;
    case "usage":
      return `${where}AI 的用量到了上限，或帳號沒有額度了。等額度恢復再${go.slice(1)}`;
    default:
      return `${where}會議遇到錯誤停下來，原因在下面的原文。${go}`;
  }
}
