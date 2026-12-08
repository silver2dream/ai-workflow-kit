import type { RoleTemplate } from "@/lib/settings";
import { newKey, type DraftRole, type DraftRoster } from "./model";

/** The groups "add a role" shows the role library in, in this order. */
export type RoleGroup = "general" | "game" | "build";

export const GROUP_LABEL: Record<RoleGroup, string> = {
  general: "通用",
  game: "遊戲",
  build: "工程與設計",
};

/** What a person reads of a role before they pick it: its name in their words, what it stands for, where it goes. */
const ROLE_WORDS: Record<string, { group: RoleGroup; label: string; about: string }> = {
  "product-owner": { group: "general", label: "產品負責人", about: "決定做什麼、做給誰、先不做什麼，把範圍守住。" },
  "user-advocate": { group: "general", label: "使用者代言人", about: "替用的人說話：剛上手的前五分鐘、錯誤訊息、做錯了會怎樣。" },
  architect: { group: "general", label: "架構師", about: "怎麼蓋、先做什麼；介面先定好，工作切成能各自合併的小塊。" },
  skeptic: { group: "general", label: "找漏洞的人", about: "每個提案都問它會怎麼壞，要每種失敗都說得出來、測得到。" },
  security: { group: "general", label: "資安", about: "從想濫用它的人的角度看：誰碰得到、能讓它做什麼、會漏出什麼。" },
  producer: { group: "game", label: "製作人", about: "範圍、時程與要砍的東西；先做出小到做得完、好到拿得出手的第一版。" },
  "game-designer": { group: "game", label: "遊戲企劃", about: "玩家做什麼、感受到什麼：核心循環、系統、前十分鐘。" },
  "numerical-designer": { group: "game", label: "數值企劃", about: "經濟、成長、平衡，用公式和表格說話，寫進遊戲的資料表。" },
  writer: { group: "game", label: "文案", about: "玩家讀到的每一個字：名稱、台詞、畫面上的字，寫進文字表。" },
  "tech-lead": { group: "game", label: "技術負責人", about: "伺服器與客戶端怎麼蓋、先做什麼、怎麼切工作。" },
  qa: { group: "game", label: "QA", about: "斷線、同時兩個請求、舊存檔：每種失敗都要測得到。" },
  frontend: { group: "build", label: "前端工程師", about: "畫面、每個狀態（載入、空的、失敗），以及怎麼跟伺服器溝通。" },
  backend: { group: "build", label: "後端工程師", about: "API、資料怎麼存、同時兩個請求時還對不對。" },
  "ui-designer": { group: "build", label: "UI 設計", about: "版面、操作流程、按鈕上的字，窄螢幕也要能用。" },
};

/** The words of a template: its own, or its title when the page has none for it. */
export function roleWords(template: RoleTemplate): { group: RoleGroup; label: string; about: string } {
  return ROLE_WORDS[template.id] ?? { group: "general", label: template.title || template.id, about: "" };
}

/** The templates by group, each group in the order the server gives them; an empty group is left out. */
export function templateGroups(templates: RoleTemplate[]): { group: RoleGroup; templates: RoleTemplate[] }[] {
  return (Object.keys(GROUP_LABEL) as RoleGroup[])
    .map((group) => ({ group, templates: templates.filter((t) => roleWords(t).group === group) }))
    .filter((g) => g.templates.length > 0);
}

/** Whether a roster has a role of the template's id already: it is not offered twice. */
export const inRoster = (roster: DraftRoster, template: RoleTemplate) => roster.roles.some((r) => r.id.trim() === template.id);

/**
 * roleFromTemplate is the role a template adds to a roster: its id, title, stance and documents, deciding and
 * planning nothing (the roster has a role for each). What another role owns already is left out, a path of the
 * same name in any case, and said in dropped.
 */
export function roleFromTemplate(roster: DraftRoster, template: RoleTemplate): DraftRole {
  const taken = new Set(roster.roles.flatMap((r) => r.owns.map((o) => o.trim().toLowerCase())));
  const owns = template.owns.filter((o) => !taken.has(o.trim().toLowerCase()));
  const dropped = template.owns.filter((o) => taken.has(o.trim().toLowerCase()));
  return {
    key: newKey(),
    id: template.id,
    title: template.title,
    model: "",
    effort: "",
    stance: template.stance,
    owns,
    decides: false,
    plans: false,
    ...(dropped.length > 0 ? { dropped } : {}),
  };
}
